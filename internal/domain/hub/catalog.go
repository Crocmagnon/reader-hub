// Package hub holds the catalog of documents, the libraries and the device sync service.
package hub

import (
	"errors"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// ErrNotFound is returned when a record does not exist, or not for this user.
var ErrNotFound = errors.New("not found")

// ErrNotConfigured is returned for a service the user has not configured.
var ErrNotConfigured = errors.New("not configured")

// ErrRejected is returned when a service refuses a request for good: sending
// it again would fail the same way.
var ErrRejected = errors.New("rejected")

// Document is a document of a user, from one source.
type Document struct {
	ID                             reading.DocumentID
	User                           reading.UserID
	Source                         string
	UpstreamID                     string
	Title, Site, Lang, Description string
	Authors, Labels                []string
	// Series is the series name ("" = none); SeriesIndex the position in it (0 = none).
	Series      string
	SeriesIndex float64
	AddedAt     time.Time
	File        reading.FileVersion // current file version
	FileSize    int64
	// FileTag is the source's marker of the file it was downloaded from; empty
	// for sources whose files never change.
	FileTag string
	// Deleted: gone from its source. Its state is kept, it leaves every library.
	Deleted bool
}
