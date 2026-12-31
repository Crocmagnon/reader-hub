// Package firmware offers devices the newest firmware release for their board,
// downloaded once from upstream, checked against the release's SHA256SUMS and
// kept by its hash.
package firmware

import (
	"bufio"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const (
	sumsName     = "SHA256SUMS"
	releaseReuse = 10 * time.Minute
	// downloadTimeout bounds a package download, which runs detached from any
	// request: a stalled upstream must not keep the service preparing forever.
	downloadTimeout = 15 * time.Minute
	// refreshTimeout bounds a refresh's check, which runs detached from any
	// request and holds up the device checks meanwhile.
	refreshTimeout = time.Minute
	maxSumsSize    = 64 << 10
)

var (
	// ErrNoFirmware: no verified firmware to offer (no source for the board, no
	// release, no asset for the board, a tag that does not parse, a hash that
	// does not match).
	ErrNoFirmware = errors.New("no firmware")
	// ErrUpstream: the release source could not be reached and nothing is cached.
	ErrUpstream = errors.New("firmware upstream unavailable")
	// ErrPreparing: the package is downloading from the release source; the
	// device should check again later.
	ErrPreparing = errors.New("firmware being prepared")
)

// Board names a device's board, e.g. "x4pro".
type Board string

var boardRE = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

// ParseBoard validates a board name: 1 to 32 of [a-z0-9_].
func ParseBoard(s string) (Board, error) {
	if !boardRE.MatchString(s) {
		return "", fmt.Errorf("board %q: invalid", s)
	}
	return Board(s), nil
}

// Version is a release version without its tag prefix, e.g. "2026.12.1".
type Version string

var versionRE = regexp.MustCompile(`^[0-9]{4}\.[0-9]{1,2}\.[0-9]+$`)

// Source says which releases carry a board's firmware: their tag prefix, and
// the asset's name as a template of {version} and {board}.
type Source struct {
	tagPrefix, asset string
}

// NewSource returns the source of releases tagged tagPrefix+"YYYY.M.N" whose
// asset is named after the template asset, e.g. "reader-kobo-{version}-{board}.zip".
func NewSource(tagPrefix, asset string) (Source, error) {
	if tagPrefix == "" {
		return Source{}, errors.New("firmware source: empty tag prefix")
	}
	if !strings.Contains(asset, "{version}") {
		return Source{}, fmt.Errorf("firmware source: asset %q has no {version}", asset)
	}
	return Source{tagPrefix: tagPrefix, asset: asset}, nil
}

// version reads the version from a release tag such as "xteink-2026.12.1".
func (src Source) version(tag string) (Version, error) {
	v, ok := strings.CutPrefix(tag, src.tagPrefix)
	if !ok || !versionRE.MatchString(v) {
		return "", fmt.Errorf("release tag %q: not %sYYYY.M.N", tag, src.tagPrefix)
	}
	return Version(v), nil
}

func (src Source) assetName(v Version, b Board) string {
	return strings.NewReplacer("{version}", string(v), "{board}", string(b)).Replace(src.asset)
}

// Offer is a verified firmware a device may download.
type Offer struct {
	Version Version
	Board   Board
	Size    int64
	SHA256  reading.FileVersion
}

// Asset is a file attached to a release.
type Asset struct {
	Name string
	URL  string
}

// Release is a published release and its assets.
type Release struct {
	Tag    string
	Assets []Asset
}

// Releases is the source of releases: the newest published one, and its files.
type Releases interface {
	Latest(ctx context.Context) (Release, error)
	Download(ctx context.Context, a Asset) (io.ReadCloser, error)
}

// Blobs stores files by their sha256 (files.Store satisfies it as is). Put
// fails, storing nothing, when reading r fails. Prune deletes every file but
// offered and previous, and returns those deleted; with previous empty, it
// keeps the other file most recently offered.
type Blobs interface {
	Put(r io.Reader) (reading.FileVersion, int64, error)
	Open(v reading.FileVersion) (io.ReadSeekCloser, error)
	Prune(offered, previous reading.FileVersion) ([]reading.FileVersion, error)
}

// Bridge routes a device's check to its board's service, and serves any
// package of the services' caches.
type Bridge struct {
	services map[Board]*Service
}

// NewBridge returns the bridge over services.
func NewBridge(services ...*Service) *Bridge {
	m := make(map[Board]*Service, len(services))
	for _, s := range services {
		m[s.board] = s
	}
	return &Bridge{services: m}
}

// Latest returns board b's newest verified firmware.
func (br *Bridge) Latest(ctx context.Context, b Board) (Offer, error) {
	s, ok := br.services[b]
	if !ok {
		return Offer{}, fmt.Errorf("board %s: %w", b, ErrNoFirmware)
	}
	return s.Latest(ctx)
}

// Open returns the package of hash v. Only the services fill their caches, and
// only with packages whose hash matched their release's SHA256SUMS, so any of
// them is served, offered since the last restart or not.
func (br *Bridge) Open(_ context.Context, v reading.FileVersion) (io.ReadSeekCloser, error) {
	var errs []error
	for _, s := range br.services {
		f, err := s.blobs.Open(v)
		if err == nil {
			return f, nil
		}
		errs = append(errs, err)
	}
	return nil, fmt.Errorf("firmware %s: %w: %w", v, ErrNoFirmware, errors.Join(errs...))
}

// Status is what a board's service knows of its newest release.
type Status struct {
	Board       Board
	Version     Version   // of the release seen last; empty without one, or if its tag does not parse
	Checked     time.Time // when the releases were last read; zero: never since start
	Refreshing  bool
	Downloading bool
	Ready       bool   // the package is verified and offered
	Error       string // of the last check or download; empty once one succeeds
}

// Statuses returns every board's status, sorted by board. It never waits for
// the release source.
func (br *Bridge) Statuses() []Status {
	var list []Status
	for _, b := range slices.Sorted(maps.Keys(br.services)) {
		list = append(list, br.services[b].state())
	}
	return list
}

// Refresh starts checking every board's releases anew, unless the board is
// being refreshed already. It returns without waiting; ctx's cancellation does
// not stop the checks.
func (br *Bridge) Refresh(ctx context.Context) {
	for _, s := range br.services {
		s.refresh(ctx)
	}
}

// Service offers one board's newest firmware.
type Service struct {
	board    Board
	src      Source
	releases Releases
	blobs    Blobs
	now      func() time.Time
	log      *slog.Logger

	downloadTimeout time.Duration
	downloads       sync.WaitGroup // the detached package downloads
	refreshes       sync.WaitGroup // the detached refreshes

	// Read without mu, which is held during requests to the release source.
	snapshot   atomic.Pointer[Status] // all but Refreshing
	refreshing atomic.Bool

	mu        sync.Mutex
	release   *Release // seen last, at fetched
	fetched   time.Time
	offers    map[string]Offer    // by release tag
	offered   reading.FileVersion // the package offered last; empty until one is since start
	preparing string              // the release tag whose package is downloading
	failed    map[string]failure  // by release tag, the last package download, if it failed
	sourceErr error               // of the last read of the releases
	offerErr  error               // of the last attempt to offer release
}

type failure struct {
	err error
	at  time.Time
}

// NewService returns board b's service over the releases of src read from r,
// keeping verified packages in blobs, which no other board may share: older
// packages are pruned from it; now is the clock for the release reuse.
func NewService(b Board, src Source, r Releases, blobs Blobs, now func() time.Time, log *slog.Logger) *Service {
	s := &Service{
		board: b, src: src, releases: r, blobs: blobs, now: now, log: log.With("board", b),
		downloadTimeout: downloadTimeout,
		offers:          map[string]Offer{},
		failed:          map[string]failure{},
	}
	s.snapshot.Store(&Status{Board: b})
	return s
}

// state returns the service's status without waiting for the release source.
func (s *Service) state() Status {
	// Refreshing is read first: once false, the refresh's outcome is published.
	refreshing := s.refreshing.Load()
	st := *s.snapshot.Load()
	st.Refreshing = refreshing
	return st
}

// publish makes the state guarded by mu, which the caller holds, visible to Statuses.
func (s *Service) publish() {
	st := Status{Board: s.board, Checked: s.fetched}
	if s.release != nil {
		st.Version, _ = s.src.version(s.release.Tag) // empty if it does not parse; offerErr says why
		_, st.Ready = s.offers[s.release.Tag]
		st.Downloading = s.preparing == s.release.Tag
	}
	if err := cmp.Or(s.sourceErr, s.offerErr); err != nil {
		st.Error = err.Error()
	}
	s.snapshot.Store(&st)
}

// refresh checks the releases in the background, without reusing the release
// seen last or a download failure, unless a refresh is running already.
func (s *Service) refresh(ctx context.Context) {
	if !s.refreshing.CompareAndSwap(false, true) {
		s.log.Info("firmware refresh already running")
		return
	}
	s.log.Info("firmware refresh requested")
	s.refreshes.Go(func() {
		defer s.refreshing.Store(false)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), refreshTimeout)
		defer cancel()
		start := time.Now()
		_, err := s.check(ctx, true)
		st := s.state()
		attrs := []any{"version", st.Version, "ready", st.Ready, "downloading", st.Downloading, "duration", time.Since(start)}
		if errors.Is(err, ErrPreparing) {
			err = nil
		}
		// st.Error alone: the source failed and the cached release is still offered.
		if err != nil || st.Error != "" {
			s.log.Warn("firmware refresh failed", append(attrs, "err", cmp.Or(st.Error, fmt.Sprint(err)))...)
			return
		}
		s.log.Info("firmware refresh done", attrs...)
	})
}

