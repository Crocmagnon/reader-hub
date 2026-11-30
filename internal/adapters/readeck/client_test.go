package readeck

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
)

var _ hub.Source = (*Client)(nil)

func server(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(srv.URL, "tok", srv.Client())
}

func TestClient_ChangesSendsSince(t *testing.T) {
	since := time.Date(2026, 11, 29, 10, 0, 0, 500, time.FixedZone("CET", 3600))
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/bookmarks/sync" || r.URL.Query().Get("since") != "2026-11-29T09:00:00.0000005Z" {
			t.Errorf("url %s", r.URL)
		}
		if r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get("Accept") != "application/json" {
			t.Errorf("headers %v", r.Header)
		}
		_, _ = io.WriteString(w, `[{"id":"a","time":"2026-11-29T09:00:01Z","type":"update"},
			{"id":"b","time":"2026-11-29T09:00:02.5Z","type":"delete"}]`)
	})
	got, err := c.Changes(t.Context(), since)
	if err != nil {
		t.Fatal(err)
	}
	want := []hub.Change{
		{ID: "a", Time: time.Date(2026, 11, 29, 9, 0, 1, 0, time.UTC)},
		{ID: "b", Time: time.Date(2026, 11, 29, 9, 0, 2, 5e8, time.UTC), Deleted: true},
	}
	if len(got) != 2 || got[0].ID != want[0].ID || !got[0].Time.Equal(want[0].Time) || got[0].Deleted ||
		got[1].ID != want[1].ID || !got[1].Time.Equal(want[1].Time) || !got[1].Deleted {
		t.Fatalf("%+v", got)
	}
}

func TestClient_ChangesSkipsUnknownType(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `[{"id":"a","time":"2026-11-29T09:00:01Z","type":"moved"},
			{"id":"b","time":"2026-11-29T09:00:02Z","type":"update"}]`)
	})
	got, err := c.Changes(t.Context(), time.Time{})
	if err != nil || len(got) != 1 || got[0].ID != "b" {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestClient_ChangesWithoutSinceAndBadTime(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			t.Errorf("query %q", r.URL.RawQuery)
		}
		_, _ = io.WriteString(w, `[{"id":"a","time":"yesterday","type":"update"}]`)
	})
	if _, err := c.Changes(t.Context(), time.Time{}); err == nil {
		t.Fatal("bad time accepted")
	}
}

func TestClient_Item(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/bookmarks/x1" {
			t.Errorf("path %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"id":"x1","updated":"2026-11-29T09:00:00Z","loaded":true,"has_article":true,
			"is_archived":true,"read_progress":100,"title":"T","site_name":"S","authors":["A"],"lang":"fr",
			"description":"D","labels":["l"],"created":"2026-11-01T00:00:00Z"}`)
	})
	it, err := c.Item(t.Context(), "x1")
	if err != nil {
		t.Fatal(err)
	}
	if !it.Readable || it.Raw != EncodeRaw(true, 100) || it.Title != "T" || it.Site != "S" || it.Lang != "fr" ||
		it.Description != "D" || len(it.Authors) != 1 || len(it.Labels) != 1 || it.Created.IsZero() {
		t.Fatalf("%+v", it)
	}
}

func TestClient_File(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/bookmarks/x1/article.epub" {
			t.Errorf("path %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, "epub")
	})
	r, err := c.File(t.Context(), "x1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if b, _ := io.ReadAll(r); string(b) != "epub" {
		t.Fatalf("%q", b)
	}
}

func TestClient_PushSendsOnlyChangedFields(t *testing.T) {
	var body map[string]any
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.URL.Path != "/api/bookmarks/x1" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("%s %s %v", r.Method, r.URL, r.Header)
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
	})
	if err := c.Push(t.Context(), "x1", EncodeRaw(false, 40), EncodeRaw(false, 50)); err != nil {
		t.Fatal(err)
	}
	if len(body) != 2 || body["read_progress"] != 50.0 || body["read_anchor"] != "" {
		t.Fatalf("%v", body)
	}
}

func TestClient_ItemServerErrorIsNotNotFound(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	if _, err := c.Item(t.Context(), "x1"); err == nil || errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestClient_Non2xxIsError(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	if _, err := c.Item(t.Context(), "x1"); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
	if _, err := c.File(t.Context(), "x1"); err == nil {
		t.Fatal("no error")
	}
	if err := c.Push(t.Context(), "x1", "", EncodeRaw(true, 100)); err == nil {
		t.Fatal("no error")
	}
	if _, err := c.Changes(t.Context(), time.Time{}); err == nil {
		t.Fatal("no error")
	}
}

func TestClient_SaveURL(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || r.URL.Path != "/api/bookmarks" || string(body) != `{"url":"https://example.com/a"}` ||
			r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("%s %s %s", r.Method, r.URL, body)
		}
		w.Header().Set("Bookmark-Id", "new")
		w.WriteHeader(http.StatusAccepted) // as Readeck 0.23.6
	})
	if err := c.SaveURL(t.Context(), "https://example.com/a"); err != nil {
		t.Fatal(err)
	}
}

func TestClient_SaveURLErrors(t *testing.T) {
	for code, rejected := range map[int]bool{400: true, 422: true, 401: false, 403: false, 404: false, 408: false, 429: false, 500: false, 503: false} {
		c := server(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) })
		err := c.SaveURL(t.Context(), "https://example.com/a")
		if err == nil || errors.Is(err, hub.ErrRejected) != rejected {
			t.Errorf("status %d: err = %v, want rejected %v", code, err, rejected)
		}
	}
}
