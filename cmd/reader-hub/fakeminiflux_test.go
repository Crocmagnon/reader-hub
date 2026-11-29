package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeMinifluxPublic is the fake's BASE_URL: its proxied image URLs point there,
// and the configuration maps it to the fake through public_url.
const fakeMinifluxPublic = "https://reader.example"

// fakeMiniflux serves the four Miniflux routes reader-hub uses, from memory,
// plus PNG images under /proxy/. Its clock moves one second on each change and
// dates every answer, as Miniflux's Date header does.
type fakeMiniflux struct {
	t     *testing.T
	token string
	srv   *httptest.Server

	mu      sync.Mutex
	now     time.Time
	nextID  int64
	entries map[int64]*fakeEntry
	puts    []map[string]any // PUT /v1/entries bodies, in order
	down    bool             // every route answers 500
}

type fakeEntry struct {
	ID        int64     `json:"id"`
	Status    string    `json:"status"`
	Starred   bool      `json:"starred"`
	Title     string    `json:"title"`
	URL       string    `json:"url"`
	Author    string    `json:"author"`
	Content   string    `json:"content"`
	Language  string    `json:"language"`
	CreatedAt time.Time `json:"created_at"`
	ChangedAt time.Time `json:"changed_at"`
	Feed      struct {
		Title    string `json:"title"`
		SiteURL  string `json:"site_url"`
		Category struct {
			Title string `json:"title"`
		} `json:"category"`
	} `json:"feed"`
}

// fakePNG is the image the fake serves under /proxy/.
var fakePNG = func() []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewGray(image.Rect(0, 0, 2, 2)))
	return b.Bytes()
}()

func newFakeMiniflux(t *testing.T) *fakeMiniflux {
	f := &fakeMiniflux{
		t: t, token: "miniflux-token",
		now:     time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC),
		entries: map[int64]*fakeEntry{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/entries", f.handleList)
	mux.HandleFunc("GET /v1/entries/ids", f.handleIDs)
	mux.HandleFunc("GET /v1/entries/{id}", f.handleGet)
	mux.HandleFunc("PUT /v1/entries", f.handlePut)
	mux.HandleFunc("GET /proxy/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(fakePNG)
	})
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Date", f.now.Format(http.TimeFormat))
		if f.down {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		// The media proxy is public: image fetches carry no token.
		if r.Header.Get("X-Auth-Token") != f.token && !strings.HasPrefix(r.URL.Path, "/proxy/") {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// add creates an unread entry in category and returns its ID.
func (f *fakeMiniflux) add(title, category, content string) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(time.Second)
	f.nextID++
	e := &fakeEntry{
		ID: f.nextID, Status: "unread", Title: title, URL: "https://news.example/" + strconv.FormatInt(f.nextID, 10),
		Content: content, Language: "en", CreatedAt: f.now, ChangedAt: f.now,
	}
	e.Feed.Title, e.Feed.SiteURL, e.Feed.Category.Title = "News Feed", "https://news.example/", category
	f.entries[e.ID] = e
	return e.ID
}

// change runs fn on entry id under the lock and dates it now.
func (f *fakeMiniflux) change(id int64, fn func(e *fakeEntry)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[id]
	if !ok {
		f.t.Fatalf("fake miniflux: no entry %d", id)
	}
	f.now = f.now.Add(time.Second)
	fn(e)
	e.ChangedAt = f.now
}

func (f *fakeMiniflux) setStatus(id int64, status string) {
	f.change(id, func(e *fakeEntry) { e.Status = status })
}

func (f *fakeMiniflux) star(id int64) {
	f.change(id, func(e *fakeEntry) { e.Starred = true })
}

// markAllRead marks every unread entry read with one shared changed_at, like
// Miniflux's bulk update.
func (f *fakeMiniflux) markAllRead() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(time.Second)
	for _, e := range f.entries {
		if e.Status == "unread" {
			e.Status, e.ChangedAt = "read", f.now
		}
	}
}

// purge hard-deletes entries, as Miniflux's cleanup does.
func (f *fakeMiniflux) purge(ids ...int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range ids {
		delete(f.entries, id)
	}
}

// advance moves the clock, past the poller's cursor overlap for instance.
func (f *fakeMiniflux) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}

func (f *fakeMiniflux) setDown(down bool) {
	f.mu.Lock()
	f.down = down
	f.mu.Unlock()
}

func (f *fakeMiniflux) putLog() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.puts...)
}

func (f *fakeMiniflux) entry(id int64) fakeEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	return *f.entries[id]
}

// handleList filters by status or strict changed_after, then pages by ID ascending.
func (f *fakeMiniflux) handleList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("order") != "id" || q.Get("direction") != "asc" {
		http.Error(w, "fake miniflux: only order=id&direction=asc", http.StatusBadRequest)
		return
	}
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil || limit <= 0 {
		http.Error(w, "fake miniflux: limit required", http.StatusBadRequest)
		return
	}
	var after, changedAfter int64
	if s := q.Get("after_entry_id"); s != "" {
		after, _ = strconv.ParseInt(s, 10, 64)
	}
	if s := q.Get("changed_after"); s != "" {
		changedAfter, _ = strconv.ParseInt(s, 10, 64)
	}
	var match []*fakeEntry
	for _, e := range f.entries {
		if s := q.Get("status"); s != "" && e.Status != s {
			continue
		}
		if q.Has("changed_after") && e.ChangedAt.Unix() <= changedAfter {
			continue
		}
		match = append(match, e)
	}
	slices.SortFunc(match, func(a, b *fakeEntry) int { return cmp.Compare(a.ID, b.ID) })
	total := len(match)
	match = slices.DeleteFunc(match, func(e *fakeEntry) bool { return e.ID <= after })
	match = match[:min(limit, len(match))]
	writeJSON(w, map[string]any{"total": total, "entries": match})
}

// handleIDs lists every entry ID, descending, in one page. It ignores limit:
// the client's tests cover total != len(entry_ids).
func (f *fakeMiniflux) handleIDs(w http.ResponseWriter, _ *http.Request) {
	ids := []int64{}
	for id := range f.entries {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	slices.Reverse(ids)
	writeJSON(w, map[string]any{"total": len(ids), "entry_ids": ids})
}

func (f *fakeMiniflux) handleGet(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	e, ok := f.entries[id]
	if !ok {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, e)
}

// handlePut sets the status of the known entries; 204 for unknown IDs too.
func (f *fakeMiniflux) handlePut(w http.ResponseWriter, r *http.Request) {
	var body struct {
		EntryIDs []int64 `json:"entry_ids"`
		Status   string  `json:"status"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || (body.Status != "read" && body.Status != "unread") {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	ids := make([]any, len(body.EntryIDs))
	f.now = f.now.Add(time.Second)
	for i, id := range body.EntryIDs {
		ids[i] = float64(id)
		if e, ok := f.entries[id]; ok {
			e.Status, e.ChangedAt = body.Status, f.now
		}
	}
	f.puts = append(f.puts, map[string]any{"entry_ids": ids, "status": body.Status})
	w.WriteHeader(http.StatusNoContent)
}
