package hub

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
	"github.com/Crocmagnon/reader-hub/internal/domain/upstream"
)

// cursorOverlap is how far before the cursor each poll starts, so changes the
// source dated just before its latest one are not missed.
const cursorOverlap = 5 * time.Second

// A full comparison refuses to delete more than massDeleteMin documents that
// are not read when they are also more than massDeleteShare of the source's
// live documents that are not read: an empty or partial ID list looks like that.
const (
	massDeleteMin   = 10
	massDeleteShare = 0.2
)

// PollerStore is what Poller uses of the store.
type PollerStore interface {
	Documents
	States
	Echoes
	Outbox
	Cursors
	Spines
	PollStatuses
}

// PollerTx runs fn in a transaction: if fn fails, nothing it wrote is kept.
type PollerTx func(ctx context.Context, fn func(PollerStore) error) error

// MaxPollErrorLen is the length, in runes, a poll error is cut to when recorded.
const MaxPollErrorLen = 150

// Poller mirrors sources into the store and pushes the reading state back.
type Poller struct {
	tx    PollerTx
	files Files
	now   func() time.Time
	// ConfirmDeletions lets a full comparison delete past the mass-deletion guard.
	ConfirmDeletions bool
}

func NewPoller(tx PollerTx, files Files) *Poller {
	return &Poller{tx: tx, files: files, now: time.Now}
}

// Cycle polls src for the user's changes, then pushes the queued states. Calls
// to src never happen inside a transaction. It returns the first error, after
// doing everything that did not depend on it, and records the outcome.
func (p *Poller) Cycle(ctx context.Context, user reading.UserID, src Source) error {
	err := p.cycle(ctx, user, src)
	return cmp.Or(err, p.record(ctx, user, src.Name(), err))
}

// Fail records err as the outcome of a cycle of the user's source that could
// not start, such as one whose token cannot be read, and returns it joined
// with any failure to record it.
func (p *Poller) Fail(ctx context.Context, user reading.UserID, source string, err error) error {
	return errors.Join(err, p.record(ctx, user, source, err))
}

// record writes the outcome of a cycle: err, or a success if nil. One row is
// rewritten per source and cycle, even when nothing changed: the price of
// showing the last poll in the web UI.
func (p *Poller) record(ctx context.Context, user reading.UserID, source string, err error) error {
	ctx, now := context.WithoutCancel(ctx), p.now()
	return p.tx(ctx, func(tx PollerStore) error {
		if err != nil {
			return tx.PutPollError(ctx, user, source, now, truncate(err.Error(), MaxPollErrorLen))
		}
		return tx.PutPollSuccess(ctx, user, source, now)
	})
}

