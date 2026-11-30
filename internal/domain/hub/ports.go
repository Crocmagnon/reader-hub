package hub

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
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

// Users holds the users, their libraries and their groups.
type Users interface {
	PutUser(ctx context.Context, user reading.UserID, oidcSubject string) error
	Libraries(ctx context.Context, user reading.UserID) ([]Library, error)
	// PutLibraries replaces the user's libraries.
	PutLibraries(ctx context.Context, user reading.UserID, libs []Library) error
	Groups(ctx context.Context, user reading.UserID) ([]Group, error) // in stored order
	// PutGroups replaces the user's groups.
	PutGroups(ctx context.Context, user reading.UserID, groups []Group) error
	// LibrariesSeeded tells whether the user's configured libraries were seeded once.
	LibrariesSeeded(ctx context.Context, user reading.UserID) (bool, error)
	MarkLibrariesSeeded(ctx context.Context, user reading.UserID) error
}

// Documents holds the documents.
type Documents interface {
	Documents(ctx context.Context, user reading.UserID) ([]Document, error) // deleted included
	Document(ctx context.Context, user reading.UserID, id reading.DocumentID) (Document, bool, error)
	PutDocument(ctx context.Context, d Document) error // d.User owns it
	// FileInUse tells whether a non-deleted document of any user has File v:
	// files are shared between users.
	FileInUse(ctx context.Context, v reading.FileVersion) (bool, error)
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
	// PutDevice stores added on insert only; a zero added is unknown.
	PutDevice(ctx context.Context, user reading.UserID, device reading.DeviceID, name string, client ClientType, tokenHash string, added time.Time) error
	// UserDevices lists the user's devices by Added, then ID.
	UserDevices(ctx context.Context, user reading.UserID) ([]DeviceInfo, error)
	// DeleteDevice deletes the device and its applied updates; ErrNotFound
	// for a missing device or another user's.
	DeleteDevice(ctx context.Context, user reading.UserID, device reading.DeviceID) error
	// TouchDevice records a sync at t; a missing device is not an error (a
	// revoke can race a sync).
	TouchDevice(ctx context.Context, device reading.DeviceID, t time.Time) error
}

// ClientType is the kind of client a device runs.
type ClientType string

const (
	Kobo       ClientType = "kobo"
	CrossPoint ClientType = "crosspoint"
)

func ParseClientType(s string) (ClientType, error) {
	switch c := ClientType(s); c {
	case Kobo, CrossPoint:
		return c, nil
	}
	return "", fmt.Errorf("unknown client type %q", s)
}

// DeviceInfo describes a device. A zero time is unknown.
type DeviceInfo struct {
	ID              reading.DeviceID
	Name            string
	Client          ClientType
	Added, LastSync time.Time
}

// Sessions holds the web sessions, by token hash.
type Sessions interface {
	PutSession(ctx context.Context, tokenHash string, user reading.UserID, expires time.Time) error
	// SessionUser returns ErrNotFound for a missing session or one expired at now.
	SessionUser(ctx context.Context, tokenHash string, now time.Time) (reading.UserID, error)
	// DeleteSession deletes the session; an unknown hash is not an error.
	DeleteSession(ctx context.Context, tokenHash string) error
	DeleteExpiredSessions(ctx context.Context, now time.Time) error
}

// ManageStore is what the web UI's management uses of the store.
type ManageStore interface {
	SyncStore
	Sessions
	PollStatuses
}

// TokenHash is how a device token is stored and looked up: never in clear.
func TokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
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

// Cursors holds the polling position of each source, and the IDs of the
// source records whose processing failed, to retry by ID.
type Cursors interface {
	// Cursor returns the zero time and no IDs when the source was never polled.
	Cursor(ctx context.Context, user reading.UserID, source string) (time.Time, []string, error)
	// PutCursor replaces the position and the retry list.
	PutCursor(ctx context.Context, user reading.UserID, source string, t time.Time, retry []string) error
}

// PollStatus is the outcome of a source's polls. A zero time is never.
type PollStatus struct {
	Source      string
	LastSuccess time.Time
	// ErrorSince is the first failed poll since the last success, zero if the
	// latest poll succeeded; Error is the latest failure's message.
	ErrorSince time.Time
	Error      string
}

// PollStatuses holds the outcome of each source's polls: one row per user and
// source, updated in place.
type PollStatuses interface {
	// PutPollSuccess records a poll that succeeded at t and clears the error.
	PutPollSuccess(ctx context.Context, user reading.UserID, source string, t time.Time) error
	// PutPollError records a poll that failed at t; ErrorSince keeps the first
	// failure since the last success.
	PutPollError(ctx context.Context, user reading.UserID, source string, t time.Time, msg string) error
	// PollStatuses lists the user's sources ever polled, by source.
	PollStatuses(ctx context.Context, user reading.UserID) ([]PollStatus, error)
}

// Spines holds the spine of each file version, kept after its bytes are freed.
type Spines interface {
	// Spine of a version not stored is unknown (no Docs).
	Spine(ctx context.Context, v reading.FileVersion) (reading.Spine, error)
	// PutSpine of a version already stored is a no-op: a version's spine never
	// changes. A spine without documents stores nothing.
	PutSpine(ctx context.Context, sp reading.Spine) error
}

// Files stores document files by content.
type Files interface {
	Put(r io.Reader) (reading.FileVersion, int64, error)
	// Spine returns the reading order of the stored EPUB v.
	Spine(v reading.FileVersion) (reading.Spine, error)
	Open(v reading.FileVersion) (io.ReadSeekCloser, error)
	// Remove deletes the file of version v; a missing file is not an error.
	Remove(v reading.FileVersion) error
}

// Change is a record changed in a source, dated by the source's clock.
type Change struct {
	ID      string
	Time    time.Time
	Deleted bool
}

// Item is a source record. Readable tells whether it can be a document.
type Item struct {
	ID, Title, Site, Lang, Description string
	Authors, Labels                    []string
	// Series is the series name ("" = none); SeriesIndex the position in it (0 = none).
	Series      string
	SeriesIndex float64
	Created     time.Time
	Readable    bool
	Raw         upstream.Raw
	// FileTag changes whenever the source's file may have changed; empty for
	// sources whose files never change.
	FileTag string
}

// Source is a service documents come from, and reading state is pushed back to.
type Source interface {
	upstream.Translator
	Name() string // stored as Document.Source
	// Changes lists the records changed since a time, inclusive; zero means the first import: every record the source mirrors.
	Changes(ctx context.Context, since time.Time) ([]Change, error)
	// Item returns ErrNotFound if the record does not exist.
	Item(ctx context.Context, id string) (Item, error)
	File(ctx context.Context, id string) (io.ReadCloser, error)
	// Push moves the record from confirmed to target.
	Push(ctx context.Context, id string, confirmed, target upstream.Raw) error
}

// Lister is an optional companion of Source, for sources whose change listing
// does not report deletions: the poller compares its documents with IDs.
type Lister interface {
	// IDs lists every record the source still holds.
	IDs(ctx context.Context) ([]string, error)
}

// URLSaver saves links to the user's Readeck.
type URLSaver interface {
	// SaveURL returns ErrNotConfigured when the user has no Readeck, an error
	// wrapping ErrRejected when Readeck refuses the link for good, and any
	// other error when it may succeed later.
	SaveURL(ctx context.Context, user reading.UserID, url string) error
}
