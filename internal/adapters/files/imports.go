package files

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/importing"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const pendingFile = "pending.json"

var idPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Imports keeps pending imports as <root>/<user>/<id>/, with the metadata in pending.json.
type Imports struct{ root string }

var _ importing.Store = (*Imports)(nil)

func NewImports(root string) *Imports { return &Imports{root: root} }

// pendingJSON is Pending minus its ID, which is the directory name.
type pendingJSON struct {
	Name    string              `json:"name"`
	Library importing.LibraryID `json:"library"`
	File    string              `json:"file"`
	Err     string              `json:"err"`
	Created time.Time           `json:"created"`
}

// userDir rejects a user that is not a plain path segment.
func (s *Imports) userDir(user reading.UserID) (string, error) {
	u := string(user)
	if u == "" || u == "." || u == ".." || strings.ContainsAny(u, "/\\\x00") {
		return "", fmt.Errorf("invalid user %q", u)
	}
	return filepath.Join(s.root, u), nil
}

func (s *Imports) importDir(user reading.UserID, id importing.PendingID) (string, error) {
	if !idPattern.MatchString(string(id)) {
		return "", importing.ErrNotFound
	}
	ud, err := s.userDir(user)
	if err != nil {
		return "", importing.ErrNotFound
	}
	return filepath.Join(ud, string(id)), nil
}

func (s *Imports) Create(user reading.UserID) (importing.PendingID, string, error) {
	ud, err := s.userDir(user)
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(ud, 0o700); err != nil {
		return "", "", err
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	id := importing.PendingID(hex.EncodeToString(b))
	dir := filepath.Join(ud, string(id))
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", "", err
	}
	return id, dir, nil
}

// Save writes pending.json atomically. It refuses an import whose directory is gone.
func (s *Imports) Save(user reading.UserID, p importing.Pending) error {
	dir, err := s.importDir(user, p.ID)
	if err != nil {
		return err
	}
	data, err := json.Marshal(pendingJSON{p.Name, p.Library, p.File, p.Err, p.Created})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if errors.Is(err, fs.ErrNotExist) {
		return importing.ErrNotFound
	}
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// CreateTemp makes 0600 files.
	if err := os.Rename(tmp.Name(), filepath.Join(dir, pendingFile)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return importing.ErrNotFound
		}
		return err
	}
	return nil
}

func readPending(dir string, id importing.PendingID) (importing.Pending, error) {
	data, err := os.ReadFile(filepath.Join(dir, pendingFile))
	if err != nil {
		return importing.Pending{}, err
	}
	var j pendingJSON
	if err := json.Unmarshal(data, &j); err != nil {
		return importing.Pending{}, err
	}
	return importing.Pending{ID: id, Name: j.Name, Library: j.Library, File: j.File, Err: j.Err, Created: j.Created}, nil
}

// List skips directories whose pending.json is missing or unreadable.
func (s *Imports) List(user reading.UserID) ([]importing.Pending, error) {
	ud, err := s.userDir(user)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(ud)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []importing.Pending
	for _, e := range entries {
		if !e.IsDir() || !idPattern.MatchString(e.Name()) {
			continue
		}
		id := importing.PendingID(e.Name())
		if p, err := readPending(filepath.Join(ud, e.Name()), id); err == nil {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b importing.Pending) int { return b.Created.Compare(a.Created) })
	return out, nil
}

func (s *Imports) Get(user reading.UserID, id importing.PendingID) (importing.Pending, string, error) {
	dir, err := s.importDir(user, id)
	if err != nil {
		return importing.Pending{}, "", err
	}
	p, err := readPending(dir, id)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return importing.Pending{}, "", importing.ErrNotFound
		}
		return importing.Pending{}, "", err
	}
	return p, dir, nil
}

func (s *Imports) Delete(user reading.UserID, id importing.PendingID) error {
	dir, err := s.importDir(user, id)
	if err != nil {
		return err
	}
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return importing.ErrNotFound
	}
	return os.RemoveAll(dir)
}