// truncate cuts s to n runes, the last one an ellipsis.
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func (p *Poller) cycle(ctx context.Context, user reading.UserID, src Source) error {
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
	// ponytail: every change goes through reconcile, a read transaction each even
	// when nothing changed (BookOrbit lists its whole catalogue every cycle, ~81
	// books on srv-1); it writes only what changed. Skip unchanged records before
	// any transaction once a source holds a few thousand of them.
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
	if !latest.Equal(cursor) || !slices.Equal(failedIDs, retry) {
		err = p.tx(cursorCtx, func(tx PollerStore) error { return tx.PutCursor(cursorCtx, user, src.Name(), latest, failedIDs) })
		if err != nil {
			errs = append(errs, err)
		}
	}
	if l, ok := src.(Lister); ok {
		if err := p.compare(ctx, user, src, l); err != nil {
			errs = append(errs, err)
		}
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
		return p.softDelete(ctx, user, id)
	}

	it, err := src.Item(ctx, c.ID)
	if errors.Is(err, ErrNotFound) {
		return p.softDelete(ctx, user, id)
	}
	if err != nil || !it.Readable {
		return err
	}
	var known Document
	var found bool
	err = p.tx(ctx, func(tx PollerStore) (err error) {
		known, found, err = tx.Document(ctx, user, id)
		return err
	})
	if err != nil {
		return err
	}
	var file reading.FileVersion
	var size int64
	var sp reading.Spine
	// Only a deleted document or a new version needs to know: no open per known document and cycle.
	oldStored := found && (known.Deleted || it.FileTag != known.FileTag) && p.stored(known.File)
	if !found || known.Deleted && !oldStored || it.FileTag != known.FileTag {
		if file, size, err = p.download(ctx, src, c.ID); err != nil {
			return err
		}
		sp = p.spine(ctx, file)
	}

	var release reading.FileVersion // freed after commit: a discarded download or a replaced version
	err = p.tx(ctx, func(tx PollerStore) error {
		d, found, err := tx.Document(ctx, user, id)
		if err != nil {
			return err
		}
		if !found {
			if file == "" {
				return fmt.Errorf("document %s appeared without its file", id)
			}
			d = Document{ID: id, User: user, Source: src.Name(), UpstreamID: it.ID, AddedAt: it.Created}
		}
		if file != "" && file != d.File { // new, restored after its file was freed, or a new version
			old, err := tx.Spine(ctx, d.File)
			if err != nil {
				return err
			}
			if oldStored && old.SameContent(sp) {
				release = file // only the bytes outside the spine changed: devices keep the old version
			} else {
				if err := tx.PutSpine(ctx, sp); err != nil {
					return err
				}
				if found {
					if err := moveState(ctx, tx, d, sp); err != nil {
						return err
					}
				}
				release, d.File, d.FileSize = d.File, file, size
			}
		} else if file != "" { // restored with the same bytes: a legacy version gets its spine
			if err := tx.PutSpine(ctx, sp); err != nil {
				return err
			}
		}
		d.FileTag = it.FileTag
		d.Deleted = false // readable again: a deletion seen earlier was spurious or undone
		d.Title, d.Site, d.Lang, d.Description = it.Title, it.Site, it.Lang, it.Description
		d.Authors, d.Labels = it.Authors, it.Labels
		d.Series, d.SeriesIndex = it.Series, it.SeriesIndex
		// Rewriting an unchanged document is free: the store's upsert writes nothing for it.
		if err := tx.PutDocument(ctx, d); err != nil {
			return err
		}
		if !found { // first sight: nothing to push
			s, e := upstream.FirstSight(it.Raw, sp, src, src.Name())
			if err := tx.PutState(ctx, user, id, s); err != nil {
				return err
			}
			return tx.PutEcho(ctx, user, id, e)
		}
		return inbound(ctx, tx, user, d, it.Raw, src)
	})
	if err != nil || release == "" {
		return err
	}
	return p.release(ctx, release)
}

// moveState moves d's state into the file version of sp, through the stored
// spine of its position's version; it is not a write.
func moveState(ctx context.Context, tx PollerStore, d Document, sp reading.Spine) error {
	s, err := tx.State(ctx, d.User, d.ID)
	if err != nil {
		return err
	}
	from, err := tx.Spine(ctx, s.Position().File())
	if err != nil {
		return err
	}
	return tx.PutState(ctx, d.User, d.ID, s.MovedTo(reading.Translate(s.Position(), from, sp)))
}

// spine reads the spine of the stored file v. One that cannot be read is
// unknown: percentages then follow the article rule.
func (p *Poller) spine(ctx context.Context, v reading.FileVersion) reading.Spine {
	sp, err := p.files.Spine(v)
	if err != nil {
		slog.WarnContext(ctx, "unreadable spine, percentages follow the article rule", "file", v, "err", err)
		return reading.Spine{File: v}
	}
	return sp
}

