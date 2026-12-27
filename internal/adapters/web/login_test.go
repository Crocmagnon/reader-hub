package web_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/Crocmagnon/reader-hub/internal/adapters/sqlite"
	"github.com/Crocmagnon/reader-hub/internal/adapters/web"
	"github.com/Crocmagnon/reader-hub/internal/domain/firmware"
	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/importing"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const (
	sessionCookie = "__Host-reader-hub-session"
	loginCookie   = "__Host-reader-hub-login"
	unknownLogin  = "Ce compte Authelia n'a pas d'accès à reader-hub."
	deviceURL     = "https://reader-hub.example"
)

// lockedBuffer collects the UI's logs, written from the server's goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type harness struct {
	t      *testing.T
	issuer *fakeIssuer
	ui     *httptest.Server
	client *http.Client
	logs   *lockedBuffer
	store  *sqlite.Store
	polls  *hub.ManualPolls
	// polled receives the user of each manual poll; the poll then returns
	// what pollDone receives.
	polled   chan reading.UserID
	pollDone chan error
	// lang is sent as Accept-Language on requests that set none; "" sends nothing.
	lang string
}

func newHarness(t *testing.T) *harness { t.Helper(); return newHarnessWith(t, nil) }

// newHarnessWith passes imp to the UI; with imp, alice also has a BookOrbit.
func newHarnessWith(t *testing.T, imp *importing.Service) *harness {
	t.Helper()
	return newHarnessAll(t, imp, nil)
}

