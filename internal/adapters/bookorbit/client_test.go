package bookorbit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/importing"
	"github.com/Crocmagnon/reader-hub/internal/domain/upstream"
)

// book is a BookOrbit card as the API serves it: book n's primary file is 10·n.
func book(n int64, format string) map[string]any {
	return map[string]any{
		"id": n, "status": "present", "title": fmt.Sprintf("Book %d", n), "authors": []string{"Ann", "Bob"},
		"language": "fr", "tags": []string{"sf"}, "genres": []string{"noise"},
		"addedAt": "2026-11-30T10:00:00.000Z", "readingProgress": nil, "readStatus": nil,
		"files": []any{
			map[string]any{"id": 10 * n, "format": format, "role": "primary", "sizeBytes": 1234},
			map[string]any{"id": 10*n + 1, "format": "jpg", "role": "cover", "sizeBytes": nil},
		},
	}
}

// fakeBO serves the BookOrbit routes the client uses. Progress is stored as a
// PostgreSQL real (float32) and served as float64(float32(x)).
type fakeBO struct {
	t          *testing.T
	books      []map[string]any
	progress   map[int64]float32 // by book
	status     map[int64]string  // manual status by book
	reqs       []string          // "METHOD path body"
	afterPage  func(page int)
	fail       map[string]int // "METHOD path" → status code
	result     string         // the PUT's result status; "" is saved
	ignorePage bool           // serve page 0 whatever the page asked
	uploaded   string         // "field filename content" of the last upload
}

