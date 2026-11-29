package miniflux

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
)

func fake(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(srv.URL, "", "tok", srv.Client())
}

func setPageSize(t *testing.T, n int) {
	t.Helper()
	old := pageSize
	pageSize = n
	t.Cleanup(func() { pageSize = old })
}

func writeEntries(w http.ResponseWriter, es []entry) {
	_ = json.NewEncoder(w).Encode(map[string]any{"total": len(es), "entries": es})
}

func TestClient_ChangesFirstImportUnreadOnly(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/v1/entries" || q.Get("status") != "unread" || q.Get("order") != "id" ||
			q.Get("direction") != "asc" || q.Has("changed_after") || q.Has("after_entry_id") {
			t.Errorf("url %s", r.URL)
		}
		if r.Header.Get("X-Auth-Token") != "tok" {
			t.Errorf("headers %v", r.Header)
		}
		writeEntries(w, []entry{{ID: 1, Status: "unread"}})
	})
	got, err := c.Changes(t.Context(), time.Time{})
	if err != nil || len(got) != 1 || got[0].ID != "1" || got[0].Deleted {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestClient_ChangesSincePaginates(t *testing.T) {
	setPageSize(t, 2)
	at := func(s int) time.Time { return time.Date(2026, 11, 30, 10, 0, s, 0, time.UTC) }
	all := []entry{
		{ID: 3}, {ID: 7},
		{ID: 8}, {ID: 12},
		{ID: 15}, // changed during the listing
	}
	var afters []string
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("changed_after") != "1796032805" || q.Has("status") || q.Get("limit") != "2" ||
			q.Get("order") != "id" || q.Get("direction") != "asc" {
			t.Errorf("url %s", r.URL)
		}
		afters = append(afters, q.Get("after_entry_id"))
		w.Header().Set("Date", at([]int{30, 50, 55}[len(afters)-1]).Format(http.TimeFormat))
		page := len(afters) - 1
		writeEntries(w, all[2*page:min(2*page+2, len(all))])
	})
	got, err := c.Changes(t.Context(), time.Date(2026, 11, 30, 10, 0, 5, 9e8, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(afters, []string{"", "7", "12"}) {
		t.Errorf("after_entry_id %q", afters)
	}
	var ids []string
	for _, ch := range got {
		ids = append(ids, ch.ID)
		if !ch.Time.Equal(at(30)) || ch.Deleted { // the first page's Date, whatever changed_at
			t.Errorf("%+v", ch)
		}
	}
	if !slices.Equal(ids, []string{"3", "7", "8", "12", "15"}) {
		t.Errorf("ids %q", ids)
	}
}

// A server ignoring after_entry_id must make Changes fail, not loop.
func TestClient_ChangesNoProgress(t *testing.T) {
	setPageSize(t, 2)
	c := fake(t, func(w http.ResponseWriter, _ *http.Request) {
		writeEntries(w, []entry{{ID: 1}, {ID: 2}})
	})
	if got, err := c.Changes(t.Context(), time.Time{}); err == nil {
		t.Errorf("got %+v, want an error", got)
	}
}

func TestClient_ChangesNeedsDate(t *testing.T) {
	for _, date := range []string{"", "yesterday"} {
		c := fake(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header()["Date"] = []string{date} // an empty value stops net/http adding its own
			writeEntries(w, nil)
		})
		if got, err := c.Changes(t.Context(), time.Time{}); err == nil {
			t.Errorf("Date %q: %+v", date, got)
		}
	}
}

func TestClient_ChangesKeysetNoSkip(t *testing.T) {
	setPageSize(t, 3)
	bulk := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	var all []entry
	for id := int64(1); id <= 7; id++ {
		all = append(all, entry{ID: id * 10, Status: "read"})
	}
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		after, _ := strconv.ParseInt(r.URL.Query().Get("after_entry_id"), 10, 64)
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		var page []entry
		for _, e := range all {
			if e.ID > after && len(page) < limit {
				page = append(page, e)
			}
		}
		writeEntries(w, page)
	})
	got, err := c.Changes(t.Context(), bulk.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, ch := range got {
		ids = append(ids, ch.ID)
	}
	if !slices.Equal(ids, []string{"10", "20", "30", "40", "50", "60", "70"}) {
		t.Errorf("ids %q", ids)
	}
}

