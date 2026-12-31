package web_test

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

func (h *harness) post(target string, form url.Values, header ...string) result {
	h.t.Helper()
	req, err := http.NewRequest(http.MethodPost, h.ui.URL+target, strings.NewReader(form.Encode()))
	if err != nil {
		h.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	return h.send(req)
}

// loggedIn is a harness whose browser holds alice's session.
func loggedIn(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.login()
	return h
}

func wantBody(t *testing.T, r result, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(r.body, p) {
			t.Errorf("%s %s: body lacks %q\n%s", r.Request.Method, r.Request.URL.Path, p, r.body)
		}
	}
}

func (h *harness) libraries(user reading.UserID) []hub.Library {
	h.t.Helper()
	libs, err := h.store.Libraries(h.t.Context(), user)
	if err != nil {
		h.t.Fatal(err)
	}
	return libs
}

func (h *harness) putLibraries(user reading.UserID, libs ...hub.Library) {
	h.t.Helper()
	if err := h.store.PutLibraries(h.t.Context(), user, libs); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) devices(user reading.UserID) []hub.DeviceInfo {
	h.t.Helper()
	devs, err := h.store.UserDevices(h.t.Context(), user)
	if err != nil {
		h.t.Fatal(err)
	}
	return devs
}

func libForm(name string) url.Values {
	return url.Values{
		"name": {name}, "sources": {"src"}, "labels": {""}, "status": {"unread", "reading", "read"},
		"sort1_field": {"added"}, "sort2_field": {""}, "max": {"0"},
	}
}

func TestWeb_RoutesWithoutSession(t *testing.T) {
	h := newHarness(t)
	for _, path := range []string{
		"/web/", "/web/config", "/web/devices/new", "/web/devices/d1/revoke",
		"/web/libraries/new", "/web/libraries/l1", "/web/libraries/l1/delete",
		"/web/groups/new", "/web/groups/g1", "/web/groups/g1/delete", "/web/order",
		"/web/import", "/web/import/i1/delete",
	} {
		wantRedirect(t, h.get(path), http.StatusSeeOther, "/web/login")
		wantRedirect(t, h.do(http.MethodHead, path), http.StatusSeeOther, "/web/login")
	}
	for _, path := range []string{
		"/web/devices", "/web/devices/d1/revoke",
		"/web/libraries/new", "/web/libraries/l1", "/web/libraries/l1/delete",
		"/web/groups/new", "/web/groups/g1", "/web/groups/g1/delete",
		"/web/libraries/l1/move", "/web/groups/g1/move",
		"/web/import", "/web/import/i1/retry", "/web/import/i1/delete",
	} {
		r := h.post(path, libForm("x"))
		wantStatus(t, r, http.StatusUnauthorized)
		wantBody(t, r, `href="/web/login"`)
	}
}