func newFake(t *testing.T, books ...map[string]any) (*fakeBO, *Client) {
	t.Helper()
	f := &fakeBO{t: t, books: books, progress: map[int64]float32{}, status: map[int64]string{}, fail: map[string]int{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, New(srv.URL+"/", "bok_key", srv.Client())
}

func (f *fakeBO) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	route := r.Method + " " + r.URL.Path
	if r.Method != http.MethodPost {
		f.reqs = append(f.reqs, strings.TrimSpace(route+" "+string(body)))
	}
	if r.Header.Get("Authorization") != "Bearer bok_key" {
		f.t.Errorf("%s: Authorization %q", route, r.Header.Get("Authorization"))
	}
	if code := f.fail[route]; code != 0 {
		w.WriteHeader(code)
		_, _ = fmt.Fprintf(w, `{"message":"failed with %d"}`, code)
		return
	}
	switch {
	case route == "GET /api/v1/libraries":
		_, _ = io.WriteString(w, `[{"id":1,"name":"Livres","icon":"x","bookCount":3},{"id":2,"name":"BD","extra":{"a":1}}]`)
	case route == "POST /api/v1/libraries/2/upload":
		_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		p, err := multipart.NewReader(bytes.NewReader(body), params["boundary"]).NextPart()
		if err != nil {
			f.t.Errorf("multipart: %v", err)
			return
		}
		data, _ := io.ReadAll(p)
		f.uploaded = p.FormName() + " " + p.FileName() + " " + string(data)
		w.WriteHeader(http.StatusCreated)
	case route == "POST /api/v1/books/query":
		f.query(w, body)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/books/files/"):
		_, _ = io.WriteString(w, "bytes of "+r.URL.Path)
	case r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/status"):
		n, _ := strconv.ParseInt(strings.Split(r.URL.Path, "/")[4], 10, 64)
		var b struct{ Status string }
		_ = json.Unmarshal(body, &b)
		f.status[n] = b.Status
		_, _ = io.WriteString(w, `{}`)
	case route == "PUT /api/v1/reading-progress":
		var b struct {
			Writes []struct {
				FileID     int64   `json:"fileId"`
				Percentage float64 `json:"percentage"`
			}
		}
		_ = json.Unmarshal(body, &b)
		res := f.result
		if res == "" {
			res = "saved"
			f.progress[b.Writes[0].FileID/10] = float32(b.Writes[0].Percentage)
		}
		_, _ = fmt.Fprintf(w, `{"results":[{"fileId":%d,"status":%q,"progress":{}}]}`, b.Writes[0].FileID, res)
	default:
		f.t.Errorf("unexpected %s", route)
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeBO) query(w http.ResponseWriter, body []byte) {
	var q map[string]any
	_ = json.Unmarshal(body, &q)
	if _, ok := q["collapseSeries"]; ok {
		f.t.Error("collapseSeries sent")
	}
	if _, ok := q["collapseLinked"]; ok {
		f.t.Error("collapseLinked sent")
	}
	var b struct {
		Sort       []struct{ Field, Dir string }
		Pagination struct{ Page, Size int }
	}
	_ = json.Unmarshal(body, &b)
	if len(b.Sort) != 1 || b.Sort[0].Field != "addedAt" || b.Sort[0].Dir != "asc" {
		f.t.Errorf("sort %+v", b.Sort)
	}
	f.reqs = append(f.reqs, fmt.Sprintf("query page=%d size=%d", b.Pagination.Page, b.Pagination.Size))
	p, s := b.Pagination.Page, b.Pagination.Size
	if f.ignorePage {
		p = 0
	}
	items := []map[string]any{}
	for _, bk := range f.books[min(p*s, len(f.books)):min(p*s+s, len(f.books))] {
		c := map[string]any{}
		for k, v := range bk {
			c[k] = v
		}
		n := bk["id"].(int64)
		if x, ok := f.progress[n]; ok {
			c["readingProgress"] = float64(x)
		}
		if st, ok := f.status[n]; ok {
			c["readStatus"] = map[string]any{"status": st, "source": "manual"}
		}
		items = append(items, c)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"items": items, "total": len(f.books), "page": p, "size": s})
	if f.afterPage != nil {
		f.afterPage(p)
	}
}

func setPageSize(t *testing.T, n int) {
	t.Helper()
	old := pageSize
	pageSize = n
	t.Cleanup(func() { pageSize = old })
}

func list(t *testing.T, c *Client) []hub.Change {
	t.Helper()
	ch, err := c.Changes(t.Context(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return ch
}

func TestClient_ListsWholeCatalogue(t *testing.T) {
	setPageSize(t, 2)
	f, c := newFake(t, book(1, "epub"), book(2, "epub"), book(3, "epub"), book(4, "epub"), book(5, "epub"))
	f.books[2]["language"] = nil
	f.books[2]["tags"] = []string{}
	f.books[0]["seriesName"], f.books[0]["seriesIndex"] = "Arsène Lupin", "2.5"
	f.books[3]["seriesName"], f.books[3]["seriesIndex"] = "Saga", "tome un"
	f.books[4]["seriesName"] = "Saga" // seriesIndex absent: null
	f.books[2]["seriesName"], f.books[2]["seriesIndex"] = nil, nil
	ch := list(t, c)
	pages := []string{"query page=0 size=2", "query page=1 size=2", "query page=2 size=2"}
	if !slices.Equal(f.reqs, append(pages, pages...)) { // a stable catalogue of several pages, listed twice
		t.Errorf("requests %q", f.reqs)
	}
	var ids []string
	for _, x := range ch {
		if !x.Time.IsZero() || x.Deleted {
			t.Errorf("change %+v", x)
		}
		ids = append(ids, x.ID)
	}
	if !slices.Equal(ids, []string{"1", "2", "3", "4", "5"}) {
		t.Errorf("changes %q", ids)
	}
	it, err := c.Item(t.Context(), "1")
	if err != nil {
		t.Fatal(err)
	}
	if it.ID != "1" || it.Title != "Book 1" || it.Site != "" || it.Description != "" ||
		!slices.Equal(it.Authors, []string{"Ann", "Bob"}) || !slices.Equal(it.Labels, []string{"sf"}) ||
		it.Lang != "fr" || !it.Created.Equal(time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)) ||
		!it.Readable || it.FileTag != "10:1234" || it.Raw != "p=0.0" ||
		it.Series != "Arsène Lupin" || it.SeriesIndex != 2.5 {
		t.Errorf("item %+v", it)
	}
	if it, err := c.Item(t.Context(), "4"); err != nil || it.Series != "Saga" || it.SeriesIndex != 0 {
		t.Errorf("item 4 (non-numeric label) %+v, %v", it, err)
	}
	if it, err := c.Item(t.Context(), "5"); err != nil || it.Series != "Saga" || it.SeriesIndex != 0 {
		t.Errorf("item 5 (null index) %+v, %v", it, err)
	}
	if it, err := c.Item(t.Context(), "3"); err != nil || it.Lang != "" || len(it.Labels) != 0 || it.Series != "" || it.SeriesIndex != 0 {
		t.Errorf("item 3 %+v, %v", it, err)
	}
}

func TestClient_ListingShiftedByDeletion(t *testing.T) {
	setPageSize(t, 2)
	f, c := newFake(t, book(1, "epub"), book(2, "epub"), book(3, "epub"), book(4, "epub"), book(5, "epub"))
	f.afterPage = func(page int) {
		if page == 0 {
			f.books = f.books[1:]
		}
	}
	if _, err := c.Changes(t.Context(), time.Time{}); err == nil || !strings.Contains(err.Error(), "catalogue changed while listing") {
		t.Fatalf("deletion: %v", err)
	}
	if _, err := c.IDs(t.Context()); err == nil {
		t.Error("IDs after a failed listing")
	}

	f, c = newFake(t, book(1, "epub"), book(2, "epub"), book(3, "epub"))
	f.afterPage = func(page int) {
		if page == 0 {
			f.books = append(f.books, book(6, "epub"))
		}
	}
	if _, err := c.Changes(t.Context(), time.Time{}); err == nil {
		t.Fatal("addition: no error")
	}
}

func TestClient_ListingShiftedByDeletionAndAddition(t *testing.T) {
	setPageSize(t, 2)
	// Book 2 deleted after page 0 and book 6 added: every total is 5 and 5 books
	// are collected, but book 3 is skipped.
	f, c := newFake(t, book(1, "epub"), book(2, "epub"), book(3, "epub"), book(4, "epub"), book(5, "epub"))
	done := false
	f.afterPage = func(page int) {
		if page == 0 && !done {
			done = true
			f.books = append(slices.Delete(f.books, 1, 2), book(6, "epub"))
		}
	}
	if _, err := c.Changes(t.Context(), time.Time{}); err == nil || !strings.Contains(err.Error(), "catalogue changed while listing") {
		t.Fatalf("no listing error: %v", err)
	}
	if _, err := c.IDs(t.Context()); err == nil {
		t.Error("IDs after a failed listing")
	}
}

func TestClient_ListingServerIgnoresPage(t *testing.T) {
	setPageSize(t, 2)
	f, c := newFake(t, book(1, "epub"), book(2, "epub"), book(3, "epub"), book(4, "epub"), book(5, "epub"))
	f.ignorePage = true
	if _, err := c.Changes(t.Context(), time.Time{}); err == nil || !strings.Contains(err.Error(), "(2 books listed, 5 reported)") {
		t.Fatalf("error %v", err)
	}
	if !slices.Equal(f.reqs, []string{"query page=0 size=2", "query page=1 size=2", "query page=2 size=2"}) {
		t.Errorf("requests %q", f.reqs)
	}
}

func TestClient_ListingExactPages(t *testing.T) {
	setPageSize(t, 2)
	// The total bounds the pages: no empty page after the last full one.
	f, c := newFake(t, book(1, "epub"), book(2, "epub"), book(3, "epub"), book(4, "epub"))
	if got := list(t, c); len(got) != 4 {
		t.Fatalf("changes %+v", got)
	}
	pages := []string{"query page=0 size=2", "query page=1 size=2"}
	if !slices.Equal(f.reqs, append(pages, pages...)) {
		t.Errorf("requests %q", f.reqs)
	}
}

func TestClient_ErrorBody(t *testing.T) {
	f, c := newFake(t, book(7, "epub"))
	list(t, c)
	f.fail["PATCH /api/v1/books/7/status"] = http.StatusForbidden
	err := c.Push(t.Context(), "7", "p=10.0", "read")
	if err == nil || !strings.Contains(err.Error(), `status 403: {"message":"failed with 403"}`) {
		t.Errorf("error %v", err)
	}
}

func TestClient_Readable(t *testing.T) {
	missing := book(3, "epub")
	missing["status"] = "missing"
	pdf := book(2, "pdf")
	pdf["files"] = append(pdf["files"].([]any), map[string]any{"id": 22, "format": "epub", "role": "content", "sizeBytes": 9})
	upper := book(4, "EPUB")
	upper["files"].([]any)[0].(map[string]any)["sizeBytes"] = nil
	_, c := newFake(t, book(7, "epub"), pdf, missing, upper)
	list(t, c)
	for _, tc := range []struct {
		id       string
		readable bool
		tag      string
	}{{"7", true, "70:1234"}, {"2", false, "20:1234"}, {"3", false, "30:1234"}, {"4", true, "40:"}} {
		it, err := c.Item(t.Context(), tc.id)
		if err != nil || it.Readable != tc.readable || it.FileTag != tc.tag {
			t.Errorf("book %s: readable %v tag %q, %v", tc.id, it.Readable, it.FileTag, err)
		}
	}
	ids, err := c.IDs(t.Context())
	if err != nil || !slices.Equal(ids, []string{"2", "3", "4", "7"}) {
		t.Errorf("IDs %q, %v", ids, err)
	}
}

func TestClient_ItemNotListed(t *testing.T) {
	_, c := newFake(t, book(1, "epub"))
	if _, err := c.Item(t.Context(), "1"); err == nil || errors.Is(err, hub.ErrNotFound) {
		t.Errorf("before listing: %v", err)
	}
	list(t, c)
	if _, err := c.Item(t.Context(), "9"); !errors.Is(err, hub.ErrNotFound) {
		t.Errorf("not listed: %v", err)
	}
}

func TestClient_File(t *testing.T) {
	f, c := newFake(t, book(7, "epub"), book(8, "epub"))
	list(t, c)
	r, err := c.File(t.Context(), "7")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r)
	_ = r.Close()
	if string(b) != "bytes of /api/v1/books/files/70/download" {
		t.Errorf("file %q", b)
	}
	f.fail["GET /api/v1/books/files/80/download"] = http.StatusNotFound
	if _, err := c.File(t.Context(), "8"); err == nil {
		t.Error("404: no error")
	}
}

func TestClient_PushStatus(t *testing.T) {
	f, c := newFake(t, book(7, "epub"))
	list(t, c)
	if err := c.Push(t.Context(), "7", "p=10.0", "read"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.reqs[1:], []string{`PATCH /api/v1/books/7/status {"status":"read"}`}) {
		t.Errorf("requests %q", f.reqs[1:])
	}
	if err := c.Push(t.Context(), "9", "", "read"); err == nil {
		t.Error("book not listed: no error")
	}
}

func TestClient_PushNotReadable(t *testing.T) {
	f, c := newFake(t, book(7, "pdf"))
	list(t, c)
	if err := c.Push(t.Context(), "7", "p=10.0", "p=40.0"); err == nil {
		t.Error("progress to a PDF: no error")
	}
	if err := c.Push(t.Context(), "7", "p=10.0", "read"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.reqs[1:], []string{`PATCH /api/v1/books/7/status {"status":"read"}`}) {
		t.Errorf("requests %q", f.reqs[1:])
	}
}

func TestClient_PushProgressLeavesManualStatus(t *testing.T) {
	const put = `PUT /api/v1/reading-progress {"writes":[{"fileId":70,"percentage":33.3}]}`
	const patch = `PATCH /api/v1/books/7/status {"status":"reading"}`
	for _, tc := range []struct {
		name      string
		confirmed upstream.Raw
		fail      string
		result    string
		wantErr   bool
		want      []string
	}{
		{name: "progress", confirmed: "p=10.0", want: []string{put}},
		{name: "after unread", confirmed: "unread", want: []string{put, patch}},
		{name: "after read", confirmed: "read", want: []string{put, patch}},
		{name: "PUT fails", confirmed: "unread", fail: "PUT /api/v1/reading-progress", wantErr: true, want: []string{put}},
		{name: "PATCH fails", confirmed: "unread", fail: "PATCH /api/v1/books/7/status", wantErr: true, want: []string{put, patch}},
		{name: "superseded", confirmed: "unread", result: "superseded", wantErr: true, want: []string{put}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newFake(t, book(7, "epub"))
			list(t, c)
			if tc.fail != "" {
				f.fail[tc.fail] = http.StatusInternalServerError
			}
			f.result = tc.result
			err := c.Push(t.Context(), "7", tc.confirmed, "p=33.3")
			if (err != nil) != tc.wantErr {
				t.Errorf("err %v", err)
			}
			if !slices.Equal(f.reqs[1:], tc.want) {
				t.Errorf("requests %q", f.reqs[1:])
			}
		})
	}
}

