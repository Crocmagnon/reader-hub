// Package files stores document files by content, named after their sha256.
package files

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// staleTemp is the age past which Prune takes a temporary file for abandoned;
// no Put lasts that long.
const staleTemp = 24 * time.Hour

const tempPrefix = ".tmp-"

// Store keeps files in one directory, as <dir>/<sha256>.
type Store struct{ dir string }

var _ hub.Files = (*Store)(nil)

func New(dir string) *Store { return &Store{dir: dir} }

// Put writes r to a temporary file while hashing it, then renames it to its hash.
func (s *Store) Put(r io.Reader) (reading.FileVersion, int64, error) {
	if err := os.MkdirAll(s.dir, 0o750); err != nil {
		return "", 0, err
	}
	f, err := os.CreateTemp(s.dir, tempPrefix+"*")
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = os.Remove(f.Name()) }() // fails harmlessly once renamed
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), r)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", 0, fmt.Errorf("write file: %w", err)
	}
	v := hex.EncodeToString(h.Sum(nil))
	if err := os.Rename(f.Name(), filepath.Join(s.dir, v)); err != nil {
		return "", 0, err
	}
	return reading.FileVersion(v), n, nil
}

// path returns where the file of version v lives, or hub.ErrNotFound for a
// version that is not a hash.
func (s *Store) path(v reading.FileVersion) (string, error) {
	if b, err := hex.DecodeString(string(v)); err != nil || len(b) != sha256.Size {
		return "", fmt.Errorf("file version %q: %w", v, hub.ErrNotFound)
	}
	return filepath.Join(s.dir, string(v)), nil
}

// Open returns the file of version v, or hub.ErrNotFound.
func (s *Store) Open(v reading.FileVersion) (io.ReadSeekCloser, error) {
	p, err := s.path(v)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("file version %s: %w", v, hub.ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	return f, nil
}

// Remove deletes the file of version v; a missing file is not an error.
func (s *Store) Remove(v reading.FileVersion) error {
	p, err := s.path(v)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Prune deletes every file but offered and previous, and returns those deleted.
// With previous empty, it keeps the most recent other file: Prune dates offered
// to now, so that file times follow the offers and not the downloads. It also
// deletes the temporary files an interrupted Put left behind.
func (s *Store) Prune(offered, previous reading.FileVersion) ([]reading.FileVersion, error) {
	p, err := s.path(offered)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if err := os.Chtimes(p, now, now); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	var errs []error
	var stored []fs.FileInfo
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if strings.HasPrefix(e.Name(), tempPrefix) {
			if time.Since(info.ModTime()) > staleTemp {
				errs = append(errs, os.Remove(filepath.Join(s.dir, e.Name())))
			}
			continue
		}
		if _, err := s.path(reading.FileVersion(e.Name())); err == nil && e.Name() != string(offered) && e.Name() != string(previous) {
			stored = append(stored, info)
		}
	}
	if previous == "" && len(stored) > 0 {
		slices.SortFunc(stored, func(a, b fs.FileInfo) int { return b.ModTime().Compare(a.ModTime()) })
		stored = stored[1:]
	}
	var removed []reading.FileVersion
	for _, info := range stored {
		v := reading.FileVersion(info.Name())
		if err := s.Remove(v); err != nil {
			errs = append(errs, err)
			continue
		}
		removed = append(removed, v)
	}
	return removed, errors.Join(errs...)
}