// newHarnessAll also passes fw to the UI, nil without firmware updates.
func newHarnessAll(t *testing.T, imp *importing.Service, fw *firmware.Bridge) *harness {
	t.Helper()
	f := newFakeIssuer(t)
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	for _, u := range []reading.UserID{"alice", "bob"} {
		if err := store.PutUser(t.Context(), u, ""); err != nil {
			t.Fatal(err)
		}
	}
	tx := func(ctx context.Context, fn func(hub.ManageStore) error) error {
		return store.WithTx(ctx, func(s *sqlite.Store) error { return fn(s) })
	}
	aliceSources := []string{"src"}
	if imp != nil {
		aliceSources = append(aliceSources, "bookorbit")
	}
	manage := hub.NewManageService(tx,
		map[reading.UserID][]string{"alice": aliceSources, "bob": {"src"}},
		map[string]reading.UserID{"alice": "alice"})

	logs := &lockedBuffer{}
	polled, pollDone := make(chan reading.UserID, 10), make(chan error)
	polls := hub.NewManualPolls(t.Context(), func(_ context.Context, user reading.UserID) error {
		polled <- user
		return <-pollDone
	}, slog.New(slog.DiscardHandler))
	ui := httptest.NewUnstartedServer(nil)
	uiURL := "https://" + ui.Listener.Addr().String()
	handler, err := web.New(web.Config{
		URL: uiURL, DeviceURL: deviceURL, Issuer: f.URL,
		ClientID: clientID, ClientSecret: clientSecret, HTTPClient: f.Client(),
	}, manage, imp, fw, polls, slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ui.Config.Handler = handler
	ui.StartTLS()
	t.Cleanup(ui.Close)

	jar, _ := cookiejar.New(nil)
	client := &http.Client{
		Transport:     f.Client().Transport, // httptest servers share one certificate
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &harness{t: t, issuer: f, ui: ui, client: client, logs: logs, store: store,
		polls: polls, polled: polled, pollDone: pollDone, lang: "fr"}
}

type result struct {
	*http.Response
	body string
}

func (h *harness) do(method, target string) result {
	h.t.Helper()
	if strings.HasPrefix(target, "/") {
		target = h.ui.URL + target
	}
	req, err := http.NewRequest(method, target, nil)
	if err != nil {
		h.t.Fatal(err)
	}
	return h.send(req)
}

func (h *harness) send(req *http.Request) result {
	h.t.Helper()
	if h.lang != "" && req.Header.Get("Accept-Language") == "" {
		req.Header.Set("Accept-Language", h.lang)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		h.t.Fatal(err)
	}
	return result{resp, string(b)}
}

func (h *harness) get(target string) result { h.t.Helper(); return h.do(http.MethodGet, target) }

func wantRedirect(t *testing.T, r result, status int, prefix string) string {
	t.Helper()
	loc := r.Header.Get("Location")
	if r.StatusCode != status || !strings.HasPrefix(loc, prefix) {
		t.Fatalf("%s %s = %d to %q; want %d to %s…\n%s", r.Request.Method, r.Request.URL.Path, r.StatusCode, loc, status, prefix, r.body)
	}
	return loc
}

// callback goes through /web/login and the issuer, and returns the callback's answer.
func (h *harness) callback() result {
	h.t.Helper()
	authorize := wantRedirect(h.t, h.get("/web/login"), http.StatusFound, h.issuer.URL+"/authorize")
	back := wantRedirect(h.t, h.get(authorize), http.StatusFound, h.ui.URL+"/web/auth/callback")
	return h.get(back)
}

func (h *harness) login() {
	h.t.Helper()
	wantRedirect(h.t, h.callback(), http.StatusSeeOther, "/web/")
}

// session returns the session cookie the browser holds, or "".
func (h *harness) session() string {
	u, _ := url.Parse(h.ui.URL)
	for _, c := range h.client.Jar.Cookies(u) {
		if c.Name == sessionCookie {
			return c.Value
		}
	}
	return ""
}

func (h *harness) setIssuer(fn func(f *fakeIssuer)) {
	h.issuer.mu.Lock()
	defer h.issuer.mu.Unlock()
	fn(h.issuer)
}

func setCookie(r result, name string) *http.Cookie {
	for _, c := range r.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func wantCookieAttrs(t *testing.T, c *http.Cookie, maxAge int) {
	t.Helper()
	if c == nil {
		t.Fatal("cookie not set")
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" || c.MaxAge != maxAge {
		t.Errorf("cookie %s = %+v; want HttpOnly, Secure, SameSite=Lax, Path=/, no Domain, Max-Age=%d", c.Name, c, maxAge)
	}
}

func wantStatus(t *testing.T, r result, status int) {
	t.Helper()
	if r.StatusCode != status {
		t.Fatalf("%s %s = %d; want %d\n%s", r.Request.Method, r.Request.URL.Path, r.StatusCode, status, r.body)
	}
}

func TestLogin_Succeeds(t *testing.T) {
	h := newHarness(t)
	wantRedirect(t, h.get("/web"), http.StatusSeeOther, "/web/")
	wantRedirect(t, h.get("/web/"), http.StatusSeeOther, "/web/login")

	start := h.get("/web/login")
	authorize := wantRedirect(t, start, http.StatusFound, h.issuer.URL+"/authorize?")
	wantCookieAttrs(t, setCookie(start, loginCookie), 600)
	q, _ := url.Parse(authorize)
	for k, want := range map[string]string{
		"code_challenge_method": "S256",
		"scope":                 "openid profile",
		"redirect_uri":          h.ui.URL + "/web/auth/callback",
		"client_id":             clientID,
		"response_type":         "code",
	} {
		if got := q.Query().Get(k); got != want {
			t.Errorf("authorize %s = %q; want %q", k, got, want)
		}
	}
	for _, k := range []string{"state", "nonce", "code_challenge"} {
		if q.Query().Get(k) == "" {
			t.Errorf("authorize %s missing", k)
		}
	}

	back := wantRedirect(t, h.get(authorize), http.StatusFound, h.ui.URL+"/web/auth/callback")
	cb := h.get(back)
	if loc := cb.Header.Get("Location"); cb.StatusCode != http.StatusSeeOther || loc != "/web/" {
		t.Fatalf("callback = %d to %q; want 303 to /web/\n%s", cb.StatusCode, loc, cb.body)
	}
	wantCookieAttrs(t, setCookie(cb, sessionCookie), 30*24*3600)
	if c := setCookie(cb, loginCookie); c == nil || c.MaxAge >= 0 {
		t.Errorf("login cookie = %+v; want cleared", c)
	}
	wantStatus(t, h.get("/web/"), http.StatusOK)
}

func TestLogin_Rejects(t *testing.T) {
	otherKey := newRSAKey(t)
	b64 := base64.RawURLEncoding.EncodeToString
	edit := func(k string, v any) func(f *fakeIssuer) {
		return func(f *fakeIssuer) { f.editClaims = func(c map[string]any) { c[k] = v } }
	}
	sign := func(s func(claims map[string]any) string) func(f *fakeIssuer) {
		return func(f *fakeIssuer) { f.sign = s }
	}
	viaIssuer := func(h *harness) result { return h.callback() }

	tests := []struct {
		name  string
		setup func(f *fakeIssuer)
		run   func(h *harness) result
	}{
		{"wrong state", nil, func(h *harness) result {
			authorize := wantRedirect(h.t, h.get("/web/login"), http.StatusFound, h.issuer.URL+"/authorize")
			wantRedirect(h.t, h.get(authorize), http.StatusFound, h.ui.URL)
			var code string
			h.setIssuer(func(f *fakeIssuer) { code = f.code })
			return h.get("/web/auth/callback?" + url.Values{"code": {code}, "state": {"forged"}}.Encode())
		}},
		{"empty saved state and empty state", nil, func(h *harness) result {
			u, _ := url.Parse(h.ui.URL)
			h.client.Jar.SetCookies(u, []*http.Cookie{{Name: loginCookie, Value: "..", Path: "/", Secure: true}})
			r := h.get("/web/auth/callback?code=x&state=")
			if !strings.Contains(h.logs.String(), "state missing or mismatched") {
				h.t.Errorf("empty state not refused at the state check:\n%s", h.logs)
			}
			return r
		}},
		{"no login cookie", nil, func(h *harness) result {
			authorize := wantRedirect(h.t, h.get("/web/login"), http.StatusFound, h.issuer.URL+"/authorize")
			back := wantRedirect(h.t, h.get(authorize), http.StatusFound, h.ui.URL)
			u, _ := url.Parse(h.ui.URL)
			h.client.Jar.SetCookies(u, []*http.Cookie{{Name: loginCookie, Path: "/", Secure: true, MaxAge: -1}})
			return h.get(back)
		}},
		{"other nonce", edit("nonce", "other"), viaIssuer},
		{"other aud", edit("aud", "other-client"), viaIssuer},
		{"other iss", edit("iss", "https://evil.example"), viaIssuer},
		{"expired", edit("exp", time.Now().Add(-time.Hour).Unix()), viaIssuer},
		{"key absent from JWKS", sign(func(c map[string]any) string {
			return signJWT(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: otherKey, KeyID: "k1"}}, c)
		}), viaIssuer},
		{"alg none", sign(func(c map[string]any) string {
			payload, _ := json.Marshal(c)
			return b64([]byte(`{"alg":"none","typ":"JWT"}`)) + "." + b64(payload) + "."
		}), viaIssuer},
		{"HS256 with the client secret", sign(func(c map[string]any) string {
			return signJWT(jose.SigningKey{Algorithm: jose.HS256, Key: []byte(clientSecret)}, c)
		}), viaIssuer},
		{"userinfo sub differs", func(f *fakeIssuer) { f.userinfo["sub"] = "sub-mallory" }, viaIssuer},
		{"error from the issuer", nil, func(h *harness) result {
			authorize := wantRedirect(h.t, h.get("/web/login"), http.StatusFound, h.issuer.URL+"/authorize")
			u, _ := url.Parse(authorize)
			r := h.get("/web/auth/callback?" + url.Values{
				"error": {"access_denied"}, "error_description": {"<script>x</script>"}, "state": {u.Query().Get("state")},
			}.Encode())
			if !strings.Contains(r.body, "&lt;script&gt;") || strings.Contains(r.body, "<script>") {
				h.t.Errorf("error_description not escaped:\n%s", r.body)
			}
			return r
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.login()
			previous := h.session()
			if tt.setup != nil {
				h.setIssuer(tt.setup)
			}
			r := tt.run(h)
			wantStatus(t, r, http.StatusBadRequest)
			if c := setCookie(r, sessionCookie); c != nil {
				t.Errorf("session cookie set: %+v", c)
			}
			if c := setCookie(r, loginCookie); c == nil || c.MaxAge >= 0 {
				t.Errorf("login cookie = %+v; want cleared", c)
			}
			if h.session() != previous {
				t.Error("previous session cookie replaced")
			}
			wantStatus(t, h.get("/web/"), http.StatusOK)
		})
	}
}

func TestLogin_UnknownUser(t *testing.T) {
	h := newHarness(t)
	h.setIssuer(func(f *fakeIssuer) { f.userinfo["preferred_username"] = "mallory" })
	r := h.callback()
	wantStatus(t, r, http.StatusForbidden)
	if !strings.Contains(html.UnescapeString(r.body), unknownLogin) {
		t.Errorf("403 page lacks %q:\n%s", unknownLogin, r.body)
	}
	if h.session() != "" {
		t.Error("session cookie set")
	}
}

// opens reports whether a browser holding only token gets /web/.
func (h *harness) opens(token string) bool {
	h.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, h.ui.URL+"/web/", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
	c := &http.Client{Transport: h.client.Transport, CheckRedirect: h.client.CheckRedirect}
	resp, err := c.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func TestLogin_ReplacesPreviousSession(t *testing.T) {
	h := newHarness(t)
	h.login()
	first := h.session()
	h.login()
	second := h.session()
	if first == second || h.opens(first) || !h.opens(second) {
		t.Errorf("first session opens: %v, second: %v; want only the second", h.opens(first), h.opens(second))
	}
}

func TestLogin_IssuerDownThenUp(t *testing.T) {
	h := newHarness(t)
	h.setIssuer(func(f *fakeIssuer) { f.down = true })
	wantStatus(t, h.get("/web/login"), http.StatusBadGateway)
	h.setIssuer(func(f *fakeIssuer) { f.down = false })
	wantRedirect(t, h.get("/web/login"), http.StatusFound, h.issuer.URL+"/authorize")
}

func wantLoggedOut(t *testing.T, r result) {
	t.Helper()
	wantStatus(t, r, http.StatusOK)
	if !strings.Contains(r.body, "Déconnecté") || !strings.Contains(r.body, `href="/web/login"`) {
		t.Errorf("logout page:\n%s", r.body)
	}
	if c := setCookie(r, sessionCookie); c == nil || c.MaxAge >= 0 {
		t.Errorf("session cookie = %+v; want cleared", c)
	}
}

func TestWeb_LogoutWithoutSession(t *testing.T) {
	h := newHarness(t)
	wantLoggedOut(t, h.do(http.MethodPost, "/web/logout"))
}

func TestWeb_Logout(t *testing.T) {
	h := newHarness(t)
	h.login()
	token := h.session()
	wantLoggedOut(t, h.do(http.MethodPost, "/web/logout"))
	if h.opens(token) {
		t.Error("session still opens /web/ after logout")
	}
	if !strings.Contains(h.logs.String(), "msg=logout user=alice") {
		t.Errorf("logout not logged:\n%s", h.logs)
	}
}

func TestWeb_Headers(t *testing.T) {
	h := newHarness(t)
	h.login()
	home := h.get("/web/")
	h.setIssuer(func(f *fakeIssuer) { f.userinfo["preferred_username"] = "mallory" })
	forbidden := h.callback()
	wantStatus(t, forbidden, http.StatusForbidden)
	for _, r := range []result{home, forbidden} {
		if got := r.Header.Get("Content-Security-Policy"); got != "default-src 'self'; frame-ancestors 'none'; form-action 'self'" {
			t.Errorf("%s CSP = %q", r.Request.URL.Path, got)
		}
		if got := r.Header.Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s Cache-Control = %q", r.Request.URL.Path, got)
		}
	}
}

// The page links the stylesheet, and the stylesheet the font, and the
// collection form the htmx script, by versioned URLs, served with a long cache.
func TestWeb_StaticFiles(t *testing.T) {
	h := newHarness(t)
	h.login()
	page := h.get("/web/").body
	icon := regexp.MustCompile(`<link rel="icon" href="(/web/static/favicon\.svg\?v=[0-9a-f]+)">`).FindStringSubmatch(page)
	if icon == nil {
		t.Fatal("no versioned favicon link")
	}
	svg := h.get(icon[1])
	wantStatus(t, svg, http.StatusOK)
	if !strings.HasPrefix(svg.body, "<svg ") {
		t.Fatalf("favicon body: %.40q", svg.body)
	}
	link := regexp.MustCompile(`<link rel="stylesheet" href="(/web/static/style\.css\?v=[0-9a-f]+)">`).FindStringSubmatch(page)
	if link == nil {
		t.Fatal("no versioned stylesheet link")
	}
	css := h.get(link[1])
	wantStatus(t, css, http.StatusOK)
	font := regexp.MustCompile(`url\("(/web/static/literata\.woff2\?v=[0-9a-f]+)"\)`).FindStringSubmatch(css.body)
	if font == nil {
		t.Fatalf("no versioned font URL in the stylesheet:\n%s", css.body)
	}
	woff := h.get(font[1])
	wantStatus(t, woff, http.StatusOK)
	if !strings.HasPrefix(woff.body, "wOF2") {
		t.Errorf("font magic = %q", woff.body[:min(4, len(woff.body))])
	}
	script := regexp.MustCompile(`<script src="(/web/static/htmx\.min\.js\?v=[0-9a-f]+)" defer></script>`).FindStringSubmatch(h.get("/web/libraries/new").body)
	if script == nil {
		t.Fatal("no versioned htmx script on the collection form")
	}
	js := h.get(script[1])
	wantStatus(t, js, http.StatusOK)
	if !strings.Contains(js.body, `version="4.0.2"`) {
		t.Error("not htmx 4.0.2")
	}
	for _, c := range []struct {
		r  result
		ct string
	}{{css, "text/css; charset=utf-8"}, {woff, "font/woff2"}, {js, "text/javascript; charset=utf-8"}} {
		if got := c.r.Header.Get("Content-Type"); got != c.ct {
			t.Errorf("%s Content-Type = %q; want %q", c.r.Request.URL, got, c.ct)
		}
		if got := c.r.Header.Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
			t.Errorf("%s Cache-Control = %q", c.r.Request.URL, got)
		}
	}
}

