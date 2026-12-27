package web_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/adapters/files"
	"github.com/Crocmagnon/reader-hub/internal/domain/firmware"
)

const firmwarePolling = `hx-get="/web/firmware"`

// oneRelease serves one x4pro release, asked for once gate lets it.
type oneRelease struct {
	gate chan struct{} // nil: answers at once
	err  error
}

func (o *oneRelease) Latest(context.Context) (firmware.Release, error) {
	if o.gate != nil {
		<-o.gate
	}
	if o.err != nil {
		return firmware.Release{}, o.err
	}
	return firmware.Release{Tag: "xteink-2026.12.1", Assets: []firmware.Asset{{Name: "x4pro.2026.12.1.bin"}, {Name: "SHA256SUMS"}}}, nil
}

func (o *oneRelease) Download(_ context.Context, a firmware.Asset) (io.ReadCloser, error) {
	body := "image"
	if a.Name == "SHA256SUMS" {
		body = fmt.Sprintf("%x  x4pro.2026.12.1.bin\n", sha256.Sum256([]byte("image")))
	}
	return io.NopCloser(strings.NewReader(body)), nil
}

func firmwareHarness(t *testing.T, r firmware.Releases) (*harness, *firmware.Bridge) {
	t.Helper()
	src, err := firmware.NewSource("xteink-", "{board}.{version}.bin")
	if err != nil {
		t.Fatal(err)
	}
	blobs := files.New(t.TempDir())
	br := firmware.NewBridge(blobs, firmware.NewService("x4pro", src, r, blobs, time.Now, slog.New(slog.DiscardHandler)))
	h := newHarnessAll(t, nil, br)
	h.login()
	return h, br
}

// idle waits for the refresh and the download it starts.
func idle(t *testing.T, br *firmware.Bridge) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		if st := br.Statuses()[0]; !st.Refreshing && !st.Downloading {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("still refreshing")
		}
	}
}

func TestWeb_FirmwareRefreshShowsItsProgress(t *testing.T) {
	gate := make(chan struct{})
	h, br := firmwareHarness(t, &oneRelease{gate: gate})
	page := h.get("/web/config")
	wantBody(t, page, `id="firmware"`, `<span class="name">x4pro</span>`, "Jamais vérifié", `action="/web/firmware/refresh"`, `hx-post="/web/firmware/refresh"`, "Rafraîchir</button>")
	if strings.Contains(page.body, firmwarePolling) || strings.Contains(page.body, `http-equiv="refresh"`) {
		t.Errorf("polling while idle:\n%s", page.body)
	}
	if strings.Index(page.body, `id="firmware"`) < strings.Index(page.body, `id="sources"`) {
		t.Error("firmware is not after the sources")
	}

	wantRedirect(t, h.post("/web/firmware/refresh", nil), http.StatusSeeOther, "/web/config")
	running := h.get("/web/config")
	wantBody(t, running, firmwarePolling, `hx-trigger="every 2s"`, `disabled>Rafraîchir</button>`)
	if n := strings.Count(running.body, `http-equiv="refresh"`); n != 1 {
		t.Errorf("%d meta refresh, want 1:\n%s", n, running.body)
	}

	close(gate)
	idle(t, br)
	done := h.get("/web/firmware")
	wantStatus(t, done, http.StatusOK)
	wantBody(t, done, `id="firmware"`, "Prêt", "version 2026.12.1", "vérifié le ")
	if strings.Contains(done.body, firmwarePolling) || strings.Contains(done.body, "disabled") || strings.Contains(done.body, "<html") {
		t.Errorf("not the final fragment:\n%s", done.body)
	}
}

func TestWeb_FirmwareRefreshWithHtmxAnswersTheFragment(t *testing.T) {
	gate := make(chan struct{})
	h, br := firmwareHarness(t, &oneRelease{gate: gate})
	r := h.post("/web/firmware/refresh", nil, "HX-Request", "true")
	wantStatus(t, r, http.StatusOK)
	wantBody(t, r, `id="firmware"`, firmwarePolling, "disabled")
	if strings.Contains(r.body, "<html") || strings.Contains(r.body, `http-equiv="refresh"`) {
		t.Errorf("not the bare fragment:\n%s", r.body)
	}
	close(gate)
	idle(t, br)
}

func TestWeb_FirmwareShowsTheError(t *testing.T) {
	h, br := firmwareHarness(t, &oneRelease{err: errors.New("github down")})
	h.lang = "en"
	h.post("/web/firmware/refresh", nil)
	idle(t, br)
	page := h.get("/web/config")
	wantBody(t, page, "Firmware</h2>", "Error", "github down</code>", "Refresh</button>")
}

func TestWeb_WithoutFirmware(t *testing.T) {
	h := loggedIn(t)
	if page := h.get("/web/config"); strings.Contains(page.body, "firmware") {
		t.Errorf("a firmware section without firmware:\n%s", page.body)
	}
	wantStatus(t, h.get("/web/firmware"), http.StatusNotFound)
	wantStatus(t, h.post("/web/firmware/refresh", nil), http.StatusNotFound)
}
