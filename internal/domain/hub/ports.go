package hub

import (
	"context"
	"io"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
	"github.com/Crocmagnon/reader-hub/internal/domain/upstream"
)

// OutboundEntry is a document whose state must be pushed to its source. Seq
// changes each time the document is queued again.
type OutboundEntry struct {
	Doc reading.DocumentID
	Seq int64
}

// The ports below are small roles; each consumer composes the ones it uses.
// Methods taking a user only see that user's documents and devices, and what
// belongs to them; a document of another user is reported like a missing one.

// Users holds the users and their libraries.
type Users interface {
	PutUser(ctx context.Context, user reading.UserID, oidcSubject string) error
	Libraries(ctx context.Context, user reading.UserID) ([]Library, error)
	// PutLibraries replaces the user's libraries.
	PutLibraries(ctx context.Context, user reading.UserID, libs []Library) error
}

// Documents holds the documents.
type Documents interface {
	Documents(ctx context.Context, user reading.UserID) ([]Document, error) // deleted included
	Document(ctx context.Context, user reading.UserID, id reading.DocumentID) (Document, bool, error)
	PutDocument(ctx context.Context, d Document) error // d.User owns it
}

// States holds the reading state and cycle tokens of documents.
type States interface {
	// State returns ErrNotFound if the document has no state.
	State(ctx context.Context, user reading.UserID, doc reading.DocumentID) (reading.State, error)
	PutState(ctx context.Context, user reading.UserID, doc reading.DocumentID, s reading.State) error
	// Tokens returns an empty map when the document has none.
	Tokens(ctx context.Context, user reading.UserID, doc reading.DocumentID) (reading.Tokens, error)
	PutTokens(ctx context.Context, user reading.UserID, doc reading.DocumentID, t reading.Tokens) error
}

// Devices holds the devices and the updates they have applied.
type Devices interface {
	UpdateApplied(ctx context.Context, device reading.DeviceID, id reading.UpdateID) (bool, error)
	// MarkUpdateApplied is idempotent: marking an applied update again is not an error.
	MarkUpdateApplied(ctx context.Context, device reading.DeviceID, id reading.UpdateID) error
	// DeviceUser returns ErrNotFound for an unknown token.
	DeviceUser(ctx context.Context, tokenHash string) (reading.UserID, reading.DeviceID, error)
	PutDevice(ctx context.Context, user reading.UserID, device reading.DeviceID, name, clientType, tokenHash string) error
}

// Echoes holds what was last confirmed by the source of a document.
type Echoes interface {
	// Echo returns ErrNotFound if the document has no echo.
	Echo(ctx context.Context, user reading.UserID, doc reading.DocumentID) (upstream.Echo, error)
	PutEcho(ctx context.Context, user reading.UserID, doc reading.DocumentID, e upstream.Echo) error
}

// Outbox holds the documents whose state must be pushed to their source.
type Outbox interface {
	// QueueOutbound queues doc, once, with a new Seq.
	QueueOutbound(ctx context.Context, user reading.UserID, doc reading.DocumentID) error
	// PendingOutbound lists the queued entries without removing them.
	PendingOutbound(ctx context.Context, user reading.UserID) ([]OutboundEntry, error)
	// DoneOutbound removes the entry only if its Seq is unchanged, so a document
	// queued again during a push stays queued.
	DoneOutbound(ctx context.Context, user reading.UserID, e OutboundEntry) error
	DropOutbound(ctx context.Context, user reading.UserID, doc reading.DocumentID) error
}

// Cursors holds the polling position of each source.
type Cursors interface {
	// Cursor returns the zero time when the source was never polled.
	Cursor(ctx context.Context, user reading.UserID, source string) (time.Time, error)
	PutCursor(ctx context.Context, user reading.UserID, source string, t time.Time) error
}

// Files stores document files by content.
type Files interface {
	Put(r io.Reader) (reading.FileVersion, int64, error)
	Open(v reading.FileVersion) (io.ReadSeekCloser, error)
}
