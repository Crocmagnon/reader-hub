package github

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"testing"

	"github.com/Crocmagnon/reader-hub/internal/domain/firmware"
)

// testMax is the asset cap the tests give New.
const testMax = 1 << 10

func TestLatestParsesAssets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/Crocmagnon/reader-xteink/releases/latest" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Accept"); got != "application/vnd.github+json" {
			t.Errorf("Accept = %q", got)
		}
		_, _ = io.WriteString(w, `{"tag_name": "xteink-2026.12.1", "name": "ignored", "assets": [
			{"name": "reader-xteink-2026.12.1-x4pro.bin", "size": 5419296, "browser_download_url": "https://example/bin", "id": 1},
			{"name": "SHA256SUMS", "size": 100, "browser_download_url": "https://example/sums"}]}`)
	}))
	defer srv.Close()

	got, err := New(srv.URL+"/", "Crocmagnon/reader-xteink", testMax, srv.Client()).Latest(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := firmware.Release{Tag: "xteink-2026.12.1", Assets: []firmware.Asset{
		{Name: "reader-xteink-2026.12.1-x4pro.bin", URL: "https://example/bin"},
		{Name: "SHA256SUMS", URL: "https://example/sums"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Latest = %+v, want %+v", got, want)
	}
}

func TestLatestNotFound(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	r := New(srv.URL, "Crocmagnon/reader-xteink", testMax, srv.Client())
	if _, err := r.Latest(t.Context()); !errors.Is(err, firmware.ErrNoFirmware) {
		t.Fatalf("Latest on 404: %v, want ErrNoFirmware", err)
	}

	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer down.Close()
	_, err := New(down.URL, "Crocmagnon/reader-xteink", testMax, down.Client()).Latest(t.Context())
	if !errors.Is(err, firmware.ErrUpstream) || errors.Is(err, firmware.ErrNoFirmware) {
		t.Fatalf("Latest on 503: %v, want ErrUpstream only", err)
	}
}

func TestDownloadFollowsRedirect(t *testing.T) {
	body := []byte("firmware bytes")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /download/bin", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/objects/bin", http.StatusFound)
	})
	mux.HandleFunc("GET /objects/bin", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	rc, err := New(srv.URL, "o/r", testMax, srv.Client()).Download(t.Context(), firmware.Asset{Name: "bin", URL: srv.URL + "/download/bin"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	got, err := io.ReadAll(rc)
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("Download = %q, %v; want %q", got, err, body)
	}
}

func TestDownloadNotFound(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	_, err := New(srv.URL, "o/r", testMax, srv.Client()).Download(t.Context(), firmware.Asset{Name: "bin", URL: srv.URL})
	if !errors.Is(err, firmware.ErrNoFirmware) {
		t.Fatalf("err = %v, want ErrNoFirmware", err)
	}
}

func TestDownloadTooLargeContentLength(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(testMax+1))
		w.WriteHeader(http.StatusOK) // no body: only the early refusal can produce the error
	}))
	defer srv.Close()

	_, err := New(srv.URL, "o/r", testMax, srv.Client()).Download(t.Context(), firmware.Asset{Name: "bin", URL: srv.URL})
	if !errors.Is(err, firmware.ErrUpstream) {
		t.Fatalf("err = %v, want ErrUpstream", err)
	}
}

func TestDownloadTooLarge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(make([]byte, testMax+1))
	}))
	defer srv.Close()

	rc, err := New(srv.URL, "o/r", testMax, srv.Client()).Download(t.Context(), firmware.Asset{Name: "bin", URL: srv.URL})
	if err == nil {
		_, err = io.Copy(io.Discard, rc)
		_ = rc.Close()
	}
	if err == nil {
		t.Fatal("an asset over the limit downloaded without error")
	}
}
