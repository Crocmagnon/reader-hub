package main

// End-to-end scenarios of the web UI: a browser logs in through a fake OIDC
// issuer and drives the HTML forms; devices sync against the same server.

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/Crocmagnon/reader-hub/internal/adapters/files"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const (
	e2eLogin           = "gaugendre"
	issuerClientID     = "reader-hub"
	issuerClientSecret = "e2e-client-secret"
)

// fakeIssuer is a minimal OIDC provider that logs in whoever login names.
// It is a copy of internal/adapters/web's, reduced to the happy path.
type fakeIssuer struct {
	*httptest.Server
	key *rsa.PrivateKey

	mu                         sync.Mutex
	login                      string     // the preferred_username handed out next
	query                      url.Values // the last /authorize query
	code, accessToken, subject string
}

func newFakeIssuer(t *testing.T) *fakeIssuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIssuer{key: key}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{
			"issuer":                                f.URL,
			"authorization_endpoint":                f.URL + "/authorize",
			"token_endpoint":                        f.URL + "/token",
			"userinfo_endpoint":                     f.URL + "/userinfo",
			"jwks_uri":                              f.URL + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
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

func (f *fakeIssuer) authorize(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.query = r.URL.Query()
	f.code, f.subject = randomID(), "sub-"+f.login
	back := f.query.Get("redirect_uri") + "?" + url.Values{"code": {f.code}, "state": {f.query.Get("state")}}.Encode()
	http.Redirect(w, r, back, http.StatusFound)
}

func (f *fakeIssuer) token(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id, secret, ok := r.BasicAuth()
	sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
	if !ok || id != issuerClientID || secret != issuerClientSecret || r.PostFormValue("code") != f.code ||
		base64.RawURLEncoding.EncodeToString(sum[:]) != f.query.Get("code_challenge") {
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
		return
	}
	now := time.Now()
	claims, _ := json.Marshal(map[string]any{
		"iss": f.URL, "aud": issuerClientID, "sub": f.subject, "nonce": f.query.Get("nonce"),
		"iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
	})
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: f.key, KeyID: "k1"}},
		(&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		panic(err)
	}
	obj, err := signer.Sign(claims)
	if err != nil {
		panic(err)
	}
	idToken, _ := obj.CompactSerialize()
	f.accessToken = randomID()
	writeJSON(w, map[string]any{"access_token": f.accessToken, "token_type": "Bearer", "expires_in": 300, "id_token": idToken})
}

func (f *fakeIssuer) userInfo(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+f.accessToken {
		http.Error(w, "bad token", http.StatusUnauthorized)
		return
	}
	writeJSON(w, map[string]any{"sub": f.subject, "preferred_username": f.login})
}

func newWebEnv(t *testing.T) *env { t.Helper(); return newEnvOpts(t, envOpts{web: true}) }

// browser is a logged-in browser: it keeps its cookies and follows redirects.
type browser struct {
	e *env
	c *http.Client
}

type webPage struct {
	status int
	path   string // after redirects
	body   string
}

func (e *env) browser() *browser { e.t.Helper(); return e.browserAs(e2eLogin) }

func (e *env) browserAs(login string) *browser {
	e.t.Helper()
	jar, _ := cookiejar.New(nil)
	b := &browser{e: e, c: &http.Client{Transport: e.dc.Transport, Jar: jar, Timeout: 5 * time.Second}}
	e.issuer.mu.Lock()
	e.issuer.login = login
	e.issuer.mu.Unlock()
	b.wantHome(b.get("/web/login"))
	return b
}

