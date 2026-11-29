// Package hub holds the catalog of documents, the libraries and the device sync service.
package hub

import (
	"errors"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// ErrNotFound is returned when a record does not exist, or not for this user.
var ErrNotFound = errors.New("not found")

// Document is a document of a user, from one source.
type Document struct {
	ID                             reading.DocumentID
	User                           reading.UserID
	Source                         string
	UpstreamID                     string
	Title, Site, Lang, Description string
	Authors, Labels                []string
	AddedAt                        time.Time
	File                           reading.FileVersion // current file version
	FileSize                       int64
	// Deleted: gone from its source. Its state is kept, it leaves every library.
	Deleted bool
}
