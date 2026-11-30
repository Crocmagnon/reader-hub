package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Crocmagnon/reader-hub/internal/adapters/config"
	"github.com/Crocmagnon/reader-hub/internal/adapters/sqlite"
	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const unreadLib = `{"id":"unread","name":"Non lus","sources":["readeck"],"status":"not_read"}`

// loadConfig writes a configuration for user gaugendre, with Readeck, the
// given libraries JSON (empty: no libraries key) and state in dir.
func loadConfig(t *testing.T, dir, libs string) config.Config {
	t.Helper()
	if libs != "" {
		libs = `,"libraries":[` + libs + `]`
	}
	path := filepath.Join(dir, "config.json")
	content := `{"state_dir":"` + filepath.Join(dir, "state") + `","users":[{"id":"gaugendre",
		"readeck":{"url":"http://r","token_file":"t"}` + libs + `}]}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func startApp(t *testing.T, cfg config.Config) *app {
	t.Helper()
	a, err := newApp(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	return a
}

func TestSeed_NewUserSeededOnce(t *testing.T) {
	dir := t.TempDir()
	cfg := loadConfig(t, dir, unreadLib)
	a := startApp(t, cfg)
	if len(a.ignoredLibraries) != 0 {
		t.Fatalf("first start: ignoredLibraries = %v", a.ignoredLibraries)
	}
	lib, err := a.manage.Library(t.Context(), "gaugendre", "unread")
	if err != nil {
		t.Fatal(err)
	}
	if lib.Name != "Non lus" {
		t.Fatalf("seeded name = %q", lib.Name)
	}
	lib.Name = "Pas lus"
	if err := a.manage.UpdateLibrary(t.Context(), "gaugendre", lib); err != nil {
		t.Fatal(err)
	}
	_ = a.Close()

	a = startApp(t, cfg)
	if !slices.Equal(a.ignoredLibraries, []reading.UserID{"gaugendre"}) {
		t.Fatalf("restart: ignoredLibraries = %v", a.ignoredLibraries)
	}
	lib, err = a.manage.Library(t.Context(), "gaugendre", "unread")
	if err != nil {
		t.Fatal(err)
	}
	if lib.Name != "Pas lus" {
		t.Fatalf("restart overwrote the edit: name = %q", lib.Name)
	}
}

// The state right after migration v3 (TestStore_MigratesV2), with libraries
// removed from the configuration in the same deployment.
func TestSeed_ExistingUserWithoutConfiguredLibraries(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "state"), 0o750); err != nil {
		t.Fatal(err)
	}
	store, err := sqlite.Open(filepath.Join(dir, "state", "reader-hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	readeck := hub.Library{ID: "readeck", Name: "Readeck", Sources: []string{"readeck"}, Status: hub.AllStatuses}
	if err := store.PutUser(ctx, "gaugendre", ""); err != nil {
		t.Fatal(err)
	}
	if err := store.PutLibraries(ctx, "gaugendre", []hub.Library{readeck}); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkLibrariesSeeded(ctx, "gaugendre"); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	a := startApp(t, loadConfig(t, dir, ""))
	if len(a.ignoredLibraries) != 0 {
		t.Fatalf("ignoredLibraries = %v", a.ignoredLibraries)
	}
	libs, err := a.manage.Libraries(ctx, "gaugendre")
	if err != nil {
		t.Fatal(err)
	}
	if len(libs) != 1 || libs[0].ID != "readeck" {
		t.Fatalf("libraries = %+v, want readeck only", libs)
	}
}

func TestSeed_InvalidSeedFailsStart(t *testing.T) {
	const flux = `{"id":"flux","name":"Flux","sources":["miniflux"]}`
	dir := t.TempDir()
	a, err := newApp(t.Context(), loadConfig(t, dir, flux))
	if err == nil {
		_ = a.Close()
		t.Fatal("newApp accepted a library with an unconfigured source")
	}
	if !strings.Contains(err.Error(), "flux") {
		t.Fatalf("error %q does not name the library", err)
	}

	dir = t.TempDir()
	_ = startApp(t, loadConfig(t, dir, unreadLib)).Close()
	startApp(t, loadConfig(t, dir, flux)) // already seeded: ignored
}

func TestWarnIgnoredLibraries(t *testing.T) {
	var buf bytes.Buffer
	saved := log
	log = slog.New(slog.NewTextHandler(&buf, nil))
	t.Cleanup(func() { log = saved })

	(&app{ignoredLibraries: []reading.UserID{"a", "b"}}).warnIgnoredLibraries()

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d lines: %q", len(lines), buf.String())
	}
	for i, user := range []string{"a", "b"} {
		if !strings.Contains(lines[i], `msg="libraries in the configuration are ignored: managed in the web UI"`) ||
			!strings.Contains(lines[i], "user="+user) {
			t.Errorf("line %d = %q", i, lines[i])
		}
	}
}

func TestRootHandler(t *testing.T) {
	a := startApp(t, loadConfig(t, t.TempDir(), ""))
	web := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	do := func(h http.Handler, method, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		return rec
	}

	h := a.rootHandler(web)
	if rec := do(h, "GET", "/"); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/web/" {
		t.Errorf("GET / = %d %q, want 303 /web/", rec.Code, rec.Header().Get("Location"))
	}
	for _, p := range []string{"/web", "/web/", "/web/devices/new"} {
		if rec := do(h, "GET", p); rec.Code != http.StatusTeapot {
			t.Errorf("GET %s = %d, want the web handler", p, rec.Code)
		}
	}
	if rec := do(h, "POST", "/api/v1/sync"); rec.Code != http.StatusUnauthorized {
		t.Errorf("POST /api/v1/sync = %d, want 401", rec.Code)
	}

	h = a.rootHandler(nil)
	if rec := do(h, "GET", "/"); rec.Code != http.StatusNotFound {
		t.Errorf("without web, GET / = %d, want 404", rec.Code)
	}
	if rec := do(h, "GET", "/web/"); rec.Code != http.StatusNotFound {
		t.Errorf("without web, GET /web/ = %d, want 404", rec.Code)
	}
}