// Latest returns the newest release's verified firmware. The first time, it
// starts downloading the package and answers ErrPreparing until it is
// verified; a failed download is answered for releaseReuse, then tried again.
func (s *Service) Latest(ctx context.Context) (Offer, error) {
	return s.check(ctx, false)
}

// check is Latest; force reads the releases again and retries a failed download.
func (s *Service) check(ctx context.Context, force bool) (Offer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.publish()

	if force || s.release == nil || s.now().Sub(s.fetched) >= releaseReuse {
		r, err := s.releases.Latest(ctx)
		if err == nil || !gaveUp(ctx) {
			s.sourceErr = err
			if err != nil {
				s.sourceErr = upstream(err)
			}
		}
		if err != nil {
			if s.release != nil {
				if o, ok := s.offers[s.release.Tag]; ok {
					s.log.Warn("firmware upstream unavailable, offering the cached release", "err", err)
					return o, nil
				}
			}
			return Offer{}, fmt.Errorf("latest release: %w", upstream(err))
		}
		s.release, s.fetched = &r, s.now()
	}
	o, err := s.offer(ctx, *s.release, force)
	switch {
	case err == nil || errors.Is(err, ErrPreparing):
		s.offerErr = nil
	case !gaveUp(ctx):
		s.offerErr = err
	}
	return o, err
}

