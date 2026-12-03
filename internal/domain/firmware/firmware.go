// Package firmware offers devices the fork's newest firmware release for their
// board, downloaded once from upstream, checked against the release's
// SHA256SUMS and kept by its hash.
package firmware

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const (
	tagPrefix    = "xteink-"
	sumsName     = "SHA256SUMS"
	releaseReuse = 10 * time.Minute
	// downloadTimeout bounds an image download, which runs detached from the
	// caller under the service lock: a stalled upstream must not hold it forever.
	downloadTimeout = 5 * time.Minute
	maxSumsSize     = 64 << 10
)

var (
	// ErrNoFirmware: no verified firmware to offer (no release, no asset for the
	// board, a tag that does not parse, a hash that does not match).
	ErrNoFirmware = errors.New("no firmware")
	// ErrUpstream: the release source could not be reached and nothing is cached.
	ErrUpstream = errors.New("firmware upstream unavailable")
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

// ParseVersion reads the version from a release tag such as "xteink-2026.12.1".
func ParseVersion(tag string) (Version, error) {
	v, ok := strings.CutPrefix(tag, tagPrefix)
	if !ok || !versionRE.MatchString(v) {
		return "", fmt.Errorf("release tag %q: not %sYYYY.M.N", tag, tagPrefix)
	}
	return Version(v), nil
}

func assetName(v Version, b Board) string {
	return fmt.Sprintf("reader-xteink-%s-%s.bin", v, b)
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

// Blobs stores files by their sha256 (files.Store satisfies it as is).
type Blobs interface {
	Put(r io.Reader) (reading.FileVersion, int64, error)
	Open(v reading.FileVersion) (io.ReadSeekCloser, error)
	Remove(v reading.FileVersion) error
}

type offerKey struct {
	tag   string
	board Board
}

// Service answers the device's firmware checks and downloads.
type Service struct {
	releases Releases
	blobs    Blobs
	now      func() time.Time
	log      *slog.Logger

	downloadTimeout time.Duration

	// ponytail: one lock across Latest and its download, so concurrent checks
	// download once; per-board locks if several boards check at once.
	mu      sync.Mutex
	release *Release // seen last, at fetched
	fetched time.Time
	offers  map[offerKey]Offer

	// offeredMu is separate so Open never waits behind a download.
	offeredMu sync.Mutex
	offered   map[reading.FileVersion]bool
}

// NewService returns a service that reads releases from r and keeps verified
// images in b; now is the clock for the release reuse.
func NewService(r Releases, b Blobs, now func() time.Time, log *slog.Logger) *Service {
	return &Service{
		releases: r, blobs: b, now: now, log: log,
		downloadTimeout: downloadTimeout,
		offers:          map[offerKey]Offer{},
		offered:         map[reading.FileVersion]bool{},
	}
}

// Latest returns the newest release's verified firmware for board b, fetching
// and verifying it the first time.
func (s *Service) Latest(ctx context.Context, b Board) (Offer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.release == nil || s.now().Sub(s.fetched) >= releaseReuse {
		r, err := s.releases.Latest(ctx)
		if err != nil {
			if s.release != nil {
				if o, ok := s.offers[offerKey{s.release.Tag, b}]; ok {
					s.log.Warn("firmware upstream unavailable, offering the cached release", "err", err)
					return o, nil
				}
			}
			return Offer{}, fmt.Errorf("latest release: %w", upstream(err))
		}
		s.release, s.fetched = &r, s.now()
	}
	rel := *s.release
	key := offerKey{rel.Tag, b}
	if o, ok := s.offers[key]; ok {
		return o, nil
	}
	o, err := s.verify(ctx, rel, b)
	if err != nil {
		return Offer{}, err
	}
	s.offers[key] = o
	s.offeredMu.Lock()
	s.offered[o.SHA256] = true
	s.offeredMu.Unlock()
	return o, nil
}

// verify finds board b's asset in rel, its hash in SHA256SUMS, and makes sure
// Blobs holds a copy with that hash.
func (s *Service) verify(ctx context.Context, rel Release, b Board) (Offer, error) {
	v, err := ParseVersion(rel.Tag)
	if err != nil {
		return Offer{}, fmt.Errorf("%w: %w", ErrNoFirmware, err)
	}
	name := assetName(v, b)
	asset, ok := findAsset(rel, name)
	if !ok {
		return Offer{}, fmt.Errorf("%w: release %s has no %s", ErrNoFirmware, rel.Tag, name)
	}
	sumsAsset, ok := findAsset(rel, sumsName)
	if !ok {
		return Offer{}, fmt.Errorf("%w: release %s has no %s", ErrNoFirmware, rel.Tag, sumsName)
	}
	sums, err := s.readSums(ctx, sumsAsset)
	if err != nil {
		return Offer{}, err
	}
	want, ok := sums[name]
	if !ok {
		return Offer{}, fmt.Errorf("%w: %s of %s has no %s", ErrNoFirmware, sumsName, rel.Tag, name)
	}
	offer := Offer{Version: v, Board: b, SHA256: want}

	if f, err := s.blobs.Open(want); err == nil {
		defer func() { _ = f.Close() }()
		size, err := f.Seek(0, io.SeekEnd)
		if err != nil {
			return Offer{}, fmt.Errorf("size of cached %s: %w", name, err)
		}
		offer.Size = size
		return offer, nil
	}

	// A device that gives up must not cut the server's download, but a stalled
	// upstream must not hold the lock forever: detached, with its own timeout.
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.downloadTimeout)
	defer cancel()
	body, err := s.releases.Download(dctx, asset)
	if err != nil {
		return Offer{}, fmt.Errorf("download %s: %w", name, upstream(err))
	}
	defer func() { _ = body.Close() }()
	src := &upstreamReader{r: body}
	got, n, err := s.blobs.Put(src)
	if src.err != nil {
		return Offer{}, fmt.Errorf("download %s: %w", name, upstream(src.err))
	}
	if err != nil {
		return Offer{}, fmt.Errorf("store %s: %w", name, err)
	}
	// ponytail: a mismatch is not memoised, so every check downloads again;
	// fine with manual checks, remember failed (tag, board) if checks get automatic.
	if got != want {
		s.log.Error("firmware hash mismatch", "asset", name, "want", want, "got", got)
		if err := s.blobs.Remove(got); err != nil {
			s.log.Error("remove mismatched firmware", "asset", name, "err", err)
		}
		return Offer{}, fmt.Errorf("%w: %s hash mismatch", ErrNoFirmware, name)
	}
	offer.Size = n
	return offer, nil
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

// Open returns the firmware of hash v, if this service has offered it.
func (s *Service) Open(_ context.Context, v reading.FileVersion) (io.ReadSeekCloser, error) {
	s.offeredMu.Lock()
	ok := s.offered[v]
	s.offeredMu.Unlock()
	if !ok {
		return nil, fmt.Errorf("firmware %s: %w", v, ErrNoFirmware)
	}
	f, err := s.blobs.Open(v)
	if err != nil {
		return nil, fmt.Errorf("firmware %s: %w: %w", v, ErrNoFirmware, err)
	}
	return f, nil
}