func TestWeb_NoSecretsLogged(t *testing.T) {
	h := newHarness(t)
	var secrets []string
	collect := func() {
		h.setIssuer(func(f *fakeIssuer) { secrets = append(secrets, f.code, f.accessToken, f.idToken) })
	}
	h.login()
	collect()
	secrets = append(secrets, h.session())
	if !strings.Contains(h.logs.String(), "msg=login user=alice") {
		t.Errorf("login not logged:\n%s", h.logs)
	}

	h.setIssuer(func(f *fakeIssuer) { f.userinfo["sub"] = "sub-mallory" })
	wantStatus(t, h.callback(), http.StatusBadRequest)
	collect()

	logs := h.logs.String()
	for _, s := range secrets {
		if s == "" {
			t.Fatal("empty secret collected")
		}
		if strings.Contains(logs, s) {
			t.Errorf("logs contain a secret %q:\n%s", s, logs)
		}
	}
	if strings.Contains(logs, clientSecret) {
		t.Errorf("logs contain the client secret:\n%s", logs)
	}
}

func TestLogin_UserInfoErrorBodyNotLogged(t *testing.T) {
	h := newHarness(t)
	h.setIssuer(func(f *fakeIssuer) { f.userinfoError = "remote-body-marker" })
	wantStatus(t, h.callback(), http.StatusBadRequest)
	logs := h.logs.String()
	if strings.Contains(logs, "remote-body-marker") || !strings.Contains(logs, "500 Internal Server Error") {
		t.Errorf("logs should keep the userinfo status, not its body:\n%s", logs)
	}
}

func TestWeb_HeadWithoutSessionRedirects(t *testing.T) {
	h := newHarness(t)
	wantRedirect(t, h.do(http.MethodHead, "/web/"), http.StatusSeeOther, "/web/login")
}

func TestNew_RequiresHTTPClient(t *testing.T) {
	if _, err := web.New(web.Config{}, nil, nil, nil, nil, slog.New(slog.DiscardHandler)); err == nil {
		t.Fatal("New without HTTPClient succeeded")
	}
}