// gaveUp reports that the caller went away, so that a failure says nothing
// about the release source. A refresh running out of time is a failure.
func gaveUp(ctx context.Context) bool { return errors.Is(ctx.Err(), context.Canceled) }

// offer returns rel's verified firmware, starting its download if needed. The
// caller holds mu.
func (s *Service) offer(ctx context.Context, rel Release, force bool) (Offer, error) {
	if o, ok := s.offers[rel.Tag]; ok {
		s.prune(o)
		return o, nil
	}
	if s.preparing == rel.Tag {
		return Offer{}, ErrPreparing
	}
	if f, ok := s.failed[rel.Tag]; ok && !force && s.now().Sub(f.at) < releaseReuse {
		return Offer{}, f.err
	}
	o, asset, err := s.resolve(ctx, rel)
	if err != nil {
		return Offer{}, err
	}
	if f, err := s.blobs.Open(o.SHA256); err == nil {
		defer func() { _ = f.Close() }()
		size, err := f.Seek(0, io.SeekEnd)
		if err != nil {
			return Offer{}, fmt.Errorf("size of cached %s: %w", asset.Name, err)
		}
		o.Size = size
		s.offers[rel.Tag] = o
		s.prune(o)
		return o, nil
	}
	s.preparing = rel.Tag
	s.downloads.Go(func() { s.prepare(context.WithoutCancel(ctx), rel.Tag, asset, o) })
	return Offer{}, ErrPreparing
}

// resolve finds the board's asset in rel and its hash in SHA256SUMS: the offer
// but for its size.
func (s *Service) resolve(ctx context.Context, rel Release) (Offer, Asset, error) {
	v, err := s.src.version(rel.Tag)
	if err != nil {
		return Offer{}, Asset{}, fmt.Errorf("%w: %w", ErrNoFirmware, err)
	}
	name := s.src.assetName(v, s.board)
	asset, ok := findAsset(rel, name)
	if !ok {
		return Offer{}, Asset{}, fmt.Errorf("%w: release %s has no %s", ErrNoFirmware, rel.Tag, name)
	}
	sumsAsset, ok := findAsset(rel, sumsName)
	if !ok {
		return Offer{}, Asset{}, fmt.Errorf("%w: release %s has no %s", ErrNoFirmware, rel.Tag, sumsName)
	}
	sums, err := s.readSums(ctx, sumsAsset)
	if err != nil {
		return Offer{}, Asset{}, err
	}
	want, ok := sums[name]
	if !ok {
		return Offer{}, Asset{}, fmt.Errorf("%w: %s of %s has no %s", ErrNoFirmware, sumsName, rel.Tag, name)
	}
	return Offer{Version: v, Board: s.board, SHA256: want}, asset, nil
}

// prepare downloads the package of release tag and offers it once its hash
// matches.
func (s *Service) prepare(ctx context.Context, tag string, a Asset, o Offer) {
	start := time.Now()
	s.log.Info("firmware download started", "asset", a.Name)
	n, err := s.download(ctx, a, o.SHA256)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.preparing == tag { // a newer release's download may have taken over
		s.preparing = ""
	}
	if err != nil {
		s.log.Warn("firmware download failed", "asset", a.Name, "duration", time.Since(start), "err", err)
		s.failed[tag] = failure{err: err, at: s.now()}
		if s.release.Tag == tag {
			s.offerErr = err
		}
		s.publish()
		return
	}
	s.log.Info("firmware download done", "asset", a.Name, "size", n, "duration", time.Since(start))
	if s.release.Tag != tag { // a newer release came meanwhile, whose prune may delete this package
		return
	}
	o.Size = n
	s.offers[tag] = o
	s.prune(o)
	s.publish()
}