func TestClient_Unauthorized(t *testing.T) {
	f, c := newFake(t, book(7, "epub"))
	list(t, c)
	f.fail["PUT /api/v1/reading-progress"] = http.StatusUnauthorized
	err := c.Push(t.Context(), "7", "p=10.0", "p=33.3")
	if err == nil || !strings.Contains(err.Error(), "bookorbit refused the API key (expired, revoked or disabled?)") {
		t.Errorf("push: %v", err)
	}
	f.fail["POST /api/v1/books/query"] = http.StatusUnauthorized
	if _, err := c.Changes(t.Context(), time.Time{}); err == nil || !strings.Contains(err.Error(), "refused the API key") {
		t.Errorf("listing: %v", err)
	}
}

func TestClient_EchoStable(t *testing.T) {
	f, c := newFake(t, book(7, "epub"))
	list(t, c)
	if err := c.Push(t.Context(), "7", "p=10.0", "p=33.3"); err != nil {
		t.Fatal(err)
	}
	if f.progress[7] != float32(33.3) {
		t.Fatalf("stored %v", f.progress[7])
	}
	list(t, c)
	if it, err := c.Item(t.Context(), "7"); err != nil || it.Raw != "p=33.3" {
		t.Errorf("raw %q, %v", it.Raw, err)
	}
}

func TestClient_Libraries(t *testing.T) {
	_, c := newFake(t)
	got, err := c.Libraries(t.Context())
	want := []importing.Library{{ID: 1, Name: "Livres"}, {ID: 2, Name: "BD"}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %v, %v; want %v", got, err, want)
	}
}

func TestClient_Upload(t *testing.T) {
	f, c := newFake(t)
	if err := c.Upload(t.Context(), 2, "Dune.epub", strings.NewReader("epub bytes")); err != nil {
		t.Fatal(err)
	}
	if want := "file Dune.epub epub bytes"; f.uploaded != want {
		t.Errorf("uploaded %q, want %q", f.uploaded, want)
	}
}

func TestClient_UploadForbidden(t *testing.T) {
	f, c := newFake(t)
	f.fail["POST /api/v1/libraries/2/upload"] = http.StatusForbidden
	err := c.Upload(t.Context(), 2, "Dune.epub", strings.NewReader("x"))
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Errorf("err = %v, want one with 403", err)
	}
}
