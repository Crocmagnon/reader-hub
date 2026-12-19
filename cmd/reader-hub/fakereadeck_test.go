package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// fakeReadeck serves the Readeck routes reader-hub uses, from memory.
// Its clock moves one second on each change, and further with advance.
type fakeReadeck struct {
	t     *testing.T
	token string
	srv   *httptest.Server

	mu        sync.Mutex
	now       time.Time
	bookmarks map[string]*fakeBookmark
	patches   []map[string]any // successful PATCH bodies, in order
	fail      map[string]bool  // "METHOD path" answered 500
	lostAck   map[string]bool  // "METHOD path" served, then answered 500
}

type fakeBookmark struct {
	ID           string    `json:"id"`
	URL          string    `json:"url"`
	Updated      time.Time `json:"updated"`
	Created      time.Time `json:"created"`
	Loaded       bool      `json:"loaded"`
	HasArticle   bool      `json:"has_article"`
	IsArchived   bool      `json:"is_archived"`
	ReadProgress int       `json:"read_progress"`
	ReadAnchor   string    `json:"read_anchor"`
	Title        string    `json:"title"`
	SiteName     string    `json:"site_name"`
	Authors      []string  `json:"authors"`
	Lang         string    `json:"lang"`
	Description  string    `json:"description"`
	Labels       []string  `json:"labels"`

	body    string // marker in the article HTML
	deleted bool
}

func newFakeReadeck(t *testing.T) *fakeReadeck {
	f := &fakeReadeck{
		t: t, token: "readeck-token",
		now:       time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC),
		bookmarks: map[string]*fakeBookmark{},
		fail:      map[string]bool{},
		lostAck:   map[string]bool{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/bookmarks/sync", f.handleSync)
	mux.HandleFunc("GET /api/bookmarks/{id}", f.handleGet)
	mux.HandleFunc("GET /api/bookmarks/{id}/article", f.handleArticle)
	mux.HandleFunc("PATCH /api/bookmarks/{id}", f.handlePatch)
	mux.HandleFunc("POST /api/bookmarks", f.handleCreate)
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+f.token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.fail[r.Method+" "+r.URL.Path] {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		if f.lostAck[r.Method+" "+r.URL.Path] {
			mux.ServeHTTP(httptest.NewRecorder(), r)
			http.Error(w, "answer lost", http.StatusInternalServerError)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// change runs fn on bookmark id under the lock and dates it now.
func (f *fakeReadeck) change(id string, fn func(b *fakeBookmark)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.bookmarks[id]
	if !ok {
		f.t.Fatalf("fake readeck: no bookmark %s", id)
	}
	f.now = f.now.Add(time.Second)
	fn(b)
	b.Updated = f.now
}

func (f *fakeReadeck) add(id, title, body string) {
	f.mu.Lock()
	f.bookmarks[id] = &fakeBookmark{ID: id, Title: title, Created: f.now, Loaded: true, HasArticle: true, body: body}
	f.mu.Unlock()
	f.change(id, func(*fakeBookmark) {})
}

func (f *fakeReadeck) setProgress(id string, p int) {
	f.change(id, func(b *fakeBookmark) { b.ReadProgress = p })
}

func (f *fakeReadeck) setArchived(id string, a bool) {
	f.change(id, func(b *fakeBookmark) { b.IsArchived = a })
}

func (f *fakeReadeck) remove(id string) {
	f.change(id, func(b *fakeBookmark) { b.deleted = true })
}

func (f *fakeReadeck) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}

func (f *fakeReadeck) setFail(route string, fail bool) {
	f.mu.Lock()
	f.fail[route] = fail
	f.mu.Unlock()
}

func (f *fakeReadeck) setLostAck(route string, lost bool) {
	f.mu.Lock()
	f.lostAck[route] = lost
	f.mu.Unlock()
}

func (f *fakeReadeck) bookmark(id string) fakeBookmark {
	f.mu.Lock()
	defer f.mu.Unlock()
	return *f.bookmarks[id]
}

// urls lists the URLs of the bookmarks created through the API.
func (f *fakeReadeck) urls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, b := range f.bookmarks {
		if b.URL != "" {
			out = append(out, b.URL)
		}
	}
	return out
}

func (f *fakeReadeck) patchLog() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.patches...)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// handleSync lists the latest change of each bookmark since an inclusive time;
// without since, every existing bookmark.
func (f *fakeReadeck) handleSync(w http.ResponseWriter, r *http.Request) {
	var since time.Time
	if s := r.URL.Query().Get("since"); s != "" {
		var err error
		if since, err = time.Parse(time.RFC3339, s); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	type change struct {
		ID   string    `json:"id"`
		Time time.Time `json:"time"`
		Type string    `json:"type"`
	}
	out := []change{}
	for _, b := range f.bookmarks {
		if b.Updated.Before(since) || (since.IsZero() && b.deleted) {
			continue
		}
		c := change{ID: b.ID, Time: b.Updated, Type: "update"}
		if b.deleted {
			c.Type = "delete"
		}
		out = append(out, c)
	}
	writeJSON(w, out)
}

func (f *fakeReadeck) find(w http.ResponseWriter, r *http.Request) *fakeBookmark {
	b, ok := f.bookmarks[r.PathValue("id")]
	if !ok || b.deleted {
		http.NotFound(w, r)
		return nil
	}
	return b
}

func (f *fakeReadeck) handleGet(w http.ResponseWriter, r *http.Request) {
	if b := f.find(w, r); b != nil {
		writeJSON(w, b)
	}
}

func (f *fakeReadeck) handleArticle(w http.ResponseWriter, r *http.Request) {
	if b := f.find(w, r); b != nil {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprintf(w, "<section><p>%s</p></section>", b.body)
	}
}

func (f *fakeReadeck) handlePatch(w http.ResponseWriter, r *http.Request) {
	b := f.find(w, r)
	if b == nil {
		return
	}
	var body struct {
		ReadProgress *int    `json:"read_progress"`
		IsArchived   *bool   `json:"is_archived"`
		ReadAnchor   *string `json:"read_anchor"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if p := body.ReadProgress; p != nil && (*p < 0 || *p > 100) {
		http.Error(w, "read_progress out of range", http.StatusUnprocessableEntity)
		return
	}
	raw := map[string]any{}
	if body.ReadProgress != nil {
		b.ReadProgress, raw["read_progress"] = *body.ReadProgress, *body.ReadProgress
	}
	if body.IsArchived != nil {
		b.IsArchived, raw["is_archived"] = *body.IsArchived, *body.IsArchived
	}
	if body.ReadAnchor != nil {
		b.ReadAnchor, raw["read_anchor"] = *body.ReadAnchor, *body.ReadAnchor
	}
	f.patches = append(f.patches, raw)
	f.now = f.now.Add(time.Second)
	b.Updated = f.now
	writeJSON(w, b)
}

// handleCreate adds a bookmark still loading, as Readeck answers before it
// fetches the page.
func (f *fakeReadeck) handleCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL string `json:"url"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.URL == "" {
		http.Error(w, "invalid bookmark", http.StatusUnprocessableEntity)
		return
	}
	f.now = f.now.Add(time.Second)
	id := fmt.Sprintf("new%d", len(f.bookmarks))
	f.bookmarks[id] = &fakeBookmark{ID: id, URL: body.URL, Title: body.URL, Created: f.now, Updated: f.now}
	w.Header().Set("Bookmark-Id", id)
	w.WriteHeader(http.StatusAccepted)
}
