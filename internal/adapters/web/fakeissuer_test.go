package web_test

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
)

const (
	clientID     = "reader-hub"
	clientSecret = "client-secret-long-enough-for-hs256-signing"
)

// fakeIssuer is a minimal OIDC provider. Lock mu to change its fields while
// the UI under test may call it.
type fakeIssuer struct {
	*httptest.Server
	key *rsa.PrivateKey

	mu    sync.Mutex
	down  bool       // discovery answers 503
	query url.Values // the last /authorize query
	code  string     // the code /authorize hands out and /token accepts
	// editClaims, if set, changes the ID token's claims before signing.
	editClaims func(claims map[string]any)
	// sign, if set, replaces the RS256 signature with the configured key.
	sign     func(claims map[string]any) string
	userinfo map[string]any
	// userinfoError, if set, is the body of a 500 answer from /userinfo.
	userinfoError string
	// What /token handed out last, to check the logs.
	accessToken, idToken string
}

func newFakeIssuer(t *testing.T) *fakeIssuer {
	t.Helper()
	f := &fakeIssuer{key: newRSAKey(t), userinfo: map[string]any{"sub": "sub-alice", "preferred_username": "alice"}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", f.discovery)
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &f.key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("GET /authorize", f.authorize)
	mux.HandleFunc("POST /token", f.token)
	mux.HandleFunc("GET /userinfo", f.userInfo)
	f.Server = httptest.NewTLSServer(mux)
	t.Cleanup(f.Close)
	return f
}

func newRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func randomString() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeIssuer) discovery(w http.ResponseWriter, _ *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, map[string]any{
		"issuer":                                f.URL,
		"authorization_endpoint":                f.URL + "/authorize",
		"token_endpoint":                        f.URL + "/token",
		"userinfo_endpoint":                     f.URL + "/userinfo",
		"jwks_uri":                              f.URL + "/jwks",
		"id_token_signing_alg_values_supported": []string{"RS256"},
	})
}

// authorize records the query and sends the browser back with a fresh code.
func (f *fakeIssuer) authorize(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.query = r.URL.Query()
	f.code = "code-" + randomString()
	back := f.query.Get("redirect_uri") + "?" + url.Values{"code": {f.code}, "state": {f.query.Get("state")}}.Encode()
	http.Redirect(w, r, back, http.StatusFound)
}

func (f *fakeIssuer) token(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id, secret, ok := r.BasicAuth()
	if !ok || id != clientID || secret != clientSecret {
		http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
		return
	}
	sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
	if f.code == "" || r.PostFormValue("code") != f.code ||
		base64.RawURLEncoding.EncodeToString(sum[:]) != f.query.Get("code_challenge") {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "invalid_grant"})
		return
	}
	now := time.Now()
	claims := map[string]any{
		"iss": f.URL, "aud": clientID, "sub": "sub-alice", "nonce": f.query.Get("nonce"),
		"iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
	}
	if f.editClaims != nil {
		f.editClaims(claims)
	}
	if f.sign != nil {
		f.idToken = f.sign(claims)
	} else {
		f.idToken = signJWT(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: f.key, KeyID: "k1"}}, claims)
	}
	f.accessToken = "access-" + randomString()
	writeJSON(w, map[string]any{"access_token": f.accessToken, "token_type": "Bearer", "expires_in": 300, "id_token": f.idToken})
}

func (f *fakeIssuer) userInfo(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.userinfoError != "" {
		http.Error(w, f.userinfoError, http.StatusInternalServerError)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+f.accessToken {
		http.Error(w, "bad token", http.StatusUnauthorized)
		return
	}
	writeJSON(w, f.userinfo)
}

func signJWT(key jose.SigningKey, claims map[string]any) string {
	signer, err := jose.NewSigner(key, (&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		panic(err)
	}
	payload, _ := json.Marshal(claims)
	obj, err := signer.Sign(payload)
	if err != nil {
		panic(err)
	}
	s, err := obj.CompactSerialize()
	if err != nil {
		panic(err)
	}
	return s
}
