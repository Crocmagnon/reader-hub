package main

import (
	"archive/zip"
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"
)

// fakeBookOrbit serves the four BookOrbit routes reader-hub uses, from memory,
// and models BookOrbit's status rules (see patch and progress).
type fakeBookOrbit struct {
	t     *testing.T
	token string
	srv   *httptest.Server

	mu           sync.Mutex
	now          time.Time
	nextID       int64 // books and files share it
	books        map[int64]*fakeBook
	patches      []map[string]any // PATCH status bodies with their "book", in order
	puts         []map[string]any // PUT reading-progress bodies ({"writes": […]}), one per request, in order
	unauthorized bool             // every route answers 401
}

type fakeBook struct {
	id          int64
	title       string
	authors     []string
	tags        []string
	language    string
	series      string  // "" when none
	seriesIndex float64 // 0 when none
	addedAt     time.Time
	status      string // present | missing
	files       []fakeBookFile
	progress    float32 // the primary file's percentage, 0–100
	hasProg     bool

	readStatus string // "" when none
	manual     bool
	everRead   bool
}

type fakeBookFile struct {
	id     int64
	format string
	role   string // primary | alternative
	bytes  []byte
}

func newFakeBookOrbit(t *testing.T) *fakeBookOrbit {
	f := &fakeBookOrbit{
		t: t, token: "bok_fake",
		now:   time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC),
		books: map[int64]*fakeBook{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/books/query", f.handleQuery)
	mux.HandleFunc("GET /api/v1/books/files/{id}/download", f.handleDownload)
	mux.HandleFunc("PATCH /api/v1/books/{id}/status", f.handleStatus)
	mux.HandleFunc("PUT /api/v1/reading-progress", f.handleProgress)
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.unauthorized || r.Header.Get("Authorization") != "Bearer "+f.token {
			http.Error(w, `{"message":"Unauthorized"}`, http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// add creates a present book with the given files (the first one primary, the
// others alternative), added one second after the previous book, and returns its ID.
func (f *fakeBookOrbit) add(title string, tags []string, files ...fakeBookFile) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(time.Second)
	f.nextID++
	b := &fakeBook{id: f.nextID, title: title, authors: []string{"An Author"}, tags: tags, language: "fr",
		addedAt: f.now, status: "present"}
	for i, fl := range files {
		f.nextID++
		fl.id, fl.role = f.nextID, "alternative"
		if i == 0 {
			fl.role = "primary"
		}
		b.files = append(b.files, fl)
	}
	f.books[b.id] = b
	return b.id
}

func (f *fakeBookOrbit) change(id int64, fn func(b *fakeBook)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.books[id]
	if !ok {
		f.t.Fatalf("fake bookorbit: no book %d", id)
	}
	fn(b)
}

// setStatus is a status set by hand in BookOrbit's web UI.
func (f *fakeBookOrbit) setStatus(id int64, status string) {
	f.change(id, func(b *fakeBook) { b.patch(status) })
}

// read is reading in BookOrbit's own reader, up to pct.
func (f *fakeBookOrbit) read(id int64, pct float32) {
	f.change(id, func(b *fakeBook) { b.setProgress(pct) })
}

// setSeries is the series set by hand in BookOrbit's web UI.
func (f *fakeBookOrbit) setSeries(id int64, name string, index float64) {
	f.change(id, func(b *fakeBook) { b.series, b.seriesIndex = name, index })
}

// remove deletes books, as BookOrbit's delete (or a merge, for its source book).
func (f *fakeBookOrbit) remove(ids ...int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range ids {
		delete(f.books, id)
	}
}

// restore puts back a book removed earlier, as a copy.
func (f *fakeBookOrbit) restore(b fakeBook) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b.files = slices.Clone(b.files)
	f.books[b.id] = &b
}

// replaceFile gives the book's primary file new bytes (so a new size) under
// the same file ID, as BookOrbit replacing or rewriting a file.
func (f *fakeBookOrbit) replaceFile(id int64, content []byte) {
	f.change(id, func(b *fakeBook) {
		i := slices.IndexFunc(b.files, func(fl fakeBookFile) bool { return fl.role == "primary" })
		b.files[i].bytes = content
	})
}

func (f *fakeBookOrbit) setUnauthorized(v bool) {
	f.mu.Lock()
	f.unauthorized = v
	f.mu.Unlock()
}

func (f *fakeBookOrbit) book(id int64) fakeBook {
	f.mu.Lock()
	defer f.mu.Unlock()
	return *f.books[id]
}

func (f *fakeBookOrbit) patchLog() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.patches)
}