func (b *browser) do(req *http.Request) webPage {
	b.e.t.Helper()
	req.Header.Set("Accept-Language", "fr")
	resp, err := b.c.Do(req)
	if err != nil {
		b.e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return webPage{resp.StatusCode, resp.Request.URL.Path, string(body)}
}

func (b *browser) get(path string) webPage {
	b.e.t.Helper()
	req, _ := http.NewRequestWithContext(b.e.t.Context(), http.MethodGet, b.e.api.URL+path, nil)
	return b.do(req)
}

func (b *browser) post(path string, form url.Values) webPage {
	b.e.t.Helper()
	req, _ := http.NewRequestWithContext(b.e.t.Context(), http.MethodPost, b.e.api.URL+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return b.do(req)
}

// wantHome checks p is the home page, where a successful form sends back.
func (b *browser) wantHome(p webPage) string {
	b.e.t.Helper()
	if p.status != http.StatusOK || p.path != "/web/" {
		b.e.t.Fatalf("landed on %s with %d, want the home page\n%s", p.path, p.status, p.body)
	}
	return p.body
}

var libraryLink = regexp.MustCompile(`href="/web/libraries/([^/"]+)"`)

func libraryIDs(home string) []string {
	var ids []string
	for _, m := range libraryLink.FindAllStringSubmatch(home, -1) {
		if m[1] != "new" {
			ids = append(ids, m[1])
		}
	}
	return ids
}

// createLibrary posts the creation form and returns the new collection's ID,
// the one link the home page gained.
func (b *browser) createLibrary(form url.Values) string {
	b.e.t.Helper()
	before := libraryIDs(b.wantHome(b.get("/web/")))
	after := libraryIDs(b.wantHome(b.post("/web/libraries/new", form)))
	for _, id := range after {
		if !slices.Contains(before, id) {
			return id
		}
	}
	b.e.t.Fatalf("no new collection: %v then %v", before, after)
	return ""
}

func (b *browser) editLibrary(id string, form url.Values) {
	b.e.t.Helper()
	b.wantHome(b.post("/web/libraries/"+id, form))
}

func (b *browser) deleteLibrary(id string) {
	b.e.t.Helper()
	if p := b.get("/web/libraries/" + id + "/delete"); p.status != http.StatusOK {
		b.e.t.Fatalf("delete confirmation = %d\n%s", p.status, p.body)
	}
	b.wantHome(b.post("/web/libraries/"+id+"/delete", nil))
}

var tokenField = regexp.MustCompile(`id="token" value="([^"]+)"`)

// addDevice posts the device form and returns the token the page shows once.
func (b *browser) addDevice(name, client string) string {
	b.e.t.Helper()
	p := b.post("/web/devices", url.Values{"name": {name}, "client": {client}})
	m := tokenField.FindStringSubmatch(p.body)
	if p.status != http.StatusOK || m == nil {
		b.e.t.Fatalf("add device = %d, no token\n%s", p.status, p.body)
	}
	return html.UnescapeString(m[1])
}

// deviceLine returns the configuration page's line of the device named name.
func (b *browser) deviceLine(name string) string {
	b.e.t.Helper()
	p := b.get("/web/config")
	if p.status != http.StatusOK {
		b.e.t.Fatalf("configuration page = %d\n%s", p.status, p.body)
	}
	line := regexp.MustCompile(`(?s)<li class="line"><span class="name">` + regexp.QuoteMeta(name) + `</span>.*?</li>`).FindString(p.body)
	if line == "" {
		b.e.t.Fatalf("no line for device %s\n%s", name, p.body)
	}
	return line
}

// revokeDevice revokes the device named name through its line's link.
func (b *browser) revokeDevice(name string) {
	b.e.t.Helper()
	line := b.deviceLine(name)
	m := regexp.MustCompile(`/web/devices/([^/]+)/revoke`).FindStringSubmatch(line)
	if m == nil {
		b.e.t.Fatalf("no revoke link for %s: %s", name, line)
	}
	if p := b.get("/web/devices/" + m[1] + "/revoke"); p.status != http.StatusOK {
		b.e.t.Fatalf("revoke confirmation = %d\n%s", p.status, p.body)
	}
	if p := b.post("/web/devices/"+m[1]+"/revoke", nil); p.status != http.StatusOK || p.path != "/web/config" {
		b.e.t.Fatalf("revoke landed on %s with %d, want the configuration page\n%s", p.path, p.status, p.body)
	}
}

// libForm is a collection of every status from Readeck, on one label.
func libForm(name, label string) url.Values {
	return url.Values{"name": {name}, "sources": {"readeck"}, "labels": {label}, "status": {"unread", "reading", "read"},
		"sort1_field": {"added"}, "max": {"0"}}
}

func (e *env) addLabelled(id, label string) string {
	e.rd.add(id, "Bookmark "+id, epub(id))
	e.rd.change(id, func(b *fakeBookmark) { b.Labels = []string{label} })
	return docID("readeck", id)
}

func TestE2E_CreateCollectionReachesDevice(t *testing.T) {
	e := newWebEnv(t)
	tech, misc := e.addLabelled("b1", "tech"), e.addLabelled("b2", "misc")
	e.poll()

	veille := e.browser().createLibrary(libForm("Veille", "tech"))
	m := e.kobo.sync()
	wantLibrary(t, m, veille, tech)
	if _, ok := wantDoc(t, m, misc).Ranks[veille]; ok {
		t.Error("the misc document is in Veille")
	}
}

func TestE2E_DeleteCollection(t *testing.T) {
	e := newWebEnv(t)
	unread, read := e.addLabelled("b1", "tech"), e.addLabelled("b2", "tech")
	e.poll()
	b := e.browser()
	veille := b.createLibrary(libForm("Veille", "tech"))
	e.kobo.sync()
	e.kobo.setPosition(read, 0.4)
	e.kobo.sync()
	e.kobo.markRead(read)
	e.kobo.sync()
	e.poll() // archives it in Readeck and reads the echo back
	m := e.kobo.sync()
	wantLibrary(t, m, "unread", unread)
	wantLibrary(t, m, veille, unread, read)
	state := wantDoc(t, m, read).State
	if state.Status != "read" {
		t.Fatalf("state = %+v, want read", state)
	}

	b.deleteLibrary(veille)
	m = e.kobo.sync()
	wantDoc(t, m, unread)
	wantNoDoc(t, m, read)
	e.poll()

	lus := b.createLibrary(libForm("Lus", "tech"))
	m = e.kobo.sync()
	wantLibrary(t, m, lus, unread, read)
	if got := wantDoc(t, m, read).State; got != state {
		t.Fatalf("state = %+v, want it kept: %+v", got, state)
	}
}

func TestE2E_WebDeviceTokenSyncs(t *testing.T) {
	e := newWebEnv(t)
	e.addLabelled("b1", "tech")
	e.poll()
	b := e.browser()
	d := &device{e: e, name: "Liseuse web", token: b.addDevice("Liseuse web", "crosspoint"), docs: map[string]*localDoc{}}
	if line := b.deviceLine(d.name); !strings.Contains(line, "dernière synchronisation jamais") {
		t.Fatalf("line before any sync = %s, want a last sync of jamais", line)
	}
	wantLibrary(t, d.sync(), "unread", docID("readeck", "b1"))
	if line := b.deviceLine(d.name); strings.Contains(line, "jamais") {
		t.Fatalf("last sync still jamais after a sync: %s", line)
	}
}

func TestE2E_RevokedDeviceRefused(t *testing.T) {
	e := newWebEnv(t)
	e.addLabelled("b1", "tech")
	e.poll()
	file := wantDoc(t, e.kobo.sync(), docID("readeck", "b1")).File

	e.browser().revokeDevice(e.kobo.name)
	if status, body := e.kobo.send(); status != http.StatusUnauthorized {
		t.Errorf("sync = %d %s, want 401", status, body)
	}
	if status, _ := e.kobo.download(file); status != http.StatusUnauthorized {
		t.Errorf("download = %d, want 401", status)
	}
	wantDoc(t, e.x4.sync(), docID("readeck", "b1"))
}

func TestE2E_EditDoesNotTouchOtherUser(t *testing.T) {
	e := newEnvOpts(t, envOpts{web: true, claire: true})
	e.addLabelled("b1", "tech")
	e.claireRd.add("c1", "Claire's", epub("c1"))
	e.claireRd.change("c1", func(b *fakeBookmark) { b.Labels = []string{"tech"} })
	e.poll()

	claire := e.browserAs("claire")
	hers := claire.createLibrary(libForm("Veille", "tech"))
	cd := &device{e: e, name: "Kobo de Claire", token: claire.addDevice("Kobo de Claire", "kobo"), docs: map[string]*localDoc{}}
	before := cd.sync()
	if got := before.library(hers); len(got) != 1 {
		t.Fatalf("claire's collection = %v, want her bookmark", got)
	}

	g := e.browser()
	mine := g.createLibrary(libForm("Veille", "tech"))
	g.editLibrary(mine, libForm("Veille 2", "misc"))
	g.editLibrary("unread", libForm("Toutes", "tech"))
	g.deleteLibrary(mine)
	g.deleteLibrary("unread")
	for _, p := range []webPage{
		g.get("/web/libraries/" + hers),
		g.post("/web/libraries/"+hers, libForm("Volée", "tech")),
		g.get("/web/libraries/" + hers + "/delete"),
		g.post("/web/libraries/"+hers+"/delete", nil),
	} {
		if p.status != http.StatusNotFound {
			t.Errorf("claire's collection under gaugendre's session: %d on %s, want 404", p.status, p.path)
		}
	}
	if after := cd.sync(); !reflect.DeepEqual(after, before) {
		t.Fatalf("claire's manifest changed:\n%+v\nwant\n%+v", after, before)
	}
}

func TestE2E_CollectionFormOffersBookOrbit(t *testing.T) {
	e := newEnvOpts(t, envOpts{web: true, bookorbit: true})
	id := e.bo.add("Dune", []string{"sf"}, epubFile(testEPUB("One")))
	e.poll()

	b := e.browser()
	if p := b.get("/web/libraries/new"); p.status != http.StatusOK ||
		!regexp.MustCompile(`<input type="checkbox"[^>]* name="sources" value="bookorbit"`).MatchString(p.body) {
		t.Fatalf("form = %d, no bookorbit checkbox\n%s", p.status, p.body)
	}
	form := libForm("Romans", "sf")
	form.Set("sources", "bookorbit")
	romans := b.createLibrary(form)
	wantLibrary(t, e.kobo.sync(), romans, bookID(id))
}

func TestE2E_GroupFromTheWebReachesDevice(t *testing.T) {
	e := newWebEnv(t)
	goDoc, rustDoc := e.addLabelled("b1", "go"), e.addLabelled("b2", "rust")
	e.poll()

	b := e.browser()
	form := libForm("Veille", "")
	form.Set("repeat", "label")
	home := b.wantHome(b.post("/web/groups/new", form))
	m := regexp.MustCompile(`href="/web/groups/([^/"]+)"`).FindAllStringSubmatch(home, -1)
	var gid string
	for _, l := range m {
		if l[1] != "new" {
			gid = l[1]
		}
	}
	if gid == "" {
		t.Fatalf("no group link on the home page\n%s", home)
	}

	man := e.kobo.sync()
	wantLibrary(t, man, gid+":go", goDoc)
	wantLibrary(t, man, gid+":rust", rustDoc)
	for _, id := range []string{gid + ":go", gid + ":rust"} {
		i := slices.IndexFunc(man.Libraries, func(l wireLibrary) bool { return l.ID == id })
		if i < 0 || man.Libraries[i].Group != gid {
			t.Errorf("library %s missing or not in group %s: %+v", id, gid, man.Libraries)
		}
	}
	if len(man.Groups) != 1 || man.Groups[0].ID != gid || man.Groups[0].Name != "Veille" {
		t.Errorf("groups = %+v", man.Groups)
	}
}

func TestE2E_PollFromTheWebImportsNow(t *testing.T) {
	e := newWebEnv(t)
	doc := e.addLabelled("b1", "tech")
	b := e.browser()
	if p := b.post("/web/poll", nil); p.status != http.StatusOK || p.path != "/web/config" {
		t.Fatalf("landed on %s with %d, want the configuration page", p.path, p.status)
	}
	e.polls.Wait()
	wantDoc(t, e.kobo.sync(), doc)
	if p := b.get("/web/config"); !strings.Contains(p.body, "Interrogation manuelle terminée le ") {
		t.Errorf("the page does not say the poll finished:\n%s", p.body)
	}
}

// The lock itself is tested in package files; this checks the manual poll takes
// the same one. Were it not to, the poll would still have to outlast the sleep
// for the test to pass wrongly.
func TestE2E_PollFromTheWebUsesThePollLock(t *testing.T) {
	e := newWebEnv(t)
	doc := e.addLabelled("b1", "tech")
	// Held as the timer's poll would hold it.
	unlock, err := files.Lock(t.Context(), filepath.Join(e.stateDir, "poll.lock"))
	if err != nil {
		t.Fatal(err)
	}
	b := e.browser()
	b.post("/web/poll", nil)
	time.Sleep(500 * time.Millisecond)
	if _, found, err := e.app.store.Document(t.Context(), e2eUser, reading.DocumentID(doc)); err != nil || found {
		t.Fatalf("the poll from the web ran while the lock was held (found %v, err %v)", found, err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	e.polls.Wait()
	if r := e.polls.Last(e2eUser); r.Running || r.Err != "" {
		t.Fatalf("after the lock is released: %+v", r)
	}
	wantDoc(t, e.kobo.sync(), doc)
}
