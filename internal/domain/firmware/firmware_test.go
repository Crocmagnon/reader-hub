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
	"slices"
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
	// onDownloadOf, if set, gives the content of the named assets.
	onDownloadOf map[string]func(ctx context.Context) io.Reader
	// onLatest, if set, runs when a release is asked for.
	onLatest func()
}

func (f *fakeReleases) downloadCount(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.downloads[name]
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
	if f.onLatest != nil {
		f.onLatest()
	}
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
	if fn, ok := f.onDownloadOf[a.Name]; ok {
		return io.NopCloser(fn(ctx)), nil
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

type nopSeekCloser struct{ *bytes.Reader }

func (nopSeekCloser) Close() error { return nil }

type fakeBlobs struct {
	mu     sync.Mutex
	files  map[reading.FileVersion][]byte
	putErr error
	stored int                   // files stored by Put, removed since or not
	order  []reading.FileVersion // by the time stored or offered, the last one last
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
	b.stored++
	b.order = append(b.order, v)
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

func (b *fakeBlobs) Prune(offered, previous reading.FileVersion) ([]reading.FileVersion, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.order = append(slices.DeleteFunc(b.order, func(v reading.FileVersion) bool { return v == offered }), offered)
	if n := len(b.order); previous == "" && n > 1 {
		previous = b.order[n-2]
	}
	var removed []reading.FileVersion
	b.order = slices.DeleteFunc(b.order, func(v reading.FileVersion) bool {
		if v == offered || v == previous {
			return false
		}
		delete(b.files, v)
		removed = append(removed, v)
		return true
	})
	return removed, nil
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

const x4pro = Board("x4pro")

func xteink(t *testing.T) Source {
	t.Helper()
	src, err := NewSource("xteink-", "reader-xteink-{version}-{board}.bin")
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func newBoardService(t *testing.T, b Board, r Releases, blobs Blobs) (*Service, *clock) {
	t.Helper()
	c := &clock{t: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	return NewService(b, xteink(t), r, blobs, c.now, slog.New(slog.DiscardHandler)), c
}

func newService(t *testing.T, r Releases, b Blobs) (*Service, *clock) {
	t.Helper()
	return newBoardService(t, x4pro, r, b)
}

// latest is s.Latest once any package download it starts is over.
func latest(ctx context.Context, s *Service) (Offer, error) {
	o, err := s.Latest(ctx)
	if !errors.Is(err, ErrPreparing) {
		return o, err
	}
	s.downloads.Wait()
	return s.Latest(ctx)
}

func TestLatestPreparesThenOffers(t *testing.T) {
	r, b := newReleases(), newBlobs()
	s, _ := newService(t, r, b)
	if _, err := s.Latest(t.Context()); !errors.Is(err, ErrPreparing) {
		t.Fatalf("first check: err = %v, want ErrPreparing", err)
	}
	s.downloads.Wait()
	o, err := s.Latest(t.Context())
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
	f, err := NewBridge(s).Open(t.Context(), o.SHA256)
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
	s, c := newService(t, r, newBlobs())
	if _, err := latest(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	c.add(9 * time.Minute)
	if _, err := s.Latest(t.Context()); err != nil {
		t.Fatal(err)
	}
	if r.latest != 1 || r.downloads[binName] != 1 {
		t.Fatalf("latest = %d, downloads = %d, want 1 and 1", r.latest, r.downloads[binName])
	}
}

func TestLatestReasksAfterTenMinutes(t *testing.T) {
	r := newReleases()
	s, c := newService(t, r, newBlobs())
	if _, err := latest(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	c.add(10 * time.Minute)
	if _, err := s.Latest(t.Context()); err != nil {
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
	s, _ := newService(t, r, b)
	o, err := s.Latest(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if o.SHA256 != sha(image) || o.Size != int64(len(image)) {
		t.Fatalf("offer = %+v", o)
	}
	if r.downloads[binName] != 0 {
		t.Fatalf("downloads = %d, want 0", r.downloads[binName])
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
	cancel() // the device gave up as soon as it was told to come back later
	r.onDownload = func(dctx context.Context) io.Reader {
		return ctxReader{dctx, bytes.NewReader(image)}
	}
	s, _ := newService(t, r, b)
	if _, err := s.Latest(ctx); !errors.Is(err, ErrPreparing) {
		t.Fatalf("err = %v, want ErrPreparing", err)
	}
	s.downloads.Wait()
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

func TestLatestDoesNotWaitForTheDownload(t *testing.T) {
	r, b := newReleases(), newBlobs()
	s, _ := newService(t, r, b)
	s.downloadTimeout = time.Hour
	release := make(chan struct{})
	r.onDownload = func(dctx context.Context) io.Reader {
		<-release
		return bytes.NewReader(image)
	}
	for range 2 {
		done := make(chan error, 1)
		go func() { _, err := s.Latest(t.Context()); done <- err }()
		select {
		case err := <-done:
			if !errors.Is(err, ErrPreparing) {
				t.Fatalf("err = %v, want ErrPreparing", err)
			}
		case <-time.After(time.Second):
			t.Fatal("Latest waited for the download")
		}
	}
	close(release)
	s.downloads.Wait()
	if _, err := s.Latest(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestLatestDownloadTimesOut(t *testing.T) {
	r, b := newReleases(), newBlobs()
	s, _ := newService(t, r, b)
	s.downloadTimeout = 10 * time.Millisecond
	r.onDownload = func(dctx context.Context) io.Reader { return blockingReader{dctx} }
	if _, err := latest(t.Context(), s); !errors.Is(err, ErrUpstream) {
		t.Fatalf("err = %v, want ErrUpstream", err)
	}
}

func TestLatestFailedDownloadRetriedAfterTenMinutes(t *testing.T) {
	r, b := newReleases(), newBlobs()
	s, c := newService(t, r, b)
	s.downloadTimeout = 10 * time.Millisecond
	r.onDownload = func(dctx context.Context) io.Reader { return blockingReader{dctx} }
	if _, err := latest(t.Context(), s); !errors.Is(err, ErrUpstream) {
		t.Fatalf("err = %v, want ErrUpstream", err)
	}
	c.add(9 * time.Minute)
	if _, err := s.Latest(t.Context()); !errors.Is(err, ErrUpstream) {
		t.Fatalf("within ten minutes: err = %v, want the failure again", err)
	}
	if r.downloads[binName] != 1 {
		t.Fatalf("downloads = %d, want 1", r.downloads[binName])
	}
	r.onDownload = nil
	c.add(time.Minute)
	if _, err := latest(t.Context(), s); err != nil {
		t.Fatalf("after ten minutes: %v", err)
	}
}

func TestLatestStoreFailureIsLocal(t *testing.T) {
	b := newBlobs()
	b.putErr = errors.New("disk full")
	s, _ := newService(t, newReleases(), b)
	_, err := latest(t.Context(), s)
	if err == nil || errors.Is(err, ErrUpstream) || errors.Is(err, ErrNoFirmware) {
		t.Fatalf("err = %v, want a plain error", err)
	}
}

func TestLatestNoAssetForBoard(t *testing.T) {
	s, _ := newBoardService(t, Board("x3"), newReleases(), newBlobs())
	if _, err := s.Latest(t.Context()); !errors.Is(err, ErrNoFirmware) {
		t.Fatalf("err = %v, want ErrNoFirmware", err)
	}
}

func TestLatestMissingSums(t *testing.T) {
	r := newReleases()
	delete(r.files, "SHA256SUMS")
	s, _ := newService(t, r, newBlobs())
	if _, err := s.Latest(t.Context()); !errors.Is(err, ErrNoFirmware) {
		t.Fatalf("err = %v, want ErrNoFirmware", err)
	}
}

func TestLatestAssetNotInSums(t *testing.T) {
	r := newReleases()
	r.files["SHA256SUMS"] = fmt.Appendf(nil, "%s  other.bin\n", sha(image))
	s, _ := newService(t, r, newBlobs())
	if _, err := s.Latest(t.Context()); !errors.Is(err, ErrNoFirmware) {
		t.Fatalf("err = %v, want ErrNoFirmware", err)
	}
}

func TestLatestHashMismatch(t *testing.T) {
	r, b := newReleases(), newBlobs()
	r.files["SHA256SUMS"] = fmt.Appendf(nil, "%s  %s\n", sha([]byte("something else")), binName)
	s, _ := newService(t, r, b)
	if _, err := latest(t.Context(), s); !errors.Is(err, ErrNoFirmware) {
		t.Fatalf("err = %v, want ErrNoFirmware", err)
	}
	if b.stored != 0 {
		t.Fatalf("blobs stored %d files, want 0: Open would serve them", b.stored)
	}
	if _, err := NewBridge(s).Open(t.Context(), sha(image)); !errors.Is(err, ErrNoFirmware) {
		t.Fatalf("Open err = %v, want ErrNoFirmware", err)
	}
}

func TestLatestBadTag(t *testing.T) {
	r := newReleases()
	r.tag = "v2.1.0"
	s, _ := newService(t, r, newBlobs())
	if _, err := s.Latest(t.Context()); !errors.Is(err, ErrNoFirmware) {
		t.Fatalf("err = %v, want ErrNoFirmware", err)
	}
}

func TestLatestGitHubDownUsesCache(t *testing.T) {
	r := newReleases()
	s, c := newService(t, r, newBlobs())
	want, err := latest(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	r.latestErr = errors.New("github down")
	c.add(time.Hour)
	got, err := s.Latest(t.Context())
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
	s, _ := newService(t, r, newBlobs())
	if _, err := s.Latest(t.Context()); !errors.Is(err, ErrUpstream) {
		t.Fatalf("err = %v, want ErrUpstream", err)
	}
}

func TestLatestNoReleaseIsOnlyNoFirmware(t *testing.T) {
	r := newReleases()
	r.latestErr = fmt.Errorf("%w: status 404", ErrNoFirmware)
	s, _ := newService(t, r, newBlobs())
	_, err := s.Latest(t.Context())
	if !errors.Is(err, ErrNoFirmware) || errors.Is(err, ErrUpstream) {
		t.Fatalf("err = %v, want ErrNoFirmware only", err)
	}
}

func TestLatestUpstreamErrorWrappedOnce(t *testing.T) {
	r := newReleases()
	r.latestErr = fmt.Errorf("%w: status 503", ErrUpstream) // as the GitHub adapter reports it
	s, _ := newService(t, r, newBlobs())
	_, err := s.Latest(t.Context())
	if err == nil {
		t.Fatal("Latest succeeded, want an error")
	}
	if got := strings.Count(err.Error(), ErrUpstream.Error()); got != 1 {
		t.Fatalf("err = %q, want %q once", err, ErrUpstream)
	}
}

func TestLatestNewReleaseDuringDownloadDownloadsOnce(t *testing.T) {
	r, b := newReleases(), newBlobs()
	s, c := newService(t, r, b)
	releaseA := make(chan struct{})
	r.onDownload = func(context.Context) io.Reader { return gatedReader{releaseA, bytes.NewReader(image)} }
	if _, err := s.Latest(t.Context()); !errors.Is(err, ErrPreparing) {
		t.Fatalf("release A: err = %v, want ErrPreparing", err)
	}
	for r.downloadCount(binName) == 0 { // A's download started before B is published
		time.Sleep(time.Millisecond)
	}

	const tagB, binB = "xteink-2026.12.2", "reader-xteink-2026.12.2-x4pro.bin"
	imageB := []byte("firmware image B")
	releaseB := make(chan struct{})
	r.mu.Lock()
	r.tag = tagB
	r.files = map[string][]byte{binB: imageB, "SHA256SUMS": fmt.Appendf(nil, "%s  %s\n", sha(imageB), binB)}
	r.mu.Unlock()
	r.onDownload = nil
	r.onDownloadOf = map[string]func(context.Context) io.Reader{binB: func(context.Context) io.Reader {
		return gatedReader{releaseB, bytes.NewReader(imageB)}
	}}
	c.add(releaseReuse)
	if _, err := s.Latest(t.Context()); !errors.Is(err, ErrPreparing) {
		t.Fatalf("release B: err = %v, want ErrPreparing", err)
	}
	close(releaseA)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		if f, err := b.Open(sha(image)); err == nil {
			_ = f.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("release A never stored")
		}
	}
	if _, err := s.Latest(t.Context()); !errors.Is(err, ErrPreparing) {
		t.Fatalf("release B, after A finished: err = %v, want ErrPreparing", err)
	}
	close(releaseB)
	s.downloads.Wait()
	if n := r.downloadCount(binB); n != 1 {
		t.Fatalf("release B downloaded %d times, want 1", n)
	}
}

// gatedReader reads r once gate is closed, like a slow upstream.
type gatedReader struct {
	gate <-chan struct{}
	r    io.Reader
}

func (g gatedReader) Read(p []byte) (int, error) {
	<-g.gate
	return g.r.Read(p)
}

func TestLatestConcurrentDownloadsOnce(t *testing.T) {
	r := newReleases()
	s, _ := newService(t, r, newBlobs())
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if _, err := s.Latest(t.Context()); err != nil && !errors.Is(err, ErrPreparing) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	s.downloads.Wait()
	if r.downloads[binName] != 1 {
		t.Fatalf("downloads = %d, want 1", r.downloads[binName])
	}
}

func TestBridgeRoutesByBoard(t *testing.T) {
	const kobo = Board("kobo")
	const zipName = "reader-kobo-2026.12.1-kobo.zip"
	pkg := []byte("kobo package bytes")
	kr := &fakeReleases{tag: "kobo-2026.12.1", downloads: map[string]int{}, files: map[string][]byte{
		zipName:      pkg,
		"SHA256SUMS": fmt.Appendf(nil, "%s  %s\n", sha(pkg), zipName),
	}}
	ksrc, err := NewSource("kobo-", "reader-kobo-{version}-{board}.zip")
	if err != nil {
		t.Fatal(err)
	}
	b := newBlobs()
	xs, _ := newService(t, newReleases(), b)
	ks := NewService(kobo, ksrc, kr, b, time.Now, slog.New(slog.DiscardHandler))
	br := NewBridge(xs, ks)

	for _, s := range []*Service{xs, ks} {
		_, _ = s.Latest(t.Context())
		s.downloads.Wait()
	}
	x, err := br.Latest(t.Context(), x4pro)
	if err != nil || x.SHA256 != sha(image) || x.Board != x4pro {
		t.Fatalf("x4pro: %+v, %v", x, err)
	}
	k, err := br.Latest(t.Context(), kobo)
	if err != nil || k.SHA256 != sha(pkg) || k.Board != kobo || k.Version != "2026.12.1" {
		t.Fatalf("kobo: %+v, %v", k, err)
	}
	if _, err := br.Latest(t.Context(), Board("x3")); !errors.Is(err, ErrNoFirmware) {
		t.Fatalf("unknown board: err = %v, want ErrNoFirmware", err)
	}
}

func TestBridgeOpenServesTheCacheAfterRestart(t *testing.T) {
	b := newBlobs()
	v, _, _ := b.Put(bytes.NewReader(image)) // verified before the restart, not offered since
	s, _ := newService(t, newReleases(), b)
	br := NewBridge(s)
	f, err := br.Open(t.Context(), v)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := br.Open(t.Context(), sha([]byte("unknown"))); !errors.Is(err, ErrNoFirmware) {
		t.Fatalf("unknown hash: err = %v, want ErrNoFirmware", err)
	}
}

// publish makes release n of r's board the newest, with its own image.
func (f *fakeReleases) publish(n int) reading.FileVersion {
	img, name := fmt.Appendf(nil, "image %d", n), fmt.Sprintf("reader-xteink-2026.12.%d-x4pro.bin", n)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tag = fmt.Sprintf("xteink-2026.12.%d", n)
	f.files = map[string][]byte{name: img, "SHA256SUMS": fmt.Appendf(nil, "%s  %s\n", sha(img), name)}
	return sha(img)
}

func TestLatestPrunesAllButTheOfferedAndThePreviousPackage(t *testing.T) {
	r, b := newReleases(), newBlobs()
	s, c := newService(t, r, b)
	var v []reading.FileVersion
	offer := func(n int) {
		t.Helper()
		v = append(v, r.publish(n))
		c.add(releaseReuse)
		if o, err := latest(t.Context(), s); err != nil || o.SHA256 != v[len(v)-1] {
			t.Fatalf("release %d: %+v, %v", n, o, err)
		}
	}
	has := func(want ...bool) {
		t.Helper()
		for i, w := range want {
			_, err := NewBridge(s).Open(t.Context(), v[i])
			if (err == nil) != w {
				t.Errorf("package %d cached: %v, want %v", i, err == nil, w)
			}
		}
	}
	offer(1)
	offer(2)
	has(true, true)
	offer(3)
	has(false, true, true)

	s, c = newService(t, r, b) // a restart forgets the offers, not the packages
	offer(4)
	has(false, false, true, true)

	offer(1) // later releases withdrawn: a pruned package is downloaded again
	has(true, false, false, true)
}

func TestLatestKeepsThePackageOfferedJustBefore(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("restart %v", restart), func(t *testing.T) {
			r, b := newReleases(), newBlobs()
			s, c := newService(t, r, b)
			offer := func(n int) reading.FileVersion {
				t.Helper()
				v := r.publish(n)
				c.add(releaseReuse)
				if o, err := latest(t.Context(), s); err != nil || o.SHA256 != v {
					t.Fatalf("release %d: %+v, %v", n, o, err)
				}
				return v
			}
			one := offer(1)
			withdrawn := offer(2)
			offer(1)
			if restart {
				s, c = newService(t, r, b)
			}
			offer(3)
			if _, err := b.Open(one); err != nil {
				t.Errorf("the package offered just before is gone: %v", err)
			}
			if _, err := b.Open(withdrawn); err == nil {
				t.Error("the withdrawn package is still there")
			}
		})
	}
}

func TestLatestSupersededDownloadDoesNotReplaceThePreviousPackage(t *testing.T) {
	r, b := newReleases(), newBlobs()
	s, c := newService(t, r, b)
	slow := r.publish(1)
	gate := make(chan struct{})
	r.onDownloadOf = map[string]func(context.Context) io.Reader{"reader-xteink-2026.12.1-x4pro.bin": func(context.Context) io.Reader {
		return gatedReader{gate, strings.NewReader("image 1")}
	}}
	if _, err := s.Latest(t.Context()); !errors.Is(err, ErrPreparing) {
		t.Fatal(err)
	}
	for r.downloadCount("reader-xteink-2026.12.1-x4pro.bin") == 0 {
		time.Sleep(time.Millisecond)
	}
	two := r.publish(2)
	c.add(releaseReuse)
	for {
		if _, err := s.Latest(t.Context()); err == nil {
			break
		} else if !errors.Is(err, ErrPreparing) {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
	close(gate)
	s.downloads.Wait()
	r.publish(3)
	c.add(releaseReuse)
	if _, err := latest(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Open(two); err != nil {
		t.Errorf("the package offered just before is gone: %v", err)
	}
	if _, err := b.Open(slow); err == nil {
		t.Error("the package never offered is still there")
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

func TestNewSource(t *testing.T) {
	if _, err := NewSource("", "a-{version}.bin"); err == nil {
		t.Error("empty tag prefix accepted")
	}
	if _, err := NewSource("kobo-", "reader-kobo.zip"); err == nil {
		t.Error("asset without {version} accepted")
	}
}

func TestSourceVersion(t *testing.T) {
	src := xteink(t)
	v, err := src.version("xteink-2026.12.1")
	if err != nil || v != "2026.12.1" {
		t.Fatalf("version = %q, %v", v, err)
	}
	for _, bad := range []string{"v2.1.0", "2026.12.1", "xteink-2026.123.1", "xteink-26.1.1", "xteink-2026.1.1-rc1", "kobo-2026.12.1"} {
		if _, err := src.version(bad); err == nil {
			t.Errorf("version(%q) accepted", bad)
		}
	}
	if got := src.assetName("2026.12.1", x4pro); got != binName {
		t.Errorf("assetName = %q, want %q", got, binName)
	}
}
