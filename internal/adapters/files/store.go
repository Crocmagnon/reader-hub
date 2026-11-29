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

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// Store keeps files in one directory, as <dir>/<sha256>.
type Store struct{ dir string }

var _ hub.Files = (*Store)(nil)

func New(dir string) *Store { return &Store{dir: dir} }

// Put writes r to a temporary file while hashing it, then renames it to its hash.
func (s *Store) Put(r io.Reader) (reading.FileVersion, int64, error) {
	if err := os.MkdirAll(s.dir, 0o750); err != nil {
		return "", 0, err
	}
	f, err := os.CreateTemp(s.dir, ".tmp-*")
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

// Open returns the file of version v, or hub.ErrNotFound.
func (s *Store) Open(v reading.FileVersion) (io.ReadSeekCloser, error) {
	if b, err := hex.DecodeString(string(v)); err != nil || len(b) != sha256.Size {
		return nil, fmt.Errorf("file version %q: %w", v, hub.ErrNotFound)
	}
	f, err := os.Open(filepath.Join(s.dir, string(v)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("file version %s: %w", v, hub.ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	return f, nil
}