func TestClient_ItemMapping(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/entries/42" {
			t.Errorf("url %s", r.URL)
		}
		_, _ = io.WriteString(w, `{"id":42,"status":"read","title":"Post","url":"https://blog.example/p",
			"author":"Jane","content":"<p>x</p>","language":"fr",
			"created_at":"2026-11-30T08:00:00.5Z","changed_at":"2026-11-30T09:00:00Z",
			"feed":{"title":"The Blog","site_url":"https://blog.example/","category":{"title":"tech"}}}`)
	})
	it, err := c.Item(t.Context(), "42")
	if err != nil {
		t.Fatal(err)
	}
	if it.ID != "42" || it.Title != "Post" || it.Site != "The Blog" || it.Lang != "fr" || it.Description != "" ||
		!slices.Equal(it.Authors, []string{"Jane"}) || !slices.Equal(it.Labels, []string{"tech"}) ||
		!it.Created.Equal(time.Date(2026, 11, 30, 8, 0, 0, 5e8, time.UTC)) || !it.Readable || it.Raw != "read" {
		t.Errorf("%+v", it)
	}

	c = fake(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"id":43,"status":"unread","title":"T","author":"","created_at":"2026-11-30T08:00:00Z",
			"feed":{"title":"F","category":{"title":"news"}}}`)
	})
	if it, err = c.Item(t.Context(), "43"); err != nil || len(it.Authors) != 0 || it.Raw != "unread" {
		t.Errorf("%+v, %v", it, err)
	}
}

func TestClient_ItemNotFound(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error_message":"Resource not found"}`, http.StatusNotFound)
	})
	if _, err := c.Item(t.Context(), "42"); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("%v", err)
	}
}

func TestClient_PushSendsStatus(t *testing.T) {
	code := http.StatusNoContent
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPut || r.URL.Path != "/v1/entries" || string(b) != `{"entry_ids":[42],"status":"read"}` ||
			r.Header.Get("X-Auth-Token") != "tok" {
			t.Errorf("%s %s %s", r.Method, r.URL, b)
		}
		w.WriteHeader(code)
	})
	if err := c.Push(t.Context(), "42", "unread", "read"); err != nil {
		t.Fatal(err)
	}
	code = http.StatusInternalServerError
	if err := c.Push(t.Context(), "42", "unread", "read"); err == nil {
		t.Fatal("500 accepted")
	}
}

func TestClient_IDs(t *testing.T) {
	body := `{"total":3,"entry_ids":[9,5,1]}`
	var calls int
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/v1/entries/ids" || r.URL.Query().Get("limit") != "10000" {
			t.Errorf("url %s", r.URL)
		}
		_, _ = io.WriteString(w, body)
	})
	ids, err := c.IDs(t.Context())
	if err != nil || !slices.Equal(ids, []string{"9", "5", "1"}) || calls != 1 {
		t.Fatalf("%q, %v, %d calls", ids, err, calls)
	}
	body = `{"total":3,"entry_ids":[9,5]}`
	if ids, err := c.IDs(t.Context()); err == nil {
		t.Fatalf("partial list accepted: %q", ids)
	}
}

func TestClient_FileIsEPUB(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/entries/42":
			_, _ = fmt.Fprint(w, `{"id":42,"status":"unread","title":"Post","created_at":"2026-11-30T08:00:00Z",
				"content":"<p>hi<img src=\"https://reader.example/proxy/x\"></p>","feed":{"title":"F"}}`)
		case "/proxy/x":
			servePNG(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	rc, err := New(srv.URL, "https://reader.example/", "tok", srv.Client()).File(t.Context(), "42")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := unzip(t, b)
	if !strings.Contains(files["OEBPS/Text/entry.xhtml"], `src="../Images/img-1.png"`) || files["OEBPS/Images/img-1.png"] == "" {
		t.Errorf("%v\n%s", keys(files), files["OEBPS/Text/entry.xhtml"])
	}
}
