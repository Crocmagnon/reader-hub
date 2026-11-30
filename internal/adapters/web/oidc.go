package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
)

const (
	sessionCookie = "__Host-reader-hub-session"
	loginCookie   = "__Host-reader-hub-login" // state.nonce.verifier
	loginMaxAge   = 600
)

func setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
}

func randomString() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails
	return base64.RawURLEncoding.EncodeToString(b)
}

// provider runs the discovery on first success; a failure is retried on the next call.
func (s *server) provider() (*oidc.Provider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.prov != nil {
		return s.prov, nil
	}
	// Not the request's context: go-oidc keeps this one for its later JWKS fetches.
	p, err := oidc.NewProvider(oidc.ClientContext(context.Background(), s.cfg.HTTPClient), s.cfg.Issuer)
	if err != nil {
		return nil, err
	}
	s.prov = p
	return p, nil
}

func (s *server) oauth(p *oidc.Provider) *oauth2.Config {
	ep := p.Endpoint()
	ep.AuthStyle = oauth2.AuthStyleInHeader // client_secret_basic
	return &oauth2.Config{
		ClientID: s.cfg.ClientID, ClientSecret: s.cfg.ClientSecret, Endpoint: ep,
		RedirectURL: s.cfg.URL + "/web/auth/callback",
		Scopes:      []string{oidc.ScopeOpenID, "profile"},
	}
}

func (s *server) issuerDown(w http.ResponseWriter, err error) {
	s.log.Error("oidc discovery", "err", err)
	s.message(w, http.StatusBadGateway, "Authelia injoignable", "Le serveur d'authentification ne répond pas.", true)
}

func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	p, err := s.provider()
	if err != nil {
		s.issuerDown(w, err)
		return
	}
	state, nonce, verifier := randomString(), randomString(), oauth2.GenerateVerifier()
	setCookie(w, loginCookie, state+"."+nonce+"."+verifier, loginMaxAge)
	http.Redirect(w, r, s.oauth(p).AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), http.StatusFound)
}

func (s *server) handleCallback(w http.ResponseWriter, r *http.Request) {
	setCookie(w, loginCookie, "", -1) // cleared on every outcome
	q := r.URL.Query()
	var saved []string
	if c, err := r.Cookie(loginCookie); err == nil {
		saved = strings.Split(c.Value, ".")
	}
	if len(saved) != 3 || slices.Contains(saved, "") || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(saved[0])) != 1 {
		s.log.Warn("login failed", "err", "state missing or mismatched")
		s.message(w, http.StatusBadRequest, "Connexion échouée", "Session de connexion invalide ou expirée.", true)
		return
	}
	if e := q.Get("error"); e != "" {
		s.log.Warn("login failed", "err", "issuer answered an error", "error", e)
		s.message(w, http.StatusBadRequest, "Connexion refusée", q.Get("error_description"), true)
		return
	}
	p, err := s.provider()
	if err != nil {
		s.issuerDown(w, err)
		return
	}
	login, err := s.authenticate(r.Context(), p, q.Get("code"), saved[1], saved[2])
	if err != nil {
		s.log.Warn("login failed", "err", err)
		s.message(w, http.StatusBadRequest, "Connexion échouée", "La réponse d'Authelia n'a pas pu être vérifiée.", true)
		return
	}
	var previous string
	if c, err := r.Cookie(sessionCookie); err == nil {
		previous = c.Value
	}
	token, user, err := s.manage.Login(r.Context(), login, previous)
	if errors.Is(err, hub.ErrUnknownLogin) {
		s.log.Warn("login refused: unknown login", "login", login)
		s.message(w, http.StatusForbidden, "Accès refusé", "Ce compte Authelia n'a pas d'accès à reader-hub.", false)
		return
	}
	if err != nil {
		s.fail(w, r, "create session", err)
		return
	}
	setCookie(w, sessionCookie, token, int(hub.SessionLifetime.Seconds()))
	s.log.Info("login", "user", user)
	http.Redirect(w, r, "/web/", http.StatusSeeOther)
}

// authenticate exchanges the code and returns the verified preferred_username.
// Its errors never carry the code or a token.
func (s *server) authenticate(ctx context.Context, p *oidc.Provider, code, nonce, verifier string) (string, error) {
	ctx = context.WithValue(ctx, oauth2.HTTPClient, s.cfg.HTTPClient)
	tok, err := s.oauth(p).Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if rerr := (*oauth2.RetrieveError)(nil); errors.As(err, &rerr) {
		// Not rerr.Error(): it quotes the response body.
		return "", fmt.Errorf("token exchange: HTTP %d %s", rerr.Response.StatusCode, rerr.ErrorCode)
	}
	if err != nil {
		return "", fmt.Errorf("token exchange: %w", err)
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok {
		return "", errors.New("no id_token in the token response")
	}
	idToken, err := p.Verifier(&oidc.Config{ClientID: s.cfg.ClientID, SupportedSigningAlgs: []string{oidc.RS256, oidc.ES256}}).Verify(ctx, raw)
	if err != nil {
		return "", fmt.Errorf("verify id token: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(nonce)) != 1 {
		return "", errors.New("id token nonce mismatched")
	}
	info, err := p.UserInfo(ctx, oauth2.StaticTokenSource(tok))
	if err != nil {
		return "", fmt.Errorf("userinfo: %s", withoutBody(err))
	}
	if info.Subject != idToken.Subject {
		return "", errors.New("userinfo sub differs from the id token's")
	}
	var claims struct {
		PreferredUsername string `json:"preferred_username"`
	}
	if err := info.Claims(&claims); err != nil {
		return "", fmt.Errorf("userinfo claims: %w", err)
	}
	if claims.PreferredUsername == "" {
		return "", errors.New("userinfo without preferred_username")
	}
	return claims.PreferredUsername, nil
}

func (s *server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		user, _ := s.manage.SessionUser(r.Context(), c.Value) // only for the log line
		if err := s.manage.Logout(r.Context(), c.Value); err != nil {
			s.fail(w, r, "logout", err)
			return
		}
		if user != "" {
			s.log.Info("logout", "user", user)
		}
	}
	setCookie(w, sessionCookie, "", -1)
	s.message(w, http.StatusOK, "Déconnecté", "", true)
}

// withoutBody drops the response body go-oidc appends to a non-200 userinfo
// answer ("401 Unauthorized: <body>"), keeping the status.
func withoutBody(err error) string {
	msg := err.Error()
	if status, _, found := strings.Cut(msg, ": "); found && msg[0] >= '0' && msg[0] <= '9' {
		return status
	}
	return msg
}
