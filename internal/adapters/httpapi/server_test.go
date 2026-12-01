// External test package: it drives the API over the real SQLite and file
// stores, which the adapter itself never imports.
package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/adapters/files"
	"github.com/Crocmagnon/reader-hub/internal/adapters/httpapi"
	"github.com/Crocmagnon/reader-hub/internal/adapters/sqlite"
	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const (
	user  reading.UserID = "alice"
	token string         = "secret-token"
)

type fixture struct {
	h     http.Handler
	saver *saver
	store *sqlite.Store
	doc   reading.DocumentID
	file  reading.FileVersion
	body  []byte
}

func setup(t *testing.T) fixture {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	store, err := sqlite.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	fs := files.New(filepath.Join(dir, "files"))
	body := bytes.Repeat([]byte("0123456789"), 100)
	v, size, err := fs.Put(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	doc := reading.DocumentIDFor(user, "readeck", "b1")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.PutUser(ctx, user, ""))
	must(store.PutLibraries(ctx, user, []hub.Library{{
		ID: "readeck", Name: "Readeck", Sources: []string{"readeck"},
		Status: hub.NotRead, Sort: []hub.SortKey{{Field: hub.SortAdded, Desc: true}},
	}}))
	must(store.PutDocument(ctx, hub.Document{
		ID: doc, User: user, Source: "readeck", UpstreamID: "b1", Title: "An article",
		AddedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), File: v, FileSize: size,
	}))
	must(store.PutState(ctx, user, doc, reading.NewState(v)))
	must(store.PutDevice(ctx, user, "d1", "Kobo", hub.Kobo, hub.TokenHash(token), time.Time{}))

	tx := func(ctx context.Context, fn func(hub.SyncStore) error) error {
		return store.WithTx(ctx, func(s *sqlite.Store) error { return fn(s) })
	}
	sv := &saver{}
	h := httpapi.New(store, hub.NewSyncService(tx, fs, sv), nil, slog.New(slog.DiscardHandler))
	return fixture{h: h, saver: sv, store: store, doc: doc, file: v, body: body}
}

