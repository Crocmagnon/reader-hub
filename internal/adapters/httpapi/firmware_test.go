package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/adapters/files"
	"github.com/Crocmagnon/reader-hub/internal/adapters/httpapi"
	"github.com/Crocmagnon/reader-hub/internal/domain/firmware"
)

const fwBin = "reader-xteink-2026.12.1-x4pro.bin"

var fwImage = bytes.Repeat([]byte("firmware"), 64)

// releases serves one release from memory, or fails when down.
type releases struct {
	down  bool
	files map[string][]byte
	hold  chan struct{} // if set, the image download waits for it to close
}

func (r releases) Latest(context.Context) (firmware.Release, error) {
	if r.down {
		return firmware.Release{}, errors.New("github down")
	}
	rel := firmware.Release{Tag: "xteink-2026.12.1"}
	for name := range r.files {
		rel.Assets = append(rel.Assets, firmware.Asset{Name: name})
	}
	return rel, nil
}

func (r releases) Download(_ context.Context, a firmware.Asset) (io.ReadCloser, error) {
	if r.hold != nil && a.Name == fwBin {
		<-r.hold
	}
	return io.NopCloser(bytes.NewReader(r.files[a.Name])), nil
}

func fwSHA() string {
	h := sha256.Sum256(fwImage)
	return hex.EncodeToString(h[:])
}

// setupFirmware is setup with the firmware endpoints on, over r.
func setupFirmware(t *testing.T, r releases) fixture {
	t.Helper()
	f := setup(t)
	src, err := firmware.NewSource("xteink-", "reader-xteink-{version}-{board}.bin")
	if err != nil {
		t.Fatal(err)
	}
	blobs := files.New(filepath.Join(t.TempDir(), "firmware"))
	log := slog.New(slog.DiscardHandler)
	fw := firmware.NewBridge(blobs, firmware.NewService("x4pro", src, r, blobs, time.Now, log))
	f.h = httpapi.New(f.store, nil, fw, log)
	return f
}

// latestOK checks for x4pro's firmware until reader-hub has prepared it.
func latestOK(t *testing.T, f fixture) *httptest.ResponseRecorder {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		w := f.do("GET", "/api/v1/firmware/latest?board=x4pro", token, "")
		if w.Code != http.StatusServiceUnavailable {
			if w.Code != http.StatusOK {
				t.Fatalf("latest: status %d: %s", w.Code, w.Body)
			}
			return w
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("latest: still preparing")
	return nil
}

func upRelease() releases {
	return releases{files: map[string][]byte{
		fwBin:        fwImage,
		"SHA256SUMS": fmt.Appendf(nil, "%s  %s\n", fwSHA(), fwBin),
	}}
}

func TestAPI_FirmwareLatest(t *testing.T) {
	f := setupFirmware(t, upRelease())
	w := latestOK(t, f)
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"version": "2026.12.1", "board": "x4pro", "size": float64(len(fwImage)), "sha256": fwSHA()}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("offer = %v, want %v", got, want)
	}
	if w := f.do("GET", "/api/v1/firmware/latest?board=X4", token, ""); w.Code != http.StatusBadRequest {
		t.Errorf("invalid board: status %d, want 400", w.Code)
	}
	if w := f.do("GET", "/api/v1/firmware/latest?board=x3", token, ""); w.Code != http.StatusNotFound {
		t.Errorf("no asset for the board: status %d, want 404", w.Code)
	}
}

func TestAPI_FirmwareLatestPreparing(t *testing.T) {
	r := upRelease()
	r.hold = make(chan struct{})
	f := setupFirmware(t, r)
	w := f.do("GET", "/api/v1/firmware/latest?board=x4pro", token, "")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503: %s", w.Code, w.Body)
	}
	if ra := w.Header().Get("Retry-After"); ra != "60" {
		t.Errorf("Retry-After = %q, want 60", ra)
	}
	close(r.hold)
	latestOK(t, f)
}

func TestAPI_FirmwareLatestNotConfigured(t *testing.T) {
	f := setup(t)
	for _, path := range []string{"/api/v1/firmware/latest?board=x4pro", "/api/v1/firmware/" + fwSHA()} {
		if w := f.do("GET", path, token, ""); w.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", path, w.Code)
		}
	}
}

func TestAPI_FirmwareLatestUpstreamDown(t *testing.T) {
	f := setupFirmware(t, releases{down: true})
	if w := f.do("GET", "/api/v1/firmware/latest?board=x4pro", token, ""); w.Code != http.StatusBadGateway {
		t.Fatalf("status %d, want 502: %s", w.Code, w.Body)
	}
}

func TestAPI_FirmwareFileRange(t *testing.T) {
	f := setupFirmware(t, upRelease())
	if w := f.do("GET", "/api/v1/firmware/"+fwSHA(), token, ""); w.Code != http.StatusNotFound {
		t.Fatalf("before any offer: status %d, want 404", w.Code)
	}
	latestOK(t, f)
	w := f.do("GET", "/api/v1/firmware/"+fwSHA(), token, "", "Range", "bytes=10-")
	if w.Code != http.StatusPartialContent || !bytes.Equal(w.Body.Bytes(), fwImage[10:]) {
		t.Fatalf("range: status %d, %d bytes; want 206 and the rest of the image", w.Code, w.Body.Len())
	}
	if etag := w.Header().Get("ETag"); etag != `"`+fwSHA()+`"` {
		t.Errorf("ETag = %q", etag)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Errorf("Content-Type = %q", ct)
	}
}

func TestAPI_FirmwareFileNoToken(t *testing.T) {
	f := setupFirmware(t, upRelease())
	for _, path := range []string{"/api/v1/firmware/latest?board=x4pro", "/api/v1/firmware/" + fwSHA()} {
		for _, auth := range []string{"", "wrong"} {
			if w := f.do("GET", path, auth, ""); w.Code != http.StatusUnauthorized {
				t.Errorf("%s with token %q: status %d, want 401", path, auth, w.Code)
			}
		}
	}
}