func (f *fakeBookOrbit) putLog() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.puts)
}

// patch sets a manual status; "reading" on a book read before is a manual rereading.
func (b *fakeBook) patch(status string) {
	if status == "reading" && b.everRead {
		status = "rereading"
	}
	b.readStatus, b.manual = status, true
	b.everRead = b.everRead || status == "read"
}

// setProgress records the progress and, unless the status is a manual read or
// unread, derives an auto status: read at 98 % (the default threshold), reading above 0.
// Real BookOrbit v3.9.0 differs (reading-attempt.service.ts): progress projects an
// auto status over any manual one, except after a completed read, where only progress
// going back at least 10 points counts. The fake keeps every manual read or unread.
func (b *fakeBook) setProgress(pct float32) {
	b.progress, b.hasProg = pct, true
	if b.manual && (b.readStatus == "read" || b.readStatus == "unread") {
		return
	}
	switch {
	case pct >= 98:
		b.readStatus, b.manual, b.everRead = "read", false, true
	case pct > 0:
		b.readStatus, b.manual = "reading", false
	}
}

func (b *fakeBook) primary() (fakeBookFile, bool) {
	i := slices.IndexFunc(b.files, func(fl fakeBookFile) bool { return fl.role == "primary" })
	if i < 0 {
		return fakeBookFile{}, false
	}
	return b.files[i], true
}

// card is the book as POST /books/query lists it.
func (b *fakeBook) card() map[string]any {
	files := []map[string]any{}
	for _, fl := range b.files {
		files = append(files, map[string]any{"id": fl.id, "format": fl.format, "role": fl.role, "sizeBytes": len(fl.bytes)})
	}
	c := map[string]any{
		"id": b.id, "status": b.status, "title": b.title, "authors": b.authors, "language": b.language,
		"tags": b.tags, "addedAt": b.addedAt, "files": files, "readingProgress": nil, "readStatus": nil,
	}
	c["seriesName"], c["seriesIndex"] = nil, nil
	if b.series != "" {
		c["seriesName"] = b.series
	}
	if b.seriesIndex != 0 {
		c["seriesIndex"] = strconv.FormatFloat(b.seriesIndex, 'f', -1, 64) // a string, as BookOrbit serves it
	}
	if b.hasProg {
		c["readingProgress"] = float64(b.progress) // float32 read back as a float64, as PostgreSQL's real
	}
	if b.readStatus != "" {
		source := "auto"
		if b.manual {
			source = "manual"
		}
		c["readStatus"] = map[string]string{"status": b.readStatus, "source": source}
	}
	return c
}

