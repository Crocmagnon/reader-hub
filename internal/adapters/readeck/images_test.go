package readeck

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchImage_BmPathAnyHost(t *testing.T) {
	var path, query, auth string
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		path, query, auth = r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("png"))
	})
	data, mt, err := c.fetchImage(t.Context(), "https://readeck.example.org/bm/ab/abc/_resources/x.png?v=1")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "png" || mt != "image/png" {
		t.Fatalf("got %q %q", data, mt)
	}
	if path != "/bm/ab/abc/_resources/x.png" || query != "v=1" || auth != "Bearer tok" {
		t.Fatalf("path %q query %q auth %q", path, query, auth)
	}
}

func TestFetchImage_OtherPathRefused(t *testing.T) {
	requests := 0
	c := server(t, func(http.ResponseWriter, *http.Request) { requests++ })
	for _, u := range []string{"https://cdn.example/x.png", "/api/x.png",
		"https://x/bm/../api/x", "/bm/%2e%2e/api/x", "/bm/..%2fapi/x", "/bm/./x.png"} {
		if _, _, err := c.fetchImage(t.Context(), u); err == nil {
			t.Errorf("%s: no error", u)
		}
	}
	if requests != 0 {
		t.Fatalf("%d requests, want none", requests)
	}
}

func TestFetchImage_TypeFromHeader(t *testing.T) {
	for ct, want := range map[string]string{
		"image/svg+xml; charset=utf-8": "image/svg+xml",
		"text/html":                    "",
	} {
		c := server(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", ct)
			_, _ = w.Write([]byte("x"))
		})
		_, mt, err := c.fetchImage(t.Context(), "/bm/a/b.svg")
		if (err == nil) != (want != "") || mt != want {
			t.Errorf("%s: got %q, %v; want %q", ct, mt, err, want)
		}
	}
}

func TestFetchImage_RawCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte(strings.Repeat("x", 16<<20+1)))
	}))
	t.Cleanup(srv.Close)
	c := New(srv.URL, "tok", srv.Client())
	if _, _, err := c.fetchImage(t.Context(), "/bm/a/b.png"); err == nil {
		t.Fatal("no error")
	}
}

func TestFetchImage_RawCapBoundaryAccepted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte(strings.Repeat("x", 16<<20)))
	}))
	t.Cleanup(srv.Close)
	c := New(srv.URL, "tok", srv.Client())
	data, _, err := c.fetchImage(t.Context(), "/bm/a/b.png")
	if err != nil || len(data) != 16<<20 {
		t.Fatalf("len %d, err %v", len(data), err)
	}
}
