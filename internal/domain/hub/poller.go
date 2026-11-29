package hub

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
	"github.com/Crocmagnon/reader-hub/internal/domain/upstream"
)

// cursorOverlap is how far before the cursor each poll starts, so changes the
// source dated just before its latest one are not missed.
const cursorOverlap = 5 * time.Second

// PollerStore is what Poller uses of the store.
type PollerStore interface {
	Documents
	States
	Echoes
	Outbox
	Cursors
}

// PollerTx runs fn in a transaction: if fn fails, nothing it wrote is kept.
type PollerTx func(ctx context.Context, fn func(PollerStore) error) error

// Poller mirrors sources into the store and pushes the reading state back.
type Poller struct {
	tx    PollerTx
	files Files
}

func NewPoller(tx PollerTx, files Files) *Poller {
	return &Poller{tx: tx, files: files}
}

// Cycle polls src for the user's changes, then pushes the queued states. Calls
// to src never happen inside a transaction. It returns the first error, after
// doing everything that did not depend on it.
func (p *Poller) Cycle(ctx context.Context, user reading.UserID, src Source) error {
	var cursor time.Time
	var retry []string
	err := p.tx(ctx, func(tx PollerStore) (err error) {
		cursor, retry, err = tx.Cursor(ctx, user, src.Name())
		return err
	})
	if err != nil {
		return err
	}
	since := cursor
	if !since.IsZero() {
		since = since.Add(-cursorOverlap)
	}
	changes, err := src.Changes(ctx, since)
	if err != nil {
		return fmt.Errorf("changes of %s: %w", src.Name(), err)
	}

	var errs []error
	var failedIDs []string                  // retried by ID next cycle
	failed := map[reading.DocumentID]bool{} // not reconciled: not pushed either
	seen := map[string]bool{}
	latest := cursor
	reconcile := func(c Change) {
		seen[c.ID] = true
		if err := p.reconcile(ctx, user, src, c); err != nil {
			errs = append(errs, fmt.Errorf("%s %s: %w", src.Name(), c.ID, err))
			failedIDs = append(failedIDs, c.ID)
			failed[reading.DocumentIDFor(user, src.Name(), c.ID)] = true
		}
	}
	for _, c := range changes {
		if c.Time.After(latest) {
			latest = c.Time
		}
		reconcile(c)
	}
	for _, id := range retry {
		if !seen[id] {
			reconcile(Change{ID: id})
		}
	}
	// The cursor always moves on: a record that keeps failing is retried by ID,
	// without holding back the window. Written even if ctx ended meanwhile, so
	// the records already reconciled are not fetched again.
	slices.Sort(failedIDs)
	failedIDs = slices.Compact(failedIDs)
	cursorCtx := context.WithoutCancel(ctx)
	err = p.tx(cursorCtx, func(tx PollerStore) error { return tx.PutCursor(cursorCtx, user, src.Name(), latest, failedIDs) })
	if err != nil {
		errs = append(errs, err)
	}

	var entries []OutboundEntry
	err = p.tx(ctx, func(tx PollerStore) (err error) {
		entries, err = tx.PendingOutbound(ctx, user)
		return err
	})
	if err != nil {
		errs = append(errs, err)
		return errs[0]
	}
	for _, e := range entries {
		if failed[e.Doc] {
			continue
		}
		if err := p.push(ctx, user, src, e); err != nil {
			errs = append(errs, fmt.Errorf("push %s: %w", e.Doc, err))
		}
	}
	if len(errs) > 0 {
		return errs[0]
	}
	return nil
}

