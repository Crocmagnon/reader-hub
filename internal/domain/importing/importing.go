// Package importing turns Adobe-protected books into DRM-free ones and uploads them to a shelf.
package importing

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// Kind is the type of file a user hands in. The zero value is invalid.
type Kind int

const (
	ACSM Kind = iota + 1
	EPUB
	PDF
)

var (
	// ErrUnsupported is returned for a file that is not an ACSM, EPUB or PDF.
	ErrUnsupported = errors.New("unsupported file type")
	// ErrNotFound is returned when a pending import does not exist, or not for this user.
	ErrNotFound = errors.New("not found")
	// ErrUploaded is returned when the book reached the shelf but its pending import
	// could not be removed: retrying would upload it twice.
	ErrUploaded = errors.New("book uploaded, do not retry")
)

// KindOf classifies a file by its extension.
func KindOf(filename string) (Kind, error) {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".acsm":
		return ACSM, nil
	case ".epub":
		return EPUB, nil
	case ".pdf":
		return PDF, nil
	}
	return 0, ErrUnsupported
}

// LibraryID identifies a shelf library.
type LibraryID int64

// Library is a destination for uploaded books.
type Library struct {
	ID   LibraryID
	Name string
}

// PendingID identifies a pending import.
type PendingID string

// Pending is an import that could not complete and awaits the user.
type Pending struct {
	ID      PendingID
	Name    string
	Library LibraryID
	// File is the base name of the protected file, relative to the directory Store.Get returns.
	File    string
	Err     string
	Created time.Time
}

// DRM removes Adobe DRM.
type DRM interface {
	// Fulfill downloads the book an ACSM describes into outDir and returns its path.
	Fulfill(ctx context.Context, acsm, outDir string) (book string, err error)
	// Strip writes a DRM-free copy to out. stripped false: in has no Adobe DRM, out not written.
	Strip(ctx context.Context, in, out string) (stripped bool, err error)
}

// Shelf is where finished books go.
type Shelf interface {
	Libraries(ctx context.Context, user reading.UserID) ([]Library, error)
	Upload(ctx context.Context, user reading.UserID, lib LibraryID, name, path string) error
}

// Store keeps pending imports on disk.
type Store interface {
	// Create makes a fresh directory for an import and returns it with its id.
	Create(user reading.UserID) (PendingID, string, error)
	// Save writes the metadata.
	Save(user reading.UserID, p Pending) error
	// List returns only saved imports, newest first.
	List(user reading.UserID) ([]Pending, error)
	// Get returns the import and its directory, or ErrNotFound.
	Get(user reading.UserID, id PendingID) (Pending, string, error)
	// Delete returns ErrNotFound if there is no such import.
	Delete(user reading.UserID, id PendingID) error
}