func (f fixture) do(method, path, auth, body string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if auth != "" {
		r.Header.Set("Authorization", "Bearer "+auth)
	}
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

func TestAPI_SyncRequiresToken(t *testing.T) {
	f := setup(t)
	for _, auth := range []string{"", "wrong"} {
		if w := f.do("POST", "/api/v1/sync", auth, `{"updates":[],"held":{}}`); w.Code != http.StatusUnauthorized {
			t.Errorf("auth %q: status %d, want 401", auth, w.Code)
		}
	}
	if w := f.do("GET", "/api/v1/files/"+string(f.file), "wrong", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("file with wrong token: status %d, want 401", w.Code)
	}
}

func TestAPI_SyncRoundTrip(t *testing.T) {
	f := setup(t)
	req := `{"updates":[
		{"id":"u1","document_id":"` + string(f.doc) + `","cycle":1,"kind":"mark_unread","new_cycle_token":"t1"},
		{"id":"u2","document_id":"` + string(f.doc) + `","cycle_token":"t1","kind":"set_position",
		 "position":{"format":1,"file":"` + string(f.file) + `","spine":0,"fraction":0.42,"approximate":false},
		 "base_rev":1}
	],"held":{}}`
	w := f.do("POST", "/api/v1/sync", token, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	raw := bytes.TrimSpace(w.Body.Bytes())
	if !bytes.HasSuffix(raw, []byte(`,"complete":true}`)) {
		t.Errorf("complete is not the last key: %s", raw)
	}
	var m struct {
		Libraries []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Sources []string
			Status  string `json:"status"`
			Sort    []struct {
				Field string `json:"field"`
				Desc  bool   `json:"desc"`
			} `json:"sort"`
		} `json:"libraries"`
		Documents []struct {
			ID       string `json:"id"`
			Title    string `json:"title"`
			AddedAt  string `json:"added_at"`
			File     string `json:"file"`
			FileSize int64  `json:"file_size"`
			State    struct {
				Cycle    int    `json:"cycle"`
				Status   string `json:"status"`
				Position struct {
					Format   int     `json:"format"`
					File     string  `json:"file"`
					Spine    int     `json:"spine"`
					Fraction float64 `json:"fraction"`
				} `json:"position"`
				PositionRev     int64  `json:"position_rev"`
				PositionWriteID string `json:"position_write_id"`
			} `json:"state"`
			Ranks map[string]int `json:"ranks"`
		} `json:"documents"`
		Tokens   map[string]int `json:"tokens"`
		Count    int            `json:"count"`
		Complete bool           `json:"complete"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Libraries) != 1 || m.Libraries[0].ID != "readeck" || m.Libraries[0].Status != "not_read" ||
		len(m.Libraries[0].Sort) != 1 || m.Libraries[0].Sort[0].Field != "added" || !m.Libraries[0].Sort[0].Desc {
		t.Errorf("libraries = %+v", m.Libraries)
	}
	if m.Count != 1 || len(m.Documents) != 1 || !m.Complete {
		t.Fatalf("count %d, documents %d, complete %v", m.Count, len(m.Documents), m.Complete)
	}
	d := m.Documents[0]
	if d.ID != string(f.doc) || d.Title != "An article" || d.AddedAt != "2026-11-01T00:00:00Z" ||
		d.File != string(f.file) || d.FileSize != int64(len(f.body)) || d.Ranks["readeck"] != 0 {
		t.Errorf("document = %+v", d)
	}
	st := d.State
	if st.Cycle != 2 || st.Status != "reading" || st.Position.Format != 1 || st.Position.File != string(f.file) ||
		st.Position.Fraction != 0.42 || st.PositionRev != 2 || st.PositionWriteID != "u2" {
		t.Errorf("state = %+v", st)
	}
	if len(m.Tokens) != 1 || m.Tokens["t1"] != 2 {
		t.Errorf("tokens = %v", m.Tokens)
	}
}

func TestAPI_TruncatedBody(t *testing.T) {
	f := setup(t)
	req := `{"updates":[{"id":"u1","document_id":"` + string(f.doc) + `","cycle":1,"kind":"mark_read"}],"held":{}}`
	if w := f.do("POST", "/api/v1/sync", token, req[:len(req)/2]); w.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", w.Code)
	}
	st, err := f.store.State(context.Background(), user, f.doc)
	if err != nil {
		t.Fatal(err)
	}
	if st.Status() != reading.Unread || st.Cycle() != 1 {
		t.Errorf("state changed: %v cycle %d", st.Status(), st.Cycle())
	}
	if done, _ := f.store.UpdateApplied(context.Background(), "d1", "u1"); done {
		t.Error("u1 marked applied")
	}
}

func TestAPI_BodyTooLarge(t *testing.T) {
	f := setup(t)
	big := `{"updates":[],"held":{},"pad":"` + strings.Repeat("x", 1<<20) + `"}`
	if w := f.do("POST", "/api/v1/sync", token, big); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status %d, want 413", w.Code)
	}
}

func TestAPI_FileRange(t *testing.T) {
	f := setup(t)
	w := f.do("GET", "/api/v1/files/"+string(f.file), token, "", "Range", "bytes=10-19")
	if w.Code != http.StatusPartialContent {
		t.Fatalf("status %d, want 206", w.Code)
	}
	if got, _ := io.ReadAll(w.Body); string(got) != string(f.body[10:20]) {
		t.Errorf("body %q", got)
	}
	if etag := w.Header().Get("ETag"); etag != `"`+string(f.file)+`"` {
		t.Errorf("ETag %q", etag)
	}
	missing := strings.Repeat("ab", 32)
	if w := f.do("GET", "/api/v1/files/"+missing, token, ""); w.Code != http.StatusNotFound {
		t.Errorf("unknown version: status %d, want 404", w.Code)
	}
}

func TestAPI_Healthz(t *testing.T) {
	f := setup(t)
	if w := f.do("GET", "/healthz", "", ""); w.Code != http.StatusOK {
		t.Errorf("status %d", w.Code)
	}
}

func TestAPI_GroupsAndSeries(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	sync := func() string {
		t.Helper()
		w := f.do("POST", "/api/v1/sync", token, `{"updates":[],"held":{}}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		return w.Body.String()
	}
	if raw := sync(); !strings.Contains(raw, `"groups":[]`) {
		t.Errorf("no groups: want \"groups\":[] in %s", raw)
	}
	if err := f.store.PutGroups(ctx, user, []hub.Group{{ID: "g", Name: "Auteurs"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.PutLibraries(ctx, user, []hub.Library{{
		ID: "readeck", Name: "Readeck", Group: "g", Sources: []string{"readeck"}, Status: hub.NotRead,
	}}); err != nil {
		t.Fatal(err)
	}
	d, _, err := f.store.Document(ctx, user, f.doc)
	if err != nil {
		t.Fatal(err)
	}
	d.Series, d.SeriesIndex = "Dune", 2.5
	if err := f.store.PutDocument(ctx, d); err != nil {
		t.Fatal(err)
	}
	raw := sync()
	for _, want := range []string{`"groups":[{"id":"g","name":"Auteurs"}]`, `"group":"g"`, `"series":"Dune"`, `"series_index":2.5`} {
		if !strings.Contains(raw, want) {
			t.Errorf("missing %s in %s", want, raw)
		}
	}
}

// saver records the links it saves.
type saver struct{ saved []string }

func (s *saver) SaveURL(_ context.Context, _ reading.UserID, url string) error {
	s.saved = append(s.saved, url)
	return nil
}

func TestAPI_Saves(t *testing.T) {
	f := setup(t)
	w := f.do("POST", "/api/v1/sync", token, `{"updates":[],"held":{}}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"saves":[]`) {
		t.Fatalf("without saves: status %d, want \"saves\":[] in %s", w.Code, w.Body)
	}
	w = f.do("POST", "/api/v1/sync", token, `{"updates":[],"held":{},"saves":[
		{"id":"s1","url":"https://example.com/a"},{"id":"s2","url":"ftp://example.com/a"}]}`)
	want := `"saves":[{"id":"s1","ok":true},{"id":"s2","ok":false,"error":"Lien non pris en charge"}]`
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), want) {
		t.Fatalf("status %d, want %s in %s", w.Code, want, w.Body)
	}
	if len(f.saver.saved) != 1 || f.saver.saved[0] != "https://example.com/a" {
		t.Errorf("saved = %v", f.saver.saved)
	}
}
