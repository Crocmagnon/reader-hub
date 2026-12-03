package firmware

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const (
	tag     = "xteink-2026.12.1"
	binName = "reader-xteink-2026.12.1-x4pro.bin"
)

var image = []byte("firmware image bytes")

func sha(b []byte) reading.FileVersion {
	h := sha256.Sum256(b)
	return reading.FileVersion(hex.EncodeToString(h[:]))
}

// fakeReleases serves one release from in-memory files.
type fakeReleases struct {
	mu        sync.Mutex
	tag       string
	files     map[string][]byte
	latestErr error // if set, what Latest returns
	latest    int
	downloads map[string]int
	// onDownload, if set, runs when the firmware image download starts.
	onDownload func(ctx context.Context) io.Reader
}

func newReleases() *fakeReleases {
	return &fakeReleases{
		tag: tag,
		files: map[string][]byte{
			binName:      image,
			"SHA256SUMS": fmt.Appendf(nil, "%s  %s\n", sha(image), binName),
		},
		downloads: map[string]int{},
	}
}

func (f *fakeReleases) Latest(context.Context) (Release, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.latest++
	if f.latestErr != nil {
		return Release{}, f.latestErr
	}
	r := Release{Tag: f.tag}
	for name := range f.files {
		r.Assets = append(r.Assets, Asset{Name: name, URL: "https://example/" + name})
	}
	return r, nil
}