// reconcile mirrors one change of src into the store.
func (p *Poller) reconcile(ctx context.Context, user reading.UserID, src Source, c Change) error {
	id := reading.DocumentIDFor(user, src.Name(), c.ID)
	if c.Deleted {
		return p.tx(ctx, func(tx PollerStore) error {
			d, found, err := tx.Document(ctx, user, id)
			if err != nil || !found || d.Deleted {
				return err
			}
			d.Deleted = true
			if err := tx.PutDocument(ctx, d); err != nil {
				return err
			}
			return tx.DropOutbound(ctx, user, id)
		})
	}

	it, err := src.Item(ctx, c.ID)
	if errors.Is(err, ErrNotFound) {
		return p.reconcile(ctx, user, src, Change{ID: c.ID, Deleted: true})
	}
	if err != nil || !it.Readable {
		return err
	}
	var known bool
	err = p.tx(ctx, func(tx PollerStore) (err error) {
		_, known, err = tx.Document(ctx, user, id)
		return err
	})
	if err != nil {
		return err
	}
	var file reading.FileVersion
	var size int64
	if !known {
		if file, size, err = p.download(ctx, src, c.ID); err != nil {
			return err
		}
	}

	return p.tx(ctx, func(tx PollerStore) error {
		d, found, err := tx.Document(ctx, user, id)
		if err != nil {
			return err
		}
		if !found {
			if file == "" {
				return fmt.Errorf("document %s appeared without its file", id)
			}
			d = Document{ID: id, User: user, Source: src.Name(), UpstreamID: it.ID, AddedAt: it.Created, File: file, FileSize: size}
		}
		d.Deleted = false // readable again: a deletion seen earlier was spurious or undone
		d.Title, d.Site, d.Lang, d.Description = it.Title, it.Site, it.Lang, it.Description
		d.Authors, d.Labels = it.Authors, it.Labels
		if err := tx.PutDocument(ctx, d); err != nil {
			return err
		}
		if !found { // first sight: nothing to push
			s, e := upstream.FirstSight(it.Raw, d.File, src, src.Name())
			if err := tx.PutState(ctx, user, id, s); err != nil {
				return err
			}
			return tx.PutEcho(ctx, user, id, e)
		}
		return inbound(ctx, tx, user, d, it.Raw, src)
	})
}

// inbound applies a known document's new raw value.
func inbound(ctx context.Context, tx PollerStore, user reading.UserID, d Document, raw upstream.Raw, src Source) error {
	e, err := tx.Echo(ctx, user, d.ID)
	if err != nil {
		return err
	}
	s, err := tx.State(ctx, user, d.ID)
	if err != nil {
		return err
	}
	tokens, err := tx.Tokens(ctx, user, d.ID)
	if err != nil {
		return err
	}
	e, updates := upstream.Inbound(e, raw, s, d.File, src, src.Name())
	if err := tx.PutEcho(ctx, user, d.ID, e); err != nil {
		return err
	}
	applied, status := false, false
	for _, u := range updates {
		var o reading.Outcome
		s, tokens, o = reading.Apply(s, tokens, u)
		applied = applied || o == reading.Applied
		status = status || (o == reading.Applied && u.Kind != reading.SetPosition)
	}
	if !applied {
		return nil
	}
	if err := tx.PutState(ctx, user, d.ID, s); err != nil {
		return err
	}
	if err := tx.PutTokens(ctx, user, d.ID, tokens); err != nil {
		return err
	}
	if d.Deleted || !status {
		return nil // a source never needs its own progress echoed back
	}
	// The source may need normalising: after an unarchive, Readeck must drop its 100 %.
	return tx.QueueOutbound(ctx, user, d.ID)
}

func (p *Poller) download(ctx context.Context, src Source, id string) (reading.FileVersion, int64, error) {
	r, err := src.File(ctx, id)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = r.Close() }()
	return p.files.Put(r)
}

// push sends the current state of e's document to src, if it does not hold it.
func (p *Poller) push(ctx context.Context, user reading.UserID, src Source, e OutboundEntry) error {
	var upstreamID string
	var confirmed, target upstream.Raw
	var needed bool
	err := p.tx(ctx, func(tx PollerStore) error {
		d, found, err := tx.Document(ctx, user, e.Doc)
		if err != nil {
			return err
		}
		if !found || d.Deleted {
			return tx.DropOutbound(ctx, user, e.Doc)
		}
		echo, err := tx.Echo(ctx, user, e.Doc)
		if err != nil {
			return err
		}
		s, err := tx.State(ctx, user, e.Doc)
		if err != nil {
			return err
		}
		var e2 upstream.Echo
		target, e2, needed = upstream.Outbound(echo, s, src)
		if err := tx.PutEcho(ctx, user, e.Doc, e2); err != nil {
			return err
		}
		if !needed {
			return tx.DoneOutbound(ctx, user, e)
		}
		upstreamID, confirmed = d.UpstreamID, echo.Confirmed
		return nil
	})
	if err != nil || !needed {
		return err
	}
	if err := src.Push(ctx, upstreamID, confirmed, target); err != nil {
		return err // the entry and the pending value stay, for the next cycle
	}
	return p.tx(ctx, func(tx PollerStore) error {
		echo, err := tx.Echo(ctx, user, e.Doc)
		if err != nil {
			return err
		}
		if echo.Pending != nil && *echo.Pending == target {
			if err := tx.PutEcho(ctx, user, e.Doc, upstream.Acknowledge(echo)); err != nil {
				return err
			}
		}
		return tx.DoneOutbound(ctx, user, e)
	})
}