func TestWeb_DeviceDates(t *testing.T) {
	h := loggedIn(t)
	ctx := t.Context()
	if err := h.store.PutDevice(ctx, "alice", "old", "Vieille", hub.Kobo, "h1", time.Time{}); err != nil {
		t.Fatal(err)
	}
	added := time.Date(2026, 7, 14, 10, 30, 0, 0, time.UTC) // 12:30 in Paris
	if err := h.store.PutDevice(ctx, "alice", "new", "Neuve", hub.CrossPoint, "h2", added); err != nil {
		t.Fatal(err)
	}
	if err := h.store.TouchDevice(ctx, "old", time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	config := h.get("/web/config")
	wantStatus(t, config, http.StatusOK)
	row := func(name string) string {
		m := configLine(config.body, name)
		if m == "" {
			t.Fatalf("no line for %s:\n%s", name, config.body)
		}
		return m
	}
	if r := row("Vieille"); strings.Contains(r, "ajoutée") || !strings.Contains(r, "02/01/2026 04:04") {
		t.Errorf("old device line: %s", r)
	}
	if r := row("Neuve"); !strings.Contains(r, "14/07/2026 12:30") || !strings.Contains(r, "jamais") || !strings.Contains(r, "crosspoint") {
		t.Errorf("new device line: %s", r)
	}
}

func TestWeb_DatesInBrowserTimeZone(t *testing.T) {
	h := loggedIn(t)
	added := time.Date(2026, 7, 14, 22, 30, 0, 0, time.UTC)
	if err := h.store.PutDevice(t.Context(), "alice", "new", "Neuve", hub.CrossPoint, "h2", added); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(h.ui.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ zone, want string }{
		{"", "15/07/2026 00:30"}, // Paris
		{"America/New_York", "14/07/2026 18:30"},
		{"Asia/Kolkata", "15/07/2026 04:00"},
		{"Etc/GMT+5", "14/07/2026 17:30"},
		{"UTC", "14/07/2026 22:30"},
		{"Local", "15/07/2026 00:30"},
		{"Nowhere/Land", "15/07/2026 00:30"},
		{"../../etc/passwd", "15/07/2026 00:30"},
	} {
		h.client.Jar.SetCookies(u, []*http.Cookie{{Name: "tz", Value: tc.zone, Path: "/web", Secure: true}})
		r := h.get("/web/config")
		wantStatus(t, r, http.StatusOK)
		if line := configLine(r.body, "Neuve"); !strings.Contains(line, tc.want) {
			t.Errorf("zone %q: no %q in %s", tc.zone, tc.want, line)
		}
	}
	wantBody(t, h.get("/web/config"), `<script src="/web/static/timezone.js?v=`)
}

// configLine returns the configuration page's line of the device or source named name.
func configLine(body, name string) string {
	return regexp.MustCompile(`(?s)<li class="line"><span class="name">` + regexp.QuoteMeta(name) + `</span>.*?</li>`).FindString(body)
}

func TestWeb_ConfigPage(t *testing.T) {
	h := loggedIn(t)
	if err := h.store.PutDevice(t.Context(), "alice", "d1", "Liseuse", hub.Kobo, "h1", time.Now()); err != nil {
		t.Fatal(err)
	}
	r := h.get("/web/config")
	wantStatus(t, r, http.StatusOK)
	wantBody(t, r, `href="/web/config" aria-current="page"`, `href="/web/devices/new"`, "/web/devices/d1/revoke")
	if configLine(r.body, "Liseuse") == "" || configLine(r.body, "src") == "" {
		t.Errorf("devices or sources not listed:\n%s", r.body)
	}
	if home := h.get("/web/").body; strings.Contains(home, "/web/devices/d1/revoke") {
		t.Errorf("the home page lists devices:\n%s", home)
	}
}

func TestWeb_UnknownPath404(t *testing.T) {
	h := loggedIn(t)
	for _, path := range []string{"/web/nope", "/web/libraries/l1/preview", "/web/groups/g1/preview", "/web/config/x"} {
		r := h.get(path)
		wantStatus(t, r, http.StatusNotFound)
		wantBody(t, r, "Introuvable", "Cette page n&#39;existe pas.", `href="/web/config"`, "Se déconnecter")
	}
	r := newHarness(t).get("/web/nope")
	wantStatus(t, r, http.StatusNotFound)
	wantBody(t, r, "Introuvable")
	if strings.Contains(r.body, "/web/config") {
		t.Errorf("navigation without a session:\n%s", r.body)
	}
}

var tokenInput = regexp.MustCompile(`<input[^>]*id="token"[^>]*value="([^"]+)"`)

func TestWeb_AddDevice(t *testing.T) {
	h := loggedIn(t)
	form := h.get("/web/devices/new")
	wantStatus(t, form, http.StatusOK)

	r := h.post("/web/devices", url.Values{"name": {" Kobo Libra "}, "client": {"kobo"}})
	wantStatus(t, r, http.StatusOK)
	if got := r.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
	m := tokenInput.FindStringSubmatch(r.body)
	if m == nil {
		t.Fatalf("no token input:\n%s", r.body)
	}
	token := html.UnescapeString(m[1])
	wantBody(t, r, "readonly", "[reader-hub]", `url = "`+deviceURL+`"`, `token = "`+m[1]+`"`)
	user, dev, err := h.store.DeviceUser(t.Context(), hub.TokenHash(token))
	if err != nil || user != "alice" {
		t.Fatalf("DeviceUser = %s, %v; want alice", user, err)
	}
	if strings.Contains(h.logs.String(), token) || !strings.Contains(h.logs.String(), "device="+string(dev)) {
		t.Errorf("logs should name the device, never its token:\n%s", h.logs)
	}
	wantBody(t, h.get("/web/config"), "Kobo Libra", "jamais", "/web/devices/"+string(dev)+"/revoke")

	empty := h.post("/web/devices", url.Values{"name": {"  "}, "client": {"kobo"}})
	wantStatus(t, empty, http.StatusUnprocessableEntity)
	if !regexp.MustCompile(`<input[^>]*id="name"[^>]*aria-invalid="true"`).MatchString(empty.body) {
		t.Errorf("name not flagged:\n%s", empty.body)
	}
	wantStatus(t, h.post("/web/devices", url.Values{"name": {"x"}, "client": {"nook"}}), http.StatusUnprocessableEntity)
	if n := len(h.devices("alice")); n != 1 {
		t.Errorf("%d devices; want 1", n)
	}
}

func TestWeb_RevokeDevice(t *testing.T) {
	h := loggedIn(t)
	token := "device-token"
	if err := h.store.PutDevice(t.Context(), "alice", "d1", "Kobo", hub.Kobo, hub.TokenHash(token), time.Now()); err != nil {
		t.Fatal(err)
	}
	confirm := h.get("/web/devices/d1/revoke")
	wantStatus(t, confirm, http.StatusOK)
	wantBody(t, confirm, html.EscapeString("La liseuse ne pourra plus se synchroniser. Ses lectures déjà synchronisées sont conservées."), "Kobo")

	wantRedirect(t, h.post("/web/devices/d1/revoke", nil), http.StatusSeeOther, "/web/config")
	if strings.Contains(h.get("/web/config").body, "/web/devices/d1/revoke") {
		t.Error("device still listed")
	}
	if _, _, err := h.store.DeviceUser(t.Context(), hub.TokenHash(token)); err == nil {
		t.Error("revoked token still resolves")
	}
	if !strings.Contains(h.logs.String(), "msg=\"device revoked\" user=alice device=d1") {
		t.Errorf("revoke not logged:\n%s", h.logs)
	}
}

func TestWeb_LibraryLifecycle(t *testing.T) {
	h := loggedIn(t)
	for i, labels := range [][]string{{"tech"}, {"other"}} {
		d := hub.Document{ID: reading.DocumentID("doc" + string(rune('0'+i))), User: "alice", Source: "src", UpstreamID: "u", Labels: labels, AddedAt: time.Now()}
		if err := h.store.PutDocument(t.Context(), d); err != nil {
			t.Fatal(err)
		}
		if err := h.store.PutState(t.Context(), "alice", d.ID, reading.NewState("")); err != nil {
			t.Fatal(err) // the poller stores a state with every document
		}
	}
	wantStatus(t, h.get("/web/libraries/new"), http.StatusOK)

	form := libForm("Tech")
	form.Set("labels", " tech, ,news ")
	form.Set("excluded_labels", " hors-liseuse , ")
	form.Set("excluded_series", " Fondation , ")
	form["status"] = []string{"unread", "reading"}
	form.Set("sort1_field", "title")
	form.Set("sort2_field", "added")
	form.Set("sort2_desc", "on")
	form.Set("max", "5")
	wantRedirect(t, h.post("/web/libraries/new", form), http.StatusSeeOther, "/web/")
	libs := h.libraries("alice")
	if len(libs) != 1 {
		t.Fatalf("libraries = %+v", libs)
	}
	lib := libs[0]
	want := hub.Library{ID: lib.ID, Name: "Tech", Sources: []string{"src"}, Labels: []string{"tech", "news"}, ExcludedLabels: []string{"hors-liseuse"},
		ExcludedSeries: []string{"Fondation"}, Status: hub.NotRead, Sort: []hub.SortKey{{Field: hub.SortTitle}, {Field: hub.SortAdded, Desc: true}}, Max: 5}
	if lib.Name != want.Name || !slices.Equal(lib.Labels, want.Labels) || !slices.Equal(lib.ExcludedLabels, want.ExcludedLabels) ||
		!slices.Equal(lib.ExcludedSeries, want.ExcludedSeries) || !slices.Equal(lib.Sources, want.Sources) ||
		lib.Status != want.Status || !slices.Equal(lib.Sort, want.Sort) || lib.Max != want.Max {
		t.Errorf("library = %+v; want %+v", lib, want)
	}
	home := h.get("/web/")
	wantBody(t, home, "Tech", "sauf hors-liseuse", " · sauf les séries Fondation", "1 document ›", "/web/libraries/"+string(lib.ID))

	edit := h.get("/web/libraries/" + string(lib.ID))
	wantStatus(t, edit, http.StatusOK)
	wantBody(t, edit, `value="tech, news"`, `value="hors-liseuse"`, `name="excluded_series" list="series-list" autocomplete="off" data-complete value="Fondation"`, `value="5"`)
	form.Set("name", "Technique")
	wantRedirect(t, h.post("/web/libraries/"+string(lib.ID), form), http.StatusSeeOther, "/web/")
	if libs := h.libraries("alice"); len(libs) != 1 || libs[0].ID != lib.ID || libs[0].Name != "Technique" {
		t.Errorf("after edit: %+v", libs)
	}

	confirm := h.get("/web/libraries/" + string(lib.ID) + "/delete")
	wantStatus(t, confirm, http.StatusOK)
	wantBody(t, confirm, html.EscapeString("Les documents qui ne sont dans aucune autre collection seront retirés des liseuses à leur prochaine synchronisation. L'état de lecture est conservé."))
	wantRedirect(t, h.post("/web/libraries/"+string(lib.ID)+"/delete", nil), http.StatusSeeOther, "/web/")
	if libs := h.libraries("alice"); len(libs) != 0 {
		t.Errorf("after delete: %+v", libs)
	}
	logs := h.logs.String()
	for _, msg := range []string{"library created", "library updated", "library deleted"} {
		if !strings.Contains(logs, `msg="`+msg+`" user=alice library=`+string(lib.ID)) {
			t.Errorf("%s not logged:\n%s", msg, logs)
		}
	}
}

func TestWeb_LibraryErrors(t *testing.T) {
	h := loggedIn(t)
	form := libForm("a/b")
	form.Set("labels", "x, y")
	form.Set("max", "7")
	form.Set("sort1_field", "title")
	r := h.post("/web/libraries/new", form)
	wantStatus(t, r, http.StatusUnprocessableEntity)
	if !regexp.MustCompile(`<input[^>]*id="name"[^>]*aria-invalid="true" aria-describedby="name-error"`).MatchString(r.body) ||
		!strings.Contains(r.body, `id="name-error"`) {
		t.Errorf("name error not linked:\n%s", r.body)
	}
	wantBody(t, r, `value="a/b"`, `value="x, y"`, `value="7"`, `value="title" selected`, `value="src" checked`)

	form = libForm("ok")
	form.Set("max", "abc")
	r = h.post("/web/libraries/new", form)
	wantStatus(t, r, http.StatusUnprocessableEntity)
	if !regexp.MustCompile(`<input[^>]*id="max"[^>]*aria-invalid="true"`).MatchString(r.body) {
		t.Errorf("max not flagged:\n%s", r.body)
	}

	h.putLibraries("alice", hub.Library{Status: hub.AllStatuses, ID: "first", Name: "Un", Sources: []string{"src"}},
		hub.Library{Status: hub.AllStatuses, ID: "second", Name: "Deux", Sources: []string{"src"}})
	wantStatus(t, h.post("/web/libraries/new", libForm("Deux")), http.StatusUnprocessableEntity)
	// The duplicate is the later "Deux", yet the error is the edited collection's.
	r = h.post("/web/libraries/first", libForm("Deux"))
	wantStatus(t, r, http.StatusUnprocessableEntity)
	if !regexp.MustCompile(`<input[^>]*id="name"[^>]*aria-invalid="true"`).MatchString(r.body) {
		t.Errorf("duplicate on edit not on the name:\n%s", r.body)
	}

	h.putLibraries("alice", hub.Library{Status: hub.AllStatuses, ID: "first", Name: "Un", Sources: []string{"src"}},
		hub.Library{Status: hub.AllStatuses, ID: "stale", Name: "Périmée", Sources: []string{"gone"}})
	r = h.post("/web/libraries/first", libForm("Uno"))
	wantStatus(t, r, http.StatusUnprocessableEntity)
	wantBody(t, r, html.EscapeString("La collection « Périmée » est invalide"), `value="Uno"`)
	edit := h.get("/web/libraries/stale")
	wantStatus(t, edit, http.StatusOK)
	wantBody(t, edit, `value="gone" checked`, "plus configurée")
	r = h.post("/web/libraries/first/delete", nil)
	wantStatus(t, r, http.StatusUnprocessableEntity)
	wantBody(t, r, html.EscapeString("La collection « Périmée » est invalide"), `href="/web/libraries/stale"`)
	if libs := h.libraries("alice"); len(libs) != 2 || libs[0].Name != "Un" {
		t.Errorf("libraries changed: %+v", libs)
	}
}

func TestWeb_ForeignIDs404(t *testing.T) {
	h := loggedIn(t)
	if err := h.store.PutDevice(t.Context(), "bob", "bobdev", "Bob", hub.Kobo, "hb", time.Now()); err != nil {
		t.Fatal(err)
	}
	bobLib := hub.Library{Status: hub.AllStatuses, ID: "boblib", Name: "Bob", Sources: []string{"src"}}
	h.putLibraries("bob", bobLib)
	h.putGroups("bob", hub.Group{ID: "bobgroup", Name: "Bob"})
	for _, path := range []string{"/web/devices/bobdev/revoke", "/web/libraries/boblib", "/web/libraries/boblib/delete",
		"/web/groups/bobgroup", "/web/groups/bobgroup/delete"} {
		wantStatus(t, h.get(path), http.StatusNotFound)
		wantStatus(t, h.post(path, libForm("Volée")), http.StatusNotFound)
	}
	if devs := h.devices("bob"); len(devs) != 1 {
		t.Errorf("bob's devices: %+v", devs)
	}
	if libs := h.libraries("bob"); len(libs) != 1 || libs[0].Name != "Bob" {
		t.Errorf("bob's libraries: %+v", libs)
	}
	if libs := h.libraries("alice"); len(libs) != 0 {
		t.Errorf("alice's libraries: %+v", libs)
	}
	if groups := h.groups("bob"); len(groups) != 1 || groups[0].Name != "Bob" {
		t.Errorf("bob's groups: %+v", groups)
	}
	if groups := h.groups("alice"); len(groups) != 0 {
		t.Errorf("alice's groups: %+v", groups)
	}
}

func TestWeb_CrossOriginPostRefused(t *testing.T) {
	h := loggedIn(t)
	h.putLibraries("alice", hub.Library{Status: hub.AllStatuses, ID: "l1", Name: "Un", Sources: []string{"src"}})
	for _, site := range []string{"same-site", "cross-site"} {
		wantStatus(t, h.post("/web/libraries/l1/delete", nil, "Sec-Fetch-Site", site), http.StatusForbidden)
		if len(h.libraries("alice")) != 1 {
			t.Fatalf("library deleted by a %s POST", site)
		}
	}
	wantRedirect(t, h.post("/web/libraries/l1/delete", nil, "Sec-Fetch-Site", "same-origin"), http.StatusSeeOther, "/web/")
	if len(h.libraries("alice")) != 0 {
		t.Error("same-origin POST did not delete")
	}
}

func TestWeb_Accessibility(t *testing.T) {
	h := loggedIn(t)
	inputs := regexp.MustCompile(`<input[^>]*>`)
	id := regexp.MustCompile(`\bid="([^"]+)"`)
	h.putGroups("alice", hub.Group{ID: "g1", Name: "Un"})
	for _, path := range []string{"/web/devices/new", "/web/libraries/new", "/web/groups/new", "/web/groups/g1"} {
		r := h.get(path)
		wantStatus(t, r, http.StatusOK)
		wantBody(t, r, `lang="fr"`, "<fieldset", "<legend>")
		if strings.Count(r.body, "<script") != strings.Count(r.body, "<script src=") {
			t.Errorf("%s has an inline script", path) // the forms work without JavaScript
		}
		for _, in := range inputs.FindAllString(r.body, -1) {
			m := id.FindStringSubmatch(in)
			if m == nil || !strings.Contains(r.body, `<label for="`+m[1]+`"`) {
				t.Errorf("%s: input without a label: %s", path, in)
			}
		}
	}
	for path, legends := range map[string][]string{"/web/libraries/new": {"Sources", "Statut"}, "/web/groups/new": {"Répéter par", "Sources", "Statut"}} {
		body := h.get(path).body
		for _, legend := range legends {
			if !regexp.MustCompile(`<fieldset[^>]*>\s*<legend>` + legend).MatchString(body) {
				t.Errorf("%s: no fieldset with legend %s:\n%s", path, legend, body)
			}
		}
	}
	if sel := h.get("/web/libraries/new").body; !strings.Contains(sel, `<label for="group">`) {
		t.Errorf("group select without a label:\n%s", sel)
	}
}

func TestWeb_SourceStatuses(t *testing.T) {
	h := loggedIn(t)
	ctx := t.Context()
	row := func() string {
		t.Helper()
		config := h.get("/web/config")
		wantStatus(t, config, http.StatusOK)
		m := configLine(config.body, "src")
		if m == "" {
			t.Fatalf("no line for src:\n%s", config.body)
		}
		return m
	}
	if r := row(); !strings.Contains(r, "Jamais interrogée") || strings.Contains(r, "OK") || strings.Contains(r, "Erreur") {
		t.Errorf("never polled: %s", r)
	}
	if err := h.store.PutPollSuccess(ctx, "alice", "src", time.Date(2026, 7, 14, 10, 30, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if r := row(); !strings.Contains(r, "14/07/2026 12:30") || !strings.Contains(r, "OK") {
		t.Errorf("polled: %s", r)
	}
	if err := h.store.PutPollError(ctx, "alice", "src", time.Date(2026, 7, 14, 11, 0, 0, 0, time.UTC), "<b>down</b>"); err != nil {
		t.Fatal(err)
	}
	if r := row(); !strings.Contains(r, "14/07/2026 12:30") || !strings.Contains(r, "Erreur") ||
		!strings.Contains(r, "en erreur depuis 14/07/2026 13:00") || !strings.Contains(r, html.EscapeString("<b>down</b>")) {
		t.Errorf("failing: %s", r)
	}
}

func TestWeb_LibraryPreview(t *testing.T) {
	h := loggedIn(t)
	ctx := t.Context()
	put := func(id, title string, added time.Time, st reading.State, authors, labels []string, site string) {
		t.Helper()
		d := hub.Document{ID: reading.DocumentID(id), User: "alice", Source: "src", UpstreamID: id, Title: title,
			Authors: authors, Labels: labels, Site: site, AddedAt: added}
		if err := h.store.PutDocument(ctx, d); err != nil {
			t.Fatal(err)
		}
		if err := h.store.PutState(ctx, "alice", d.ID, st); err != nil {
			t.Fatal(err)
		}
	}
	state := func(status reading.Status, file reading.FileVersion, spine int, fraction float64) reading.State {
		t.Helper()
		pos, err := reading.NewPosition(1, file, spine, fraction, false)
		if err != nil {
			t.Fatal(err)
		}
		st, err := reading.RestoreState(1, status, pos, 1, "", reading.Writer{})
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	if err := h.store.PutSpine(ctx, reading.Spine{File: "f1", Docs: []reading.SpineDoc{{Hash: "a", TextLen: 100}, {Hash: "b", TextLen: 100}}}); err != nil {
		t.Fatal(err)
	}
	day := func(m time.Month) time.Time { return time.Date(2026, m, 1, 8, 0, 0, 0, time.UTC) }
	put("d1", "Ancien", day(1), state(reading.Reading, "f1", 1, 0.5), []string{"Ann Leckie"}, nil, "")
	put("d2", "Milieu", day(2), reading.NewState(""), nil, nil, "")
	put("d3", "<b>Récent</b>", day(3), reading.NewState(""), nil, []string{"tech", "<i>x</i>"}, "example.org")
	put("d4", "Fini", day(4), state(reading.Read, "", 0, 0), nil, nil, "")
	h.putLibraries("alice", hub.Library{Status: hub.AllStatuses, ID: "l1", Name: "Tout <3", Sources: []string{"src"},
		Sort: []hub.SortKey{{Field: hub.SortAdded, Desc: true}}, Max: 2})
	h.putLibraries("bob", hub.Library{Status: hub.AllStatuses, ID: "boblib", Name: "Bob", Sources: []string{"src"}})

	htmx := []string{"Sec-Fetch-Site", "same-origin", "HX-Request", "true"}
	form := libForm("Tout <3")
	form.Set("sort1_desc", "on")
	form.Set("max", "2")
	r := h.post("/web/libraries/l1/preview", form, htmx...)
	wantStatus(t, r, http.StatusOK)
	// The maximum keeps the two most recent, and the document being read beyond it.
	order := []string{"Fini", html.EscapeString("<b>Récent</b>"), "Ancien"}
	last := -1
	for _, title := range order {
		i := strings.Index(r.body, title)
		if i <= last {
			t.Fatalf("%q not after the previous title:\n%s", title, r.body)
		}
		last = i
	}
	if strings.Contains(r.body, "Milieu") {
		t.Error("Milieu is cut by the maximum")
	}
	wantBody(t, r, "3 documents", "limité à 2", "sur 4",
		"Ann Leckie", "example.org", "tech", html.EscapeString("<i>x</i>"),
		"01/03/2026 09:00", "Lu", "Non lu", "En cours", "75")

	if strings.Contains(r.body, "Tirage aléatoire") {
		t.Error("a sorted collection shows the random note")
	}
	h.putLibraries("alice", hub.Library{Status: hub.AllStatuses, ID: "rnd", Name: "Reco", Sources: []string{"src"},
		Sort: []hub.SortKey{{Field: hub.SortRandom}}})
	random := libForm("Reco")
	random.Set("sort1_field", "random")
	wantBody(t, h.post("/web/libraries/rnd/preview", random, htmx...), "Tirage aléatoire : la liseuse recevra un autre tirage à chaque synchronisation.")
	wantBody(t, h.get("/web/libraries/rnd"), `<option value="random" selected>`)
	wantBody(t, h.get("/web/"), "Aléatoire")

	wantStatus(t, h.post("/web/libraries/nope/preview", form, htmx...), http.StatusNotFound)
	wantStatus(t, h.post("/web/libraries/boblib/preview", form, htmx...), http.StatusNotFound)
	wantStatus(t, h.get("/web/libraries/l1/preview"), http.StatusNotFound) // the read-only page is gone
}

// The form's live preview renders the posted values without saving them.
func TestWeb_LivePreview(t *testing.T) {
	h := loggedIn(t)
	for _, d := range []hub.Document{
		{ID: "d1", User: "alice", Source: "src", UpstreamID: "d1", Title: "Étiqueté", Labels: []string{"tech"}},
		{ID: "d2", User: "alice", Source: "src", UpstreamID: "d2", Title: "Autre"},
		{ID: "d3", User: "alice", Source: "src", UpstreamID: "d3", Title: "<i>x</i>", Labels: []string{"tech"}},
	} {
		if err := h.store.PutDocument(t.Context(), d); err != nil {
			t.Fatal(err)
		}
		if err := h.store.PutState(t.Context(), "alice", d.ID, reading.NewState("")); err != nil {
			t.Fatal(err)
		}
	}
	h.putLibraries("alice", hub.Library{Status: hub.AllStatuses, ID: "l1", Name: "Un", Sources: []string{"src"}})
	h.putLibraries("bob", hub.Library{Status: hub.AllStatuses, ID: "boblib", Name: "Bob", Sources: []string{"src"}})
	htmx := []string{"Sec-Fetch-Site", "same-origin", "HX-Request", "true"}

	wantBody(t, h.get("/web/libraries/l1"), `hx-post="/web/libraries/l1/preview"`)
	wantBody(t, h.get("/web/libraries/new"), `hx-post="/web/libraries/new/preview"`)

	form := libForm("Renommée")
	form.Set("labels", "tech")
	r := h.post("/web/libraries/l1/preview", form, htmx...)
	wantStatus(t, r, http.StatusOK)
	wantBody(t, r, html.EscapeString("Étiqueté"), html.EscapeString("<i>x</i>"), "2 documents")
	if strings.Contains(r.body, "Autre") || strings.Contains(r.body, "<i>x</i>") || strings.Contains(r.body, "<html") {
		t.Errorf("not the filtered fragment:\n%s", r.body)
	}
	wantBody(t, h.post("/web/libraries/new/preview", libForm("Deux"), htmx...), "3 documents")
	if libs := h.libraries("alice"); len(libs) != 1 || libs[0].Name != "Un" {
		t.Errorf("preview saved: %+v", libs)
	}

	for _, c := range []struct {
		path string
		form url.Values
		want string
	}{
		{"/web/libraries/new/preview", libForm(""), "Le nom est obligatoire."},
		{"/web/libraries/new/preview", libForm("Un"), "Une autre collection porte déjà ce nom."},
		{"/web/libraries/l1/preview", url.Values{"name": {"Un"}, "status": {"any"}, "max": {"abc"}}, "Un nombre entier est attendu."},
	} {
		r := h.post(c.path, c.form, htmx...)
		wantStatus(t, r, http.StatusUnprocessableEntity)
		wantBody(t, r, html.EscapeString(c.want))
		if strings.Contains(r.body, "<html") {
			t.Errorf("not a fragment:\n%s", r.body)
		}
	}

	wantStatus(t, h.post("/web/libraries/boblib/preview", libForm("Volée"), htmx...), http.StatusNotFound)
	wantStatus(t, h.post("/web/libraries/l1/preview", libForm("Un"), "Sec-Fetch-Site", "cross-site"), http.StatusForbidden)
	wantStatus(t, h.post("/web/libraries/l1/preview", libForm("Un"), "Origin", "https://evil.example"), http.StatusForbidden)
	wantStatus(t, newHarness(t).post("/web/libraries/l1/preview", libForm("Un")), http.StatusUnauthorized)
	r = newHarness(t).post("/web/libraries/l1/preview", libForm("Un"), "HX-Request", "true")
	wantStatus(t, r, http.StatusUnauthorized)
	wantBody(t, r, `<a href="/web/login">se reconnecter</a>`)
	if strings.Contains(r.body, "<html") {
		t.Errorf("not a fragment:\n%s", r.body)
	}
}

func TestWeb_LibraryFormAuthorsSeries(t *testing.T) {
	h := loggedIn(t)
	form := libForm("Lupin")
	form.Set("authors", " Leblanc, Verne ")
	form.Set("series", "Arsène Lupin")
	form.Set("sort1_field", "series")
	form.Set("sort2_field", "author")
	form.Set("sort2_desc", "on")
	wantRedirect(t, h.post("/web/libraries/new", form), http.StatusSeeOther, "/web/")
	libs := h.libraries("alice")
	if len(libs) != 1 {
		t.Fatalf("libraries = %+v", libs)
	}
	lib := libs[0]
	if !slices.Equal(lib.Authors, []string{"Leblanc", "Verne"}) || !slices.Equal(lib.Series, []string{"Arsène Lupin"}) ||
		!slices.Equal(lib.Sort, []hub.SortKey{{Field: hub.SortSeries}, {Field: hub.SortAuthor, Desc: true}}) {
		t.Errorf("library = %+v", lib)
	}
	edit := h.get("/web/libraries/" + string(lib.ID))
	wantBody(t, edit, `value="Leblanc, Verne"`, `value="Arsène Lupin"`, `<option value="series" selected>`, `<option value="author" selected>`)
	wantBody(t, h.get("/web/"), "Série ↑, Auteur ↓")
}

func (h *harness) groups(user reading.UserID) []hub.Group {
	h.t.Helper()
	groups, err := h.store.Groups(h.t.Context(), user)
	if err != nil {
		h.t.Fatal(err)
	}
	return groups
}

func (h *harness) putGroups(user reading.UserID, groups ...hub.Group) {
	h.t.Helper()
	if err := h.store.PutGroups(h.t.Context(), user, groups); err != nil {
		h.t.Fatal(err)
	}
}

func groupForm(name, repeat string) url.Values {
	f := libForm(name)
	f.Set("repeat", repeat)
	return f
}

func TestWeb_GroupLifecycle(t *testing.T) {
	h := loggedIn(t)
	wantStatus(t, h.get("/web/groups/new"), http.StatusOK)

	wantRedirect(t, h.post("/web/groups/new", groupForm("Lectures", "none")), http.StatusSeeOther, "/web/")
	form := groupForm("Veille", "label")
	form.Set("labels", "go, rust")
	form.Set("sort1_field", "title")
	form.Set("max", "3")
	wantRedirect(t, h.post("/web/groups/new", form), http.StatusSeeOther, "/web/")
	groups := h.groups("alice")
	if len(groups) != 2 || groups[0].Name != "Lectures" || groups[0].Repeat != nil || groups[1].Name != "Veille" || groups[1].Repeat == nil {
		t.Fatalf("groups = %+v", groups)
	}
	plain, veille := groups[0], groups[1]
	tpl := veille.Repeat.Template
	if veille.Repeat.By != hub.RepeatLabel || !slices.Equal(tpl.Sources, []string{"src"}) || !slices.Equal(tpl.Labels, []string{"go", "rust"}) ||
		!slices.Equal(tpl.Sort, []hub.SortKey{{Field: hub.SortTitle}}) || tpl.Max != 3 {
		t.Errorf("repeat = %+v", veille.Repeat)
	}
	edit := h.get("/web/groups/" + string(veille.ID))
	wantStatus(t, edit, http.StatusOK)
	wantBody(t, edit, `value="Veille"`, `value="label" checked`, `value="go, rust"`, `value="3"`, `<option value="title" selected>`)

	wantRedirect(t, h.post("/web/groups/"+string(plain.ID), groupForm("Lectures", "author")), http.StatusSeeOther, "/web/")
	if g := h.groups("alice")[0]; g.Repeat == nil || g.Repeat.By != hub.RepeatAuthor {
		t.Errorf("after repeat=author: %+v", g)
	}
	wantRedirect(t, h.post("/web/groups/"+string(plain.ID), groupForm("Lectures 2", "none")), http.StatusSeeOther, "/web/")
	if g := h.groups("alice")[0]; g.ID != plain.ID || g.Name != "Lectures 2" || g.Repeat != nil {
		t.Errorf("after repeat=none: %+v", g)
	}

	h.putLibraries("alice", hub.Library{Status: hub.AllStatuses, ID: "l1", Name: "Un", Sources: []string{"src"}, Group: plain.ID})
	confirm := h.get("/web/groups/" + string(plain.ID) + "/delete")
	wantStatus(t, confirm, http.StatusOK)
	wantBody(t, confirm, html.EscapeString("Ses collections faites à la main restent, sans groupe. Les collections générées disparaissent des liseuses à leur prochaine synchronisation."))
	wantRedirect(t, h.post("/web/groups/"+string(plain.ID)+"/delete", nil), http.StatusSeeOther, "/web/")
	if groups := h.groups("alice"); len(groups) != 1 || groups[0].ID != veille.ID {
		t.Errorf("after delete: %+v", groups)
	}
	if libs := h.libraries("alice"); len(libs) != 1 || libs[0].Group != "" {
		t.Errorf("collection after group delete: %+v", libs)
	}
	logs := h.logs.String()
	for _, msg := range []string{"group created", "group updated", "group deleted"} {
		if !strings.Contains(logs, `msg="`+msg+`" user=alice group=`) {
			t.Errorf("%s not logged:\n%s", msg, logs)
		}
	}
}

func TestWeb_LibraryFormGroup(t *testing.T) {
	h := loggedIn(t)
	h.putGroups("alice", hub.Group{ID: "g1", Name: "Lectures"}, hub.Group{ID: "g2", Name: "Autres"},
		hub.Group{ID: "g3", Name: "zéro"}, hub.Group{ID: "g4", Name: "Écrits"})
	form := libForm("Un")
	form.Set("group", "g2")
	wantRedirect(t, h.post("/web/libraries/new", form), http.StatusSeeOther, "/web/")
	libs := h.libraries("alice")
	if len(libs) != 1 || libs[0].Group != "g2" {
		t.Fatalf("libraries = %+v", libs)
	}
	edit := h.get("/web/libraries/" + string(libs[0].ID))
	wantBody(t, edit, `<select id="group" name="group">`, `<option value="g2" selected>Autres</option>`, `<option value="g1">Lectures</option>`)
	// By name, ignoring case and accents.
	if got := regexp.MustCompile(`<option value="(g\d)"`).FindAllStringSubmatch(edit.body, -1); len(got) != 4 ||
		got[0][1] != "g2" || got[1][1] != "g4" || got[2][1] != "g1" || got[3][1] != "g3" {
		t.Errorf("group options = %v, want g2 g4 g1 g3", got)
	}

	form.Set("group", "gone")
	r := h.post("/web/libraries/"+string(libs[0].ID), form)
	wantStatus(t, r, http.StatusUnprocessableEntity)
	wantBody(t, r, "Ce groupe n&#39;existe plus.")
	form.Set("group", "")
	wantRedirect(t, h.post("/web/libraries/"+string(libs[0].ID), form), http.StatusSeeOther, "/web/")
	if libs := h.libraries("alice"); libs[0].Group != "" {
		t.Errorf("group not cleared: %+v", libs)
	}
}

func TestWeb_GroupErrors(t *testing.T) {
	h := loggedIn(t)
	for _, c := range []struct {
		form url.Values
		want string
	}{
		{groupForm("", "none"), "Le nom est obligatoire."},
		{func() url.Values { f := groupForm("Veille", "label"); f.Del("sources"); return f }(), "Au moins une source est obligatoire."},
		{groupForm("Veille", "tag"), "Le critère de répétition est inconnu."},
	} {
		r := h.post("/web/groups/new", c.form)
		wantStatus(t, r, http.StatusUnprocessableEntity)
		wantBody(t, r, html.EscapeString(c.want))
	}
	if groups := h.groups("alice"); len(groups) != 0 {
		t.Errorf("groups = %+v", groups)
	}

	// Another stored group, or collection, is invalid: a source left the configuration.
	h.putGroups("alice", hub.Group{ID: "g1", Name: "Un"},
		hub.Group{ID: "stale", Name: "Périmé", Repeat: &hub.Repeat{By: hub.RepeatLabel, Template: hub.Library{Status: hub.AllStatuses, Sources: []string{"gone"}}}})
	r := h.post("/web/groups/g1", groupForm("Uno", "none"))
	wantStatus(t, r, http.StatusUnprocessableEntity)
	wantBody(t, r, html.EscapeString("Le groupe « Périmé » est invalide : une source n'est plus configurée."), `href="/web/groups/stale"`, `value="Uno"`)
	r = h.post("/web/groups/g1/delete", nil)
	wantStatus(t, r, http.StatusUnprocessableEntity)
	wantBody(t, r, html.EscapeString("Le groupe « Périmé » est invalide"), `href="/web/groups/stale"`)
	edit := h.get("/web/groups/stale")
	wantStatus(t, edit, http.StatusOK)
	wantBody(t, edit, `value="gone" checked`, "plus configurée")

	h.putGroups("alice", hub.Group{ID: "g1", Name: "Un"})
	h.putLibraries("alice", hub.Library{Status: hub.AllStatuses, ID: "old", Name: "Vieille", Sources: []string{"gone"}})
	r = h.post("/web/groups/g1", groupForm("Uno", "none"))
	wantStatus(t, r, http.StatusUnprocessableEntity)
	wantBody(t, r, html.EscapeString("La collection « Vieille » est invalide"), `href="/web/libraries/old"`)
	if groups := h.groups("alice"); groups[0].Name != "Un" {
		t.Errorf("groups changed: %+v", groups)
	}
}

func TestWeb_HomeShowsGroups(t *testing.T) {
	h := loggedIn(t)
	for i, labels := range [][]string{{"go"}, {"go", "ci/cd"}, {"rust"}} {
		d := hub.Document{ID: reading.DocumentID("doc" + string(rune('0'+i))), User: "alice", Source: "src", UpstreamID: "u", Labels: labels, AddedAt: time.Now()}
		if err := h.store.PutDocument(t.Context(), d); err != nil {
			t.Fatal(err)
		}
		if err := h.store.PutState(t.Context(), "alice", d.ID, reading.NewState("")); err != nil {
			t.Fatal(err)
		}
	}
	h.putGroups("alice",
		hub.Group{ID: "veille", Name: "Veille", Repeat: &hub.Repeat{By: hub.RepeatLabel, Template: hub.Library{Status: hub.AllStatuses, Sources: []string{"src"}, Labels: []string{"go", "ci/cd"}}}},
		hub.Group{ID: "plain", Name: "À la main"})
	h.putLibraries("alice",
		hub.Library{Status: hub.AllStatuses, ID: "lone", Name: "Seule", Sources: []string{"src"}},
		hub.Library{Status: hub.AllStatuses, ID: "mine", Name: "Rouille", Sources: []string{"src"}, Labels: []string{"rust"}, Group: "plain"},
		hub.Library{Status: hub.AllStatuses, ID: "notes", Name: "Notes", Sources: []string{"src"}, Group: "veille"}) // hand-made, in a repeating group

	home := h.get("/web/")
	wantStatus(t, home, http.StatusOK)
	wantBody(t, home, "Veille", html.EscapeString("À la main"), "2 collections par étiquette",
		`href="/web/groups/veille"`, `href="/web/groups/plain"`, `href="/web/groups/new"`,
		`href="/web/libraries/mine"`, `href="/web/libraries/notes"`, `href="/web/libraries/lone"`)
	if strings.Contains(home.body, "/web/libraries/veille") {
		t.Errorf("a generated collection is linked:\n%s", home.body)
	}
	lone := regexp.MustCompile(`(?s)<h2>Hors groupe</h2>.*?</section>`).FindString(home.body)
	if !strings.Contains(lone, "Seule") || strings.Contains(lone, "Rouille") || strings.Contains(lone, "Notes") {
		t.Errorf("lone collections card:\n%s", lone)
	}
	line := func(href string) string {
		m := regexp.MustCompile(`(?s)<a class="row[^"]*" href="` + regexp.QuoteMeta(href) + `">.*?</a>`).FindString(home.body)
		if m == "" {
			t.Fatalf("no line to %s:\n%s", href, home.body)
		}
		return m
	}
	for href, want := range map[string]string{"/web/libraries/mine": "1 document ›", "/web/libraries/notes": "3 documents ›",
		"/web/groups/veille": "go, ci/cd"} {
		if l := line(href); !strings.Contains(l, want) {
			t.Errorf("line to %s lacks %q: %s", href, want, l)
		}
	}
	// Each group's card holds its own collections.
	wantOrder(t, home.body, "<h2>Veille</h2>", "Notes", "2 collections par étiquette", "<h2>"+html.EscapeString("À la main")+"</h2>", "Rouille")
}

// putDocs stores alice's documents, unread, added a day apart in order.
func (h *harness) putDocs(docs ...hub.Document) {
	h.t.Helper()
	for i, d := range docs {
		d.User, d.Source, d.UpstreamID = "alice", "src", string(d.ID)
		d.AddedAt = time.Date(2026, 1, i+1, 8, 0, 0, 0, time.UTC)
		if err := h.store.PutDocument(h.t.Context(), d); err != nil {
			h.t.Fatal(err)
		}
		if err := h.store.PutState(h.t.Context(), "alice", d.ID, reading.NewState("")); err != nil {
			h.t.Fatal(err)
		}
	}
}

// wantOrder fails unless each part appears in body after the previous one.
func wantOrder(t *testing.T, body string, parts ...string) {
	t.Helper()
	last := -1
	for _, p := range parts {
		i := strings.Index(body[last+1:], p)
		if i < 0 {
			t.Fatalf("%q not after the previous part:\n%s", p, body)
		}
		last += 1 + i
	}
}

func TestWeb_GroupPreview(t *testing.T) {
	h := loggedIn(t)
	h.putDocs(hub.Document{ID: "d1", Title: "Premier", Labels: []string{"go"}},
		hub.Document{ID: "d2", Title: "Second", Labels: []string{"ci/cd", "go"}},
		hub.Document{ID: "d3", Title: "Troisième", Labels: []string{"go"}})
	h.putGroups("alice",
		hub.Group{ID: "veille", Name: "Veille", Repeat: &hub.Repeat{By: hub.RepeatLabel,
			Template: hub.Library{Status: hub.AllStatuses, Sources: []string{"src"}, Labels: []string{"go", "ci/cd"}, Sort: []hub.SortKey{{Field: hub.SortAdded, Desc: true}}}}},
		hub.Group{ID: "vide", Name: "Vide"})
	h.putLibraries("alice", hub.Library{Status: hub.AllStatuses, ID: "notes", Name: "Notes", Sources: []string{"src"}, Labels: []string{"ci/cd"}, Group: "veille"})
	h.putGroups("bob", hub.Group{ID: "bobg", Name: "Bob"})

	// The live preview of the stored group: its hand-made collections, then the generated ones.
	htmx := []string{"Sec-Fetch-Site", "same-origin", "HX-Request", "true"}
	form := groupForm("Veille", "label")
	form.Set("labels", "go, ci/cd")
	form.Set("sort1_desc", "on")
	r := h.post("/web/groups/veille/preview", form, htmx...)
	wantStatus(t, r, http.StatusOK)
	wantOrder(t, r.body, "<h3>Notes</h3>", "1 document", "Second",
		"<h3>ci/cd</h3>", "1 document", "Second",
		"<h3>go</h3>", "3 documents", html.EscapeString("Troisième"), "Second", "Premier")

	r = h.post("/web/groups/vide/preview", groupForm("Vide", "none"), htmx...)
	wantStatus(t, r, http.StatusOK)
	wantBody(t, r, html.EscapeString("Ce groupe n'apparaîtra pas sur les liseuses : il n'a aucune collection à montrer."))

	wantStatus(t, h.post("/web/groups/bobg/preview", groupForm("Bob", "none"), htmx...), http.StatusNotFound)
	wantStatus(t, h.post("/web/groups/nope/preview", groupForm("Nope", "none"), htmx...), http.StatusNotFound)
	wantStatus(t, h.get("/web/groups/veille/preview"), http.StatusNotFound) // the read-only page is gone
}

// The group form's live preview renders the posted group without saving it.
func TestWeb_GroupLivePreview(t *testing.T) {
	h := loggedIn(t)
	h.putDocs(hub.Document{ID: "d1", Title: "Premier", Labels: []string{"go"}},
		hub.Document{ID: "d2", Title: "Second", Labels: []string{"rust"}})
	h.putLibraries("alice", hub.Library{Status: hub.AllStatuses, ID: "lone", Name: "Seule", Sources: []string{"src"}})
	h.putGroups("alice", hub.Group{ID: "g1", Name: "Un"})
	h.putGroups("bob", hub.Group{ID: "bobg", Name: "Bob"})
	htmx := []string{"Sec-Fetch-Site", "same-origin", "HX-Request", "true"}

	for _, path := range []string{"/web/groups/new", "/web/groups/g1"} {
		wantBody(t, h.get(path), `<script src="/web/static/htmx.min.js?v=`, `id="group-form"`, `hx-post="`+path+`/preview"`, `hx-include="#group-form"`)
	}

	r := h.post("/web/groups/new/preview", groupForm("Par étiquette", "label"), htmx...)
	wantStatus(t, r, http.StatusOK)
	wantOrder(t, r.body, "<h2>Aperçu</h2>", "<h3>go</h3>", "Premier", "<h3>rust</h3>", "Second")
	if strings.Contains(r.body, "Seule") || strings.Contains(r.body, "<html") || strings.Contains(r.body, " id=") {
		t.Errorf("not the group's fragment:\n%s", r.body)
	}
	if groups := h.groups("alice"); len(groups) != 1 || groups[0].Name != "Un" {
		t.Errorf("preview saved: %+v", groups)
	}
	wantBody(t, h.post("/web/groups/g1/preview", groupForm("Un", "none"), htmx...),
		html.EscapeString("Ce groupe n'apparaîtra pas sur les liseuses"))

	r = h.post("/web/groups/new/preview", groupForm("", "label"), htmx...)
	wantStatus(t, r, http.StatusUnprocessableEntity)
	wantBody(t, r, "Le nom est obligatoire.")
	if strings.Contains(r.body, "<html") {
		t.Errorf("not a fragment:\n%s", r.body)
	}
	wantStatus(t, h.post("/web/groups/bobg/preview", groupForm("Volé", "none"), htmx...), http.StatusNotFound)
	wantStatus(t, newHarness(t).post("/web/groups/g1/preview", groupForm("Un", "none")), http.StatusUnauthorized)
}

// checked tells whether body's status checkbox for value is checked.
func checked(t *testing.T, body, value string) bool {
	t.Helper()
	m := regexp.MustCompile(`<input[^>]*id="status-` + value + `"[^>]*>`).FindString(body)
	if m == "" {
		t.Fatalf("no status checkbox %s:\n%s", value, body)
	}
	return strings.Contains(m, " checked")
}

func TestWeb_StatusCheckboxes(t *testing.T) {
	h := loggedIn(t)
	ctx := t.Context()
	for id, status := range map[reading.DocumentID]reading.Status{"d1": reading.Unread, "d2": reading.Reading, "d3": reading.Read} {
		d := hub.Document{ID: id, User: "alice", Source: "src", UpstreamID: string(id), Title: "Titre " + string(id)}
		if err := h.store.PutDocument(ctx, d); err != nil {
			t.Fatal(err)
		}
		st, err := reading.RestoreState(1, status, reading.Position{}, 0, "", reading.Writer{})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.store.PutState(ctx, "alice", id, st); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"/web/libraries/new", "/web/groups/new"} {
		r := h.get(path)
		if !checked(t, r.body, "unread") || !checked(t, r.body, "reading") || checked(t, r.body, "read") {
			t.Errorf("%s: default statuses are not unread and reading:\n%s", path, r.body)
		}
	}

	none, noneGroup := libForm("Aucun"), groupForm("Aucun", "author")
	none.Del("status")
	noneGroup.Del("status")
	htmx := []string{"Sec-Fetch-Site", "same-origin", "HX-Request", "true"}
	for _, r := range []result{h.post("/web/libraries/new", none), h.post("/web/groups/new", noneGroup), h.post("/web/libraries/new/preview", none, htmx...)} {
		wantStatus(t, r, http.StatusUnprocessableEntity)
		wantBody(t, r, "Choisissez au moins un statut.")
	}
	wantBody(t, h.post("/web/libraries/new", none), `aria-describedby="status-error"`, `id="status-error"`)
	if libs, groups := h.libraries("alice"), h.groups("alice"); len(libs) != 0 || len(groups) != 0 {
		t.Fatalf("stored without status: %+v %+v", libs, groups)
	}

	onlyReading := libForm("En cours")
	onlyReading["status"] = []string{"reading"}
	r := h.post("/web/libraries/new/preview", onlyReading, htmx...)
	wantStatus(t, r, http.StatusOK)
	wantBody(t, r, "Titre d2", "1 document<")
	wantRedirect(t, h.post("/web/libraries/new", onlyReading), http.StatusSeeOther, "/web/")
	libs := h.libraries("alice")
	if len(libs) != 1 || libs[0].Status != hub.Reading {
		t.Fatalf("libraries = %+v, want one with Reading", libs)
	}
	r = h.post("/web/libraries/"+string(libs[0].ID)+"/preview", onlyReading, htmx...)
	wantBody(t, r, "Titre d2")
	if strings.Contains(r.body, "Titre d1") || strings.Contains(r.body, "Titre d3") {
		t.Errorf("preview keeps other statuses:\n%s", r.body)
	}
	r = h.get("/web/libraries/" + string(libs[0].ID))
	if checked(t, r.body, "unread") || !checked(t, r.body, "reading") || checked(t, r.body, "read") {
		t.Errorf("edit form does not check the stored status:\n%s", r.body)
	}

	h.putLibraries("alice", libs[0],
		hub.Library{ID: "all", Name: "Toutes", Sources: []string{"src"}, Status: hub.AllStatuses},
		hub.Library{ID: "notread", Name: "Pas lues", Sources: []string{"src"}, Status: hub.NotRead},
		hub.Library{ID: "both", Name: "Deux", Sources: []string{"src"}, Status: hub.Unread | hub.Read})
	home := h.get("/web/")
	for _, want := range []string{"src · en cours ·", "src · tous ·", "src · non lus, en cours ·", "src · non lus, lus ·"} {
		wantBody(t, home, want)
	}
}

// orderFixture gives alice, in display order: the lone collection A, the group
// G (repeating by label, hand-made notes, generated go), the lone collection B.
func orderFixture(t *testing.T) *harness {
	t.Helper()
	h := loggedIn(t)
	h.putDocs(hub.Document{ID: "d1", Title: "Premier", Labels: []string{"go"}})
	h.putGroups("alice", hub.Group{ID: "G", Name: "Veille", Position: 1, Repeat: &hub.Repeat{By: hub.RepeatLabel,
		Template: hub.Library{Status: hub.AllStatuses, Sources: []string{"src"}, Labels: []string{"go"}}}})
	h.putLibraries("alice",
		hub.Library{Status: hub.AllStatuses, ID: "A", Name: "Aube", Sources: []string{"src"}, Position: 0},
		hub.Library{Status: hub.AllStatuses, ID: "notes", Name: "Notes", Sources: []string{"src"}, Group: "G", Position: 0},
		hub.Library{Status: hub.AllStatuses, ID: "B", Name: "Bise", Sources: []string{"src"}, Position: 2})
	return h
}

func TestWeb_OrderPage(t *testing.T) {
	h := orderFixture(t)
	r := h.get("/web/order")
	wantStatus(t, r, http.StatusOK)
	wantBody(t, r, `<script src="/web/static/htmx.min.js?v=`, `id="up-groups-G"`, `id="down-groups-G"`,
		`id="down-libraries-A"`, `id="up-libraries-B"`, "1 collection par étiquette", "<li>go</li>",
		`action="/web/groups/G/move"`, `hx-post="/web/groups/G/move"`, `hx-target="#order"`, `href="/web/"`)
	wantOrder(t, r.body, `<ol id="order"`, "Aube", "Veille", "Notes", ">go<", "Bise")
	for _, absent := range []string{`id="up-libraries-A"`, `id="down-libraries-B"`, `id="up-libraries-notes"`, `id="down-libraries-notes"`, "G%3Ago", "G:go"} {
		if strings.Contains(r.body, absent) {
			t.Errorf("body has %q:\n%s", absent, r.body)
		}
	}
	wantBody(t, h.get("/web/"), `href="/web/order"`)
}

// topOrder returns alice's top-level IDs in display order.
func (h *harness) topOrder() []string {
	h.t.Helper()
	top := map[int]string{}
	for _, g := range h.groups("alice") {
		top[g.Position] = string(g.ID)
	}
	for _, l := range h.libraries("alice") {
		if l.Group == "" {
			top[l.Position] = string(l.ID)
		}
	}
	var ids []string
	for i := range len(top) {
		ids = append(ids, top[i])
	}
	return ids
}

func TestWeb_MoveWithoutJS(t *testing.T) {
	h := orderFixture(t)
	wantRedirect(t, h.post("/web/groups/G/move", url.Values{"dir": {"up"}}), http.StatusSeeOther, "/web/order")
	if got := h.topOrder(); !slices.Equal(got, []string{"G", "A", "B"}) {
		t.Errorf("top order = %v", got)
	}
	wantRedirect(t, h.post("/web/libraries/A/move", url.Values{"dir": {"down"}}), http.StatusSeeOther, "/web/order")
	if got := h.topOrder(); !slices.Equal(got, []string{"G", "B", "A"}) {
		t.Errorf("top order = %v", got)
	}
}

func wantFragment(t *testing.T, r result) {
	t.Helper()
	wantStatus(t, r, http.StatusOK)
	if !strings.HasPrefix(r.body, `<ol id="order"`) || strings.Contains(r.body, "<html") {
		t.Errorf("not the order fragment:\n%s", r.body)
	}
}

func TestWeb_MoveWithHtmx(t *testing.T) {
	h := orderFixture(t)
	r := h.post("/web/groups/G/move", url.Values{"dir": {"up"}}, "HX-Request", "true")
	wantFragment(t, r)
	wantOrder(t, r.body, "Veille", "Aube", "Bise")
	if got := h.topOrder(); !slices.Equal(got, []string{"G", "A", "B"}) {
		t.Errorf("top order = %v", got)
	}
}

func TestWeb_MoveErrors(t *testing.T) {
	h := orderFixture(t)
	h.putLibraries("bob", hub.Library{Status: hub.AllStatuses, ID: "boblib", Name: "Bob", Sources: []string{"src"}})
	up := url.Values{"dir": {"up"}}
	wantStatus(t, h.post("/web/groups/G/move", url.Values{"dir": {"sideways"}}), http.StatusBadRequest)
	wantStatus(t, h.post("/web/groups/G/move", nil), http.StatusBadRequest)
	wantStatus(t, h.post("/web/libraries/G%3Ago/move", up), http.StatusNotFound)
	wantStatus(t, h.post("/web/libraries/boblib/move", up), http.StatusNotFound)
	wantStatus(t, h.post("/web/groups/nope/move", up), http.StatusNotFound)
	wantStatus(t, h.post("/web/groups/G/move", up, "Sec-Fetch-Site", "cross-site"), http.StatusForbidden)
	if got := h.topOrder(); !slices.Equal(got, []string{"A", "G", "B"}) {
		t.Errorf("top order changed: %v", got)
	}
	wantFragment(t, h.post("/web/libraries/gone/move", up, "HX-Request", "true"))
}