func (f *fakeReleases) Download(ctx context.Context, a Asset) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.downloads[a.Name]++
	b, ok := f.files[a.Name]
	if !ok {
		return nil, errors.New("not found")
	}
	if a.Name == binName && f.onDownload != nil {
		return io.NopCloser(f.onDownload(ctx)), nil
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

type nopSeekCloser struct{ *bytes.Reader }

func (nopSeekCloser) Close() error { return nil }

type fakeBlobs struct {
	mu     sync.Mutex
	files  map[reading.FileVersion][]byte
	putErr error
}

func newBlobs() *fakeBlobs { return &fakeBlobs{files: map[reading.FileVersion][]byte{}} }

func (b *fakeBlobs) Put(r io.Reader) (reading.FileVersion, int64, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return "", 0, err
	}
	if b.putErr != nil {
		return "", 0, b.putErr
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	v := sha(data)
	b.files[v] = data
	return v, int64(len(data)), nil
}

func (b *fakeBlobs) Open(v reading.FileVersion) (io.ReadSeekCloser, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	data, ok := b.files[v]
	if !ok {
		return nil, errors.New("not found")
	}
	return nopSeekCloser{bytes.NewReader(data)}, nil
}

func (b *fakeBlobs) Remove(v reading.FileVersion) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.files, v)
	return nil
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newService(r Releases, b Blobs) (*Service, *clock) {
	c := &clock{t: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	return NewService(r, b, c.now, slog.New(slog.DiscardHandler)), c
}

const x4pro = Board("x4pro")

func TestLatestDownloadsVerifiesAndOffers(t *testing.T) {
	r, b := newReleases(), newBlobs()
	s, _ := newService(r, b)
	o, err := s.Latest(t.Context(), x4pro)
	if err != nil {
		t.Fatal(err)
	}
	want := Offer{Version: "2026.12.1", Board: x4pro, Size: int64(len(image)), SHA256: sha(image)}
	if o != want {
		t.Fatalf("offer = %+v, want %+v", o, want)
	}
	if r.downloads[binName] != 1 {
		t.Fatalf("downloads = %d, want 1", r.downloads[binName])
	}
	f, err := s.Open(t.Context(), o.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(f)
	if !bytes.Equal(got, image) {
		t.Fatalf("Open served %q", got)
	}
}

func TestLatestReusesWithinTenMinutes(t *testing.T) {
	r := newReleases()
	s, c := newService(r, newBlobs())
	if _, err := s.Latest(t.Context(), x4pro); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(9 * time.Minute)
	if _, err := s.Latest(t.Context(), x4pro); err != nil {
		t.Fatal(err)
	}
	if r.latest != 1 || r.downloads[binName] != 1 {
		t.Fatalf("latest = %d, downloads = %d, want 1 and 1", r.latest, r.downloads[binName])
	}
}

func TestLatestReasksAfterTenMinutes(t *testing.T) {
	r := newReleases()
	s, c := newService(r, newBlobs())
	if _, err := s.Latest(t.Context(), x4pro); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(10 * time.Minute)
	if _, err := s.Latest(t.Context(), x4pro); err != nil {
		t.Fatal(err)
	}
	if r.latest != 2 {
		t.Fatalf("latest = %d, want 2", r.latest)
	}
	if r.downloads[binName] != 1 {
		t.Fatalf("same release downloaded %d times, want 1", r.downloads[binName])
	}
}

func TestLatestReusesCachedBlobAfterRestart(t *testing.T) {
	b := newBlobs()
	if _, _, err := b.Put(bytes.NewReader(image)); err != nil {
		t.Fatal(err)
	}
	r := newReleases()
	s, _ := newService(r, b)
	o, err := s.Latest(t.Context(), x4pro)
	if err != nil {
		t.Fatal(err)
	}
	if o.SHA256 != sha(image) || o.Size != int64(len(image)) {
		t.Fatalf("offer = %+v", o)
	}
	if r.downloads[binName] != 0 {
		t.Fatalf("downloads = %d, want 0", r.downloads[binName])
	}
	if _, err := s.Open(t.Context(), o.SHA256); err != nil {
		t.Fatal(err)
	}
}

// ctxReader fails like an HTTP body whose request context was cancelled.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func TestLatestDownloadSurvivesCancel(t *testing.T) {
	r, b := newReleases(), newBlobs()
	ctx, cancel := context.WithCancel(t.Context())
	r.onDownload = func(dctx context.Context) io.Reader {
		cancel() // the device gives up mid-download
		return ctxReader{dctx, bytes.NewReader(image)}
	}
	s, _ := newService(r, b)
	if _, err := s.Latest(ctx, x4pro); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.files[sha(image)]; !ok {
		t.Fatal("blob not stored")
	}
}

// blockingReader blocks until its context is done, like a stalled upstream.
type blockingReader struct{ ctx context.Context }

func (b blockingReader) Read([]byte) (int, error) {
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func TestLatestDownloadTimesOut(t *testing.T) {
	r, b := newReleases(), newBlobs()
	s, _ := newService(r, b)
	s.downloadTimeout = 10 * time.Millisecond
	openDone := make(chan error, 1)
	r.onDownload = func(dctx context.Context) io.Reader {
		go func() { // Open must not wait behind the download
			_, err := s.Open(t.Context(), sha(image))
			openDone <- err
		}()
		select {
		case err := <-openDone:
			if !errors.Is(err, ErrNoFirmware) {
				t.Errorf("Open err = %v, want ErrNoFirmware", err)
			}
		case <-time.After(time.Second):
			t.Error("Open waited behind the download")
		}
		return blockingReader{dctx}
	}
	if _, err := s.Latest(t.Context(), x4pro); !errors.Is(err, ErrUpstream) {
		t.Fatalf("err = %v, want ErrUpstream", err)
	}
}

func TestLatestStoreFailureIsLocal(t *testing.T) {
	b := newBlobs()
	b.putErr = errors.New("disk full")
	s, _ := newService(newReleases(), b)
	_, err := s.Latest(t.Context(), x4pro)
	if err == nil || errors.Is(err, ErrUpstream) || errors.Is(err, ErrNoFirmware) {
		t.Fatalf("err = %v, want a plain error", err)
	}
}

func TestOpenOfferedBlobMissing(t *testing.T) {
	b := newBlobs()
	s, _ := newService(newReleases(), b)
	o, err := s.Latest(t.Context(), x4pro)
	if err != nil {
		t.Fatal(err)
	}
	_ = b.Remove(o.SHA256)
	if _, err := s.Open(t.Context(), o.SHA256); !errors.Is(err, ErrNoFirmware) {
		t.Fatalf("err = %v, want ErrNoFirmware", err)
	}
}

func TestLatestNoAssetForBoard(t *testing.T) {
	s, _ := newService(newReleases(), newBlobs())
	if _, err := s.Latest(t.Context(), Board("x3")); !errors.Is(err, ErrNoFirmware) {
		t.Fatalf("err = %v, want ErrNoFirmware", err)
	}
}

func TestLatestMissingSums(t *testing.T) {
	r := newReleases()
	delete(r.files, "SHA256SUMS")
	s, _ := newService(r, newBlobs())
	if _, err := s.Latest(t.Context(), x4pro); !errors.Is(err, ErrNoFirmware) {
		t.Fatalf("err = %v, want ErrNoFirmware", err)
	}
}

func TestLatestAssetNotInSums(t *testing.T) {
	r := newReleases()
	r.files["SHA256SUMS"] = fmt.Appendf(nil, "%s  other.bin\n", sha(image))
	s, _ := newService(r, newBlobs())
	if _, err := s.Latest(t.Context(), x4pro); !errors.Is(err, ErrNoFirmware) {
		t.Fatalf("err = %v, want ErrNoFirmware", err)
	}
}

func TestLatestHashMismatch(t *testing.T) {
	r, b := newReleases(), newBlobs()
	r.files["SHA256SUMS"] = fmt.Appendf(nil, "%s  %s\n", sha([]byte("something else")), binName)
	s, _ := newService(r, b)
	if _, err := s.Latest(t.Context(), x4pro); !errors.Is(err, ErrNoFirmware) {
		t.Fatalf("err = %v, want ErrNoFirmware", err)
	}
	if len(b.files) != 0 {
		t.Fatalf("blobs kept %d files, want 0", len(b.files))
	}
	if _, err := s.Open(t.Context(), sha(image)); !errors.Is(err, ErrNoFirmware) {
		t.Fatalf("Open err = %v, want ErrNoFirmware", err)
	}
}

func TestLatestBadTag(t *testing.T) {
	r := newReleases()
	r.tag = "v2.1.0"
	s, _ := newService(r, newBlobs())
	if _, err := s.Latest(t.Context(), x4pro); !errors.Is(err, ErrNoFirmware) {
		t.Fatalf("err = %v, want ErrNoFirmware", err)
	}
}

func TestLatestGitHubDownUsesCache(t *testing.T) {
	r := newReleases()
	s, c := newService(r, newBlobs())
	want, err := s.Latest(t.Context(), x4pro)
	if err != nil {
		t.Fatal(err)
	}
	r.latestErr = errors.New("github down")
	c.t = c.t.Add(time.Hour)
	got, err := s.Latest(t.Context(), x4pro)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("offer = %+v, want %+v", got, want)
	}
}

func TestLatestGitHubDownNothingCached(t *testing.T) {
	r := newReleases()
	r.latestErr = errors.New("github down")
	s, _ := newService(r, newBlobs())
	if _, err := s.Latest(t.Context(), x4pro); !errors.Is(err, ErrUpstream) {
		t.Fatalf("err = %v, want ErrUpstream", err)
	}
}

func TestLatestNoReleaseIsOnlyNoFirmware(t *testing.T) {
	r := newReleases()
	r.latestErr = fmt.Errorf("%w: status 404", ErrNoFirmware)
	s, _ := newService(r, newBlobs())
	_, err := s.Latest(t.Context(), x4pro)
	if !errors.Is(err, ErrNoFirmware) || errors.Is(err, ErrUpstream) {
		t.Fatalf("err = %v, want ErrNoFirmware only", err)
	}
}

func TestLatestUpstreamErrorWrappedOnce(t *testing.T) {
	r := newReleases()
	r.latestErr = fmt.Errorf("%w: status 503", ErrUpstream) // as the GitHub adapter reports it
	s, _ := newService(r, newBlobs())
	_, err := s.Latest(t.Context(), x4pro)
	if err == nil {
		t.Fatal("Latest succeeded, want an error")
	}
	if got := strings.Count(err.Error(), ErrUpstream.Error()); got != 1 {
		t.Fatalf("err = %q, want %q once", err, ErrUpstream)
	}
}

func TestLatestConcurrentDownloadsOnce(t *testing.T) {
	r := newReleases()
	s, _ := newService(r, newBlobs())
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if _, err := s.Latest(t.Context(), x4pro); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if r.downloads[binName] != 1 {
		t.Fatalf("downloads = %d, want 1", r.downloads[binName])
	}
}

func TestOpenUnknownHash(t *testing.T) {
	b := newBlobs()
	v, _, _ := b.Put(bytes.NewReader(image)) // held, but never offered
	s, _ := newService(newReleases(), b)
	if _, err := s.Open(t.Context(), v); !errors.Is(err, ErrNoFirmware) {
		t.Fatalf("err = %v, want ErrNoFirmware", err)
	}
}

func TestParseSums(t *testing.T) {
	a, b := sha([]byte("a")), sha([]byte("b"))
	got, err := parseSums(strings.NewReader(fmt.Sprintf("%s  a.bin\r\n\r\n%s *b.bin\r\n", a, strings.ToUpper(string(b)))))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["a.bin"] != a || got["b.bin"] != b {
		t.Fatalf("sums = %v", got)
	}
	for _, bad := range []string{
		"nothex  a.bin",
		string(a) + " a.bin",
		string(a) + "  ",
		string(a[:10]) + "  a.bin",
	} {
		if _, err := parseSums(strings.NewReader(bad)); err == nil {
			t.Errorf("parseSums(%q) accepted a malformed line", bad)
		}
	}
}

func TestParseBoard(t *testing.T) {
	for _, ok := range []string{"x4pro", "x3", "a_b", strings.Repeat("a", 32)} {
		if _, err := ParseBoard(ok); err != nil {
			t.Errorf("ParseBoard(%q): %v", ok, err)
		}
	}
	for _, bad := range []string{"", "X4", "x4-pro", "../x", strings.Repeat("a", 33)} {
		if _, err := ParseBoard(bad); err == nil {
			t.Errorf("ParseBoard(%q) accepted", bad)
		}
	}
}

func TestParseVersion(t *testing.T) {
	v, err := ParseVersion("xteink-2026.12.1")
	if err != nil || v != "2026.12.1" {
		t.Fatalf("ParseVersion = %q, %v", v, err)
	}
	for _, bad := range []string{"v2.1.0", "2026.12.1", "xteink-2026.123.1", "xteink-26.1.1", "xteink-2026.1.1-rc1"} {
		if _, err := ParseVersion(bad); err == nil {
			t.Errorf("ParseVersion(%q) accepted", bad)
		}
	}
}