// handleQuery lists every book, sorted by addedAt then ID, by offset pages.
func (f *fakeBookOrbit) handleQuery(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Sort []struct {
			Field string `json:"field"`
			Dir   string `json:"dir"`
		} `json:"sort"`
		Pagination struct {
			Page int `json:"page"`
			Size int `json:"size"`
		} `json:"pagination"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || len(body.Sort) != 1 || body.Sort[0].Field != "addedAt" ||
		body.Sort[0].Dir != "asc" || body.Pagination.Size < 1 || body.Pagination.Size > 200 || body.Pagination.Page < 0 {
		http.Error(w, "fake bookorbit: bad query", http.StatusBadRequest)
		return
	}
	books := slices.Collect(maps.Values(f.books))
	slices.SortFunc(books, func(a, b *fakeBook) int {
		return cmp.Or(a.addedAt.Compare(b.addedAt), cmp.Compare(a.id, b.id))
	})
	p, size := body.Pagination.Page, body.Pagination.Size
	page := books[min(p*size, len(books)):min((p+1)*size, len(books))]
	items := make([]map[string]any, len(page))
	for i, b := range page {
		items[i] = b.card()
	}
	writeJSON(w, map[string]any{"items": items, "total": len(books), "page": p, "size": size})
}

func (f *fakeBookOrbit) handleDownload(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	for _, b := range f.books {
		for _, fl := range b.files {
			if fl.id == id {
				_, _ = w.Write(fl.bytes)
				return
			}
		}
	}
	http.NotFound(w, r)
}

func (f *fakeBookOrbit) handleStatus(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var body struct {
		Status string `json:"status"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	b, ok := f.books[id]
	if err := dec.Decode(&body); err != nil || !slices.Contains([]string{"read", "unread", "reading"}, body.Status) {
		http.Error(w, "fake bookorbit: bad status", http.StatusBadRequest)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	b.patch(body.Status)
	f.patches = append(f.patches, map[string]any{"book": id, "status": body.Status})
	writeJSON(w, map[string]any{"status": b.readStatus})
}

// handleProgress applies each write to the book holding its file.
func (f *fakeBookOrbit) handleProgress(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Writes []struct {
			FileID     int64   `json:"fileId"`
			Percentage float64 `json:"percentage"`
		} `json:"writes"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || len(body.Writes) == 0 || len(body.Writes) > 25 {
		http.Error(w, "fake bookorbit: bad progress", http.StatusBadRequest)
		return
	}
	var results, writes []any
	for _, wr := range body.Writes {
		b := f.bookOfFile(wr.FileID)
		if b == nil || wr.Percentage < 0 || wr.Percentage > 100 {
			http.Error(w, fmt.Sprintf("fake bookorbit: bad write %+v", wr), http.StatusBadRequest)
			return
		}
		if p, _ := b.primary(); p.id != wr.FileID {
			f.t.Errorf("fake bookorbit: progress written to file %d, not book %d's primary", wr.FileID, b.id)
		}
		b.setProgress(float32(wr.Percentage))
		results = append(results, map[string]any{"fileId": wr.FileID, "status": "saved"})
		writes = append(writes, map[string]any{"fileId": wr.FileID, "percentage": wr.Percentage})
	}
	f.puts = append(f.puts, map[string]any{"writes": writes})
	writeJSON(w, map[string]any{"results": results})
}

func (f *fakeBookOrbit) bookOfFile(id int64) *fakeBook {
	for _, b := range f.books {
		if slices.ContainsFunc(b.files, func(fl fakeBookFile) bool { return fl.id == id }) {
			return b
		}
	}
	return nil
}

// testEPUB builds a minimal EPUB, one spine document per chapter text. It
// duplicates the files adapter's test helper: test files are not shared across packages.
func testEPUB(chapters ...string) []byte { return testEPUBMeta("", chapters...) }

// testEPUBMeta is testEPUB with the given OPF metadata, as BookOrbit writing
// metadata into a file.
func testEPUBMeta(metadata string, chapters ...string) []byte {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	write := func(name, content string) {
		fw, err := w.Create(name)
		if err != nil {
			panic(err)
		}
		_, _ = fw.Write([]byte(content))
	}
	write("mimetype", "application/epub+zip")
	write("META-INF/container.xml", `<?xml version="1.0"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles>
</container>`)
	var manifest, spine string
	for i := range chapters {
		manifest += fmt.Sprintf(`<item id="c%d" href="c%d.xhtml" media-type="application/xhtml+xml"/>`, i, i)
		spine += fmt.Sprintf(`<itemref idref="c%d"/>`, i)
	}
	write("OEBPS/content.opf", `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0"><metadata>`+metadata+`</metadata><manifest>`+manifest+`</manifest><spine>`+spine+`</spine></package>`)
	for i, c := range chapters {
		write(fmt.Sprintf("OEBPS/c%d.xhtml", i), `<html><body><p>`+c+`</p></body></html>`)
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	return buf.Bytes()
}
