package firmware

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

var start = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) // newBoardService's clock

func status(t *testing.T, br *Bridge) Status {
	t.Helper()
	st := br.Statuses()
	if len(st) != 1 {
		t.Fatalf("statuses = %+v, want one", st)
	}
	return st[0]
}

// refresh runs br.Refresh to the end, with the download it starts.
func refresh(ctx context.Context, br *Bridge, s *Service) {
	br.Refresh(ctx)
	s.refreshes.Wait()
	s.downloads.Wait()
}

// within fails the test when fn blocks.
func within(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { fn(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s blocked", what)
	}
}

func TestStatusesBeforeAnyCheck(t *testing.T) {
	b := newBlobs()
	xs, _ := newService(t, newReleases(), b)
	ks, _ := newBoardService(t, Board("kobo"), newReleases(), b)
	got := NewBridge(b, xs, ks).Statuses()
	want := []Status{{Board: "kobo"}, {Board: x4pro}}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("statuses = %+v, want %+v", got, want)
	}
}

func TestStatusWhilePreparingThenReady(t *testing.T) {
	r, b := newReleases(), newBlobs()
	gate := make(chan struct{})
	r.onDownload = func(context.Context) io.Reader { return gatedReader{gate, bytes.NewReader(image)} }
	s, _ := newService(t, r, b)
	br := NewBridge(b, s)
	if _, err := s.Latest(t.Context()); !errors.Is(err, ErrPreparing) {
		t.Fatalf("err = %v, want ErrPreparing", err)
	}
	want := Status{Board: x4pro, Version: "2026.12.1", Checked: start, Downloading: true}
	if got := status(t, br); got != want {
		t.Fatalf("status = %+v, want %+v", got, want)
	}
	close(gate)
	s.downloads.Wait()
	want.Downloading, want.Ready = false, true
	if got := status(t, br); got != want {
		t.Fatalf("status = %+v, want %+v", got, want)
	}
}

func TestRefreshRetriesAFailedDownload(t *testing.T) {
	r, b := newReleases(), newBlobs()
	s, _ := newService(t, r, b)
	br := NewBridge(b, s)
	s.downloadTimeout = 10 * time.Millisecond
	r.onDownload = func(dctx context.Context) io.Reader { return blockingReader{dctx} }
	_, _ = latest(t.Context(), s)
	if got := status(t, br); got.Ready || got.Downloading || !strings.Contains(got.Error, ErrUpstream.Error()) {
		t.Fatalf("status = %+v, want the download's failure", got)
	}
	r.onDownload, s.downloadTimeout = nil, time.Minute
	refresh(t.Context(), br, s)
	if got := status(t, br); !got.Ready || got.Error != "" {
		t.Fatalf("status = %+v, want ready", got)
	}
	if n := r.downloadCount(binName); n != 2 {
		t.Fatalf("downloads = %d, want 2", n)
	}
}

func TestRefreshWithGitHubDownKeepsTheCache(t *testing.T) {
	r, b := newReleases(), newBlobs()
	s, c := newService(t, r, b)
	br := NewBridge(b, s)
	offer, err := latest(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	r.latestErr = errors.New("github down")
	c.add(time.Minute)
	refresh(t.Context(), br, s)
	got := status(t, br)
	if got.Version != "2026.12.1" || got.Checked != start || !got.Ready || !strings.Contains(got.Error, "github down") {
		t.Fatalf("status = %+v, want the cache and the error", got)
	}
	// A device check reusing the cached release is no new check.
	if o, err := s.Latest(t.Context()); err != nil || o != offer {
		t.Fatalf("offer = %+v, %v, want %+v", o, err, offer)
	}
	if got := status(t, br); got.Error == "" {
		t.Fatalf("status = %+v, error cleared without a successful check", got)
	}
	r.latestErr = nil
	refresh(t.Context(), br, s)
	want := Status{Board: x4pro, Version: "2026.12.1", Checked: start.Add(time.Minute), Ready: true}
	if got := status(t, br); got != want {
		t.Fatalf("status = %+v, want %+v", got, want)
	}
}

func TestStatusOfAnUnparsableTag(t *testing.T) {
	r, b := newReleases(), newBlobs()
	r.tag = "v2.1.0"
	s, _ := newService(t, r, b)
	br := NewBridge(b, s)
	refresh(t.Context(), br, s)
	if got := status(t, br); got.Version != "" || got.Checked != start || got.Ready || !strings.Contains(got.Error, "v2.1.0") {
		t.Fatalf("status = %+v", got)
	}
}

func TestStatusIgnoresAnAbandonedCheck(t *testing.T) {
	r, b := newReleases(), newBlobs()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r.latestErr = context.Canceled
	s, _ := newService(t, r, b)
	_, _ = s.Latest(ctx)
	if got := status(t, NewBridge(b, s)); got.Error != "" {
		t.Fatalf("status = %+v, a device giving up is no error", got)
	}
}

func TestRefreshRunsOnceAndNeverBlocks(t *testing.T) {
	r, b := newReleases(), newBlobs()
	asked, gate := make(chan struct{}, 10), make(chan struct{})
	r.onLatest = func() { asked <- struct{}{}; <-gate }
	s, _ := newService(t, r, b)
	br := NewBridge(b, s)
	ctx, cancel := context.WithCancel(t.Context())
	within(t, "Refresh", func() { br.Refresh(ctx) })
	cancel() // the browser is gone: the refresh goes on
	if got := status(t, br); !got.Refreshing {
		t.Fatalf("status = %+v, want refreshing as soon as Refresh returns", got)
	}
	<-asked // the service is now waiting for upstream
	within(t, "Statuses", func() { br.Statuses() })
	within(t, "a second Refresh", func() { br.Refresh(t.Context()) })
	close(gate)
	s.refreshes.Wait()
	s.downloads.Wait()
	if got := status(t, br); got.Refreshing || !got.Ready {
		t.Fatalf("status = %+v, want ready", got)
	}
	if r.latest != 1 {
		t.Fatalf("latest = %d, want 1", r.latest)
	}
}

func TestRefreshLogsItsOutcome(t *testing.T) {
	var logs bytes.Buffer
	r, b := newReleases(), newBlobs()
	r.latestErr = errors.New("github down")
	s := NewService(x4pro, xteink(t), r, b, time.Now, slog.New(slog.NewTextHandler(&logs, nil)))
	refresh(t.Context(), NewBridge(b, s), s)
	for _, want := range []string{"firmware refresh requested", "firmware refresh failed", "github down", "board=x4pro"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("no %q in the logs:\n%s", want, &logs)
		}
	}
}