// prune deletes the other packages when offered becomes the offer, except the
// one offered before, which a device may still be downloading. The caller holds
// mu. A failure only costs space.
func (s *Service) prune(offered Offer) {
	if s.offered == offered.SHA256 {
		return
	}
	removed, err := s.blobs.Prune(offered.SHA256, s.offered)
	s.offered = offered.SHA256
	if err != nil {
		s.log.Warn("firmware cache prune failed", "err", err)
	}
	if len(removed) == 0 {
		return
	}
	s.log.Info("firmware cache pruned", "offered", offered.Version, "removed", removed)
	maps.DeleteFunc(s.offers, func(_ string, o Offer) bool { return slices.Contains(removed, o.SHA256) })
}

// download stores asset a in Blobs if its hash is want, and returns its size.
func (s *Service) download(ctx context.Context, a Asset, want reading.FileVersion) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, s.downloadTimeout)
	defer cancel()
	body, err := s.releases.Download(ctx, a)
	if err != nil {
		return 0, fmt.Errorf("download %s: %w", a.Name, upstream(err))
	}
	defer func() { _ = body.Close() }()
	src := &upstreamReader{r: body}
	_, n, err := s.blobs.Put(&verifyingReader{r: src, h: sha256.New(), want: want})
	var mismatch *hashMismatch
	switch {
	case src.err != nil:
		return 0, fmt.Errorf("download %s: %w", a.Name, upstream(src.err))
	case errors.As(err, &mismatch):
		s.log.Error("firmware hash mismatch", "asset", a.Name, "want", want, "got", mismatch.got)
		return 0, fmt.Errorf("%w: %s hash mismatch", ErrNoFirmware, a.Name)
	case err != nil:
		return 0, fmt.Errorf("store %s: %w", a.Name, err)
	}
	return n, nil
}

// verifyingReader fails at the end of r when its sha256 is not want, so that
// Put never stores an unverified package, which Bridge.Open would serve.
type verifyingReader struct {
	r    io.Reader
	h    hash.Hash
	want reading.FileVersion
}

type hashMismatch struct{ got string }

func (e *hashMismatch) Error() string { return "sha256 " + e.got + " does not match SHA256SUMS" }

func (v *verifyingReader) Read(p []byte) (int, error) {
	n, err := v.r.Read(p)
	v.h.Write(p[:n])
	if errors.Is(err, io.EOF) {
		if got := hex.EncodeToString(v.h.Sum(nil)); got != string(v.want) {
			return n, &hashMismatch{got: got}
		}
	}
	return n, err
}

// upstream marks a release source error as ErrUpstream, unless the source
// already classified it (a missing release is ErrNoFirmware).
func upstream(err error) error {
	if errors.Is(err, ErrUpstream) || errors.Is(err, ErrNoFirmware) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrUpstream, err)
}

// upstreamReader records a read error, to tell an upstream failure from a
// local one when Put fails.
type upstreamReader struct {
	r   io.Reader
	err error
}

func (u *upstreamReader) Read(p []byte) (int, error) {
	n, err := u.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		u.err = err
	}
	return n, err
}

func findAsset(rel Release, name string) (Asset, bool) {
	for _, a := range rel.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return Asset{}, false
}

func (s *Service) readSums(ctx context.Context, a Asset) (map[string]reading.FileVersion, error) {
	body, err := s.releases.Download(ctx, a)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", a.Name, upstream(err))
	}
	defer func() { _ = body.Close() }()
	sums, err := parseSums(io.LimitReader(body, maxSumsSize))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoFirmware, err)
	}
	return sums, nil
}

// parseSums reads sha256sum output: "<hex>  <name>" or "<hex> *<name>" lines.
func parseSums(r io.Reader) (map[string]reading.FileVersion, error) {
	sums := map[string]reading.FileVersion{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text() // ScanLines drops a trailing \r
		if strings.TrimSpace(line) == "" {
			continue
		}
		h, rest, _ := strings.Cut(line, " ")
		b, err := hex.DecodeString(h)
		if err != nil || len(b) != 32 || len(rest) < 2 || (rest[0] != ' ' && rest[0] != '*') {
			return nil, fmt.Errorf("%s: malformed line %q", sumsName, line)
		}
		sums[rest[1:]] = reading.FileVersion(strings.ToLower(h))
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", sumsName, err)
	}
	return sums, nil
}