// stored tells whether the file of version v is still there.
func (p *Poller) stored(v reading.FileVersion) bool {
	f, err := p.files.Open(v)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

// release removes the file of v once no live document of any user uses it.
func (p *Poller) release(ctx context.Context, v reading.FileVersion) error {
	var used bool
	err := p.tx(ctx, func(tx PollerStore) (err error) {
		used, err = tx.FileInUse(ctx, v)
		return err
	})
	if err != nil || used {
		return err
	}
	// ponytail: a live document taking the same bytes between the commit and
	// this Remove loses its file until it is deleted and restored. It needs two
	// poll processes at once, which the single sequential poller never runs, unless `poll` is run by hand
	// without stopping the timer.
	// A failed Remove orphans the file (disk only, nothing lost).
	return p.files.Remove(v)
}

// softDelete marks a document deleted, drops its queued push and frees its
// file once no live document of any user uses it.
func (p *Poller) softDelete(ctx context.Context, user reading.UserID, id reading.DocumentID) error {
	var deleted reading.FileVersion
	err := p.tx(ctx, func(tx PollerStore) error {
		d, found, err := tx.Document(ctx, user, id)
		if err != nil || !found || d.Deleted {
			return err
		}
		d.Deleted = true
		if err := tx.PutDocument(ctx, d); err != nil {
			return err
		}
		deleted = d.File
		return tx.DropOutbound(ctx, user, id)
	})
	if err != nil || deleted == "" {
		return err
	}
	return p.release(ctx, deleted)
}

// compare soft-deletes the user's documents of src that src no longer holds,
// unless too many of them are not read and ConfirmDeletions is off.
func (p *Poller) compare(ctx context.Context, user reading.UserID, src Source, l Lister) error {
	ids, err := l.IDs(ctx)
	if err != nil {
		return fmt.Errorf("ids of %s: %w", src.Name(), err)
	}
	held := make(map[string]bool, len(ids))
	for _, id := range ids {
		held[id] = true
	}
	var missing []reading.DocumentID
	var notRead, missingNotRead int
	err = p.tx(ctx, func(tx PollerStore) error {
		docs, err := tx.Documents(ctx, user)
		if err != nil {
			return err
		}
		for _, d := range docs {
			if d.Deleted || d.Source != src.Name() {
				continue
			}
			s, err := tx.State(ctx, user, d.ID)
			if err != nil {
				return err
			}
			read := s.Status() == reading.Read
			if !read {
				notRead++
			}
			if !held[d.UpstreamID] {
				missing = append(missing, d.ID)
				if !read {
					missingNotRead++
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !p.ConfirmDeletions && missingNotRead > massDeleteMin && float64(missingNotRead) > massDeleteShare*float64(notRead) {
		return fmt.Errorf("refusing to delete %d of %d unread %s documents; run poll --confirm-deletions if this is expected",
			missingNotRead, notRead, src.Name())
	}
	var errs []error
	for _, id := range missing {
		if err := p.softDelete(ctx, user, id); err != nil {
			errs = append(errs, fmt.Errorf("delete %s: %w", id, err))
		}
	}
	return errors.Join(errs...)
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
	sp, err := tx.Spine(ctx, d.File)
	if err != nil {
		return err
	}
	e2, u, ok := upstream.Inbound(e, raw, s, sp, src, src.Name())
	if !e2.Equal(e) {
		if err := tx.PutEcho(ctx, user, d.ID, e2); err != nil {
			return err
		}
	}
	if !ok {
		return nil
	}
	s, tokens, o := reading.Apply(s, tokens, u)
	if o != reading.Applied {
		return nil
	}
	if err := tx.PutState(ctx, user, d.ID, s); err != nil {
		return err
	}
	if err := tx.PutTokens(ctx, user, d.ID, tokens); err != nil {
		return err
	}
	if d.Deleted || u.Kind == reading.SetPosition {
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
		if found && d.Source != src.Name() {
			return nil // another source's cycle pushes it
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
		// The position may name another version than d.File (one applied as is): its
		// percentage comes from its own version's spine.
		sp, err := tx.Spine(ctx, s.Position().File())
		if err != nil {
			return err
		}
		var e2 upstream.Echo
		target, e2, needed = upstream.Outbound(echo, s, sp, src)
		if !e2.Equal(echo) { // a push the source keeps refusing leaves the same pending value
			if err := tx.PutEcho(ctx, user, e.Doc, e2); err != nil {
				return err
			}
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
