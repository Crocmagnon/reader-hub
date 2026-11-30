package hub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"slices"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// DeviceUpdate is a reading.Update queued by a device, for one document. Its
// Writer is ignored: it is always the device that sends it.
type DeviceUpdate struct {
	DocumentID reading.DocumentID
	reading.Update
}

// SyncRequest is a device's queue, and the file version it holds per document.
type SyncRequest struct {
	Updates []DeviceUpdate
	// Held is not used yet: positions in the held version come later.
	Held  map[reading.DocumentID]reading.FileVersion
	Saves []SaveRequest
}

// SaveRequest asks to save a link to the user's Readeck. ID is the device's,
// to acknowledge it.
type SaveRequest struct{ ID, URL string }

// SaveResult acknowledges a handled SaveRequest. Error is empty when the link
// was saved, and otherwise tells the reader why not, in French.
type SaveResult struct{ ID, Error string }

// Manifest is everything a device must hold.
type Manifest struct {
	Libraries []Library
	Groups    []Group                    // the groups at least one of Libraries belongs to, in stored order
	Documents []ManifestDoc              // members of at least one library
	Tokens    map[reading.CycleToken]int // the tokens cited in the request that are mapped
	Saves     []SaveResult               // the handled saves; one left out is retried
	Count     int                        // len(Documents)
	Complete  bool
}

type ManifestDoc struct {
	Doc   Document
	State reading.State
	Ranks map[LibraryID]int
}

// SyncStore is what SyncService uses of the store.
type SyncStore interface {
	Documents
	States
	Devices
	Outbox
	Users
	Spines
}

// SyncTx runs fn in a transaction: if fn fails, nothing it wrote is kept.
type SyncTx func(ctx context.Context, fn func(SyncStore) error) error

type SyncService struct {
	tx    SyncTx
	files Files
	saver URLSaver
	now   func() time.Time
}

func NewSyncService(tx SyncTx, files Files, saver URLSaver) *SyncService {
	return &SyncService{tx: tx, files: files, saver: saver, now: time.Now}
}

// Sync applies the device's updates in order, saves its links, then returns
// the user's manifest.
func (s *SyncService) Sync(ctx context.Context, user reading.UserID, device reading.DeviceID, req SyncRequest) (Manifest, error) {
	tokens := map[reading.CycleToken]int{}
	for _, du := range req.Updates {
		if du.ID == "" { // cannot be deduplicated: never applied
			continue
		}
		err := s.tx(ctx, func(tx SyncStore) error {
			t, err := applyUpdate(ctx, tx, user, device, du)
			if err != nil {
				return err
			}
			for _, cited := range []reading.CycleToken{du.Cycle.Token, du.NewCycleToken} {
				if n, ok := t[cited]; ok && cited != "" {
					tokens[cited] = n
				}
			}
			return nil
		})
		if err != nil {
			return Manifest{}, fmt.Errorf("update %s: %w", du.ID, err)
		}
	}
	saves := s.save(ctx, user, req.Saves)
	var m Manifest
	err := s.tx(ctx, func(tx SyncStore) (err error) {
		if err := tx.TouchDevice(ctx, device, s.now()); err != nil {
			return err
		}
		m, err = buildManifest(ctx, tx, user)
		return err
	})
	m.Tokens, m.Saves = tokens, saves
	return m, err
}

// save saves each link and returns the results of those handled. The first
// transient failure stops it: that link and the next ones are left out, for
// the device to send them again, and a stuck Readeck delays a sync once only.
// ponytail: a reply lost after Readeck accepted a link makes the retry save
// it twice; a duplicate bookmark is acceptable.
func (s *SyncService) save(ctx context.Context, user reading.UserID, reqs []SaveRequest) []SaveResult {
	if s.saver == nil {
		return nil
	}
	var out []SaveResult
	seen := map[string]bool{}
	for _, r := range reqs {
		if r.ID == "" || seen[r.ID] { // cannot be acknowledged, or already handled
			continue
		}
		seen[r.ID] = true
		res := SaveResult{ID: r.ID}
		if u, err := url.Parse(r.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			res.Error = "Lien non pris en charge"
		} else if err := s.saver.SaveURL(ctx, user, r.URL); errors.Is(err, ErrNotConfigured) {
			res.Error = "Readeck n'est pas configuré"
		} else if errors.Is(err, ErrRejected) {
			slog.WarnContext(ctx, "link rejected", "user", user, "err", err)
			res.Error = "Readeck a refusé le lien"
		} else if err != nil {
			slog.WarnContext(ctx, "link not saved, the device will retry", "user", user, "err", err)
			break
		}
		out = append(out, res)
	}
	return out
}

// applyUpdate applies du once per device, and returns the document's tokens.
func applyUpdate(ctx context.Context, tx SyncStore, user reading.UserID, device reading.DeviceID, du DeviceUpdate) (reading.Tokens, error) {
	done, err := tx.UpdateApplied(ctx, device, du.ID)
	if err != nil {
		return nil, err
	}
	doc, found, err := tx.Document(ctx, user, du.DocumentID)
	if err != nil {
		return nil, err
	}
	if !found { // unknown, or another user's: ignored, but never retried
		if done {
			return nil, nil
		}
		return nil, tx.MarkUpdateApplied(ctx, device, du.ID)
	}
	tokens, err := tx.Tokens(ctx, user, doc.ID)
	if err != nil || done {
		return tokens, err
	}
	state, err := tx.State(ctx, user, doc.ID)
	if err != nil {
		return nil, err
	}
	u := du.Update
	u.Writer = reading.Writer{Kind: reading.Device, ID: string(device)} // never the client's word
	if u.Kind == reading.SetPosition && u.Position.File() != doc.File {
		if u.Position, err = translated(ctx, tx, u.Position, doc.File); err != nil {
			return nil, err
		}
	}
	state, tokens, outcome := reading.Apply(state, tokens, u)
	if outcome == reading.Applied || outcome == reading.Absorbed {
		if err := tx.PutTokens(ctx, user, doc.ID, tokens); err != nil {
			return nil, err
		}
	}
	if outcome == reading.Applied {
		if err := tx.PutState(ctx, user, doc.ID, state); err != nil {
			return nil, err
		}
		if !doc.Deleted {
			if err := tx.QueueOutbound(ctx, user, doc.ID); err != nil {
				return nil, err
			}
		}
	}
	return tokens, tx.MarkUpdateApplied(ctx, device, du.ID)
}

// translated moves pos into version to when the spines of both versions are
// stored, and leaves it as is otherwise.
func translated(ctx context.Context, tx Spines, pos reading.Position, to reading.FileVersion) (reading.Position, error) {
	from, err := tx.Spine(ctx, pos.File())
	if err != nil || len(from.Docs) == 0 {
		return pos, err
	}
	sp, err := tx.Spine(ctx, to)
	if err != nil || len(sp.Docs) == 0 {
		return pos, err
	}
	return reading.Translate(pos, from, sp), nil
}

// liveDocuments returns the user's documents still in their source, and their states.
func liveDocuments(ctx context.Context, tx SyncStore, user reading.UserID) ([]Document, map[reading.DocumentID]reading.State, error) {
	all, err := tx.Documents(ctx, user)
	if err != nil {
		return nil, nil, err
	}
	var docs []Document
	states := map[reading.DocumentID]reading.State{}
	for _, d := range all {
		if d.Deleted {
			continue
		}
		st, err := tx.State(ctx, user, d.ID)
		if err != nil {
			return nil, nil, fmt.Errorf("state of %s: %w", d.ID, err)
		}
		docs = append(docs, d)
		states[d.ID] = st
	}
	return docs, states, nil
}

func buildManifest(ctx context.Context, tx SyncStore, user reading.UserID) (Manifest, error) {
	libs, err := tx.Libraries(ctx, user)
	if err != nil {
		return Manifest{}, err
	}
	groups, err := tx.Groups(ctx, user)
	if err != nil {
		return Manifest{}, err
	}
	docs, states, err := liveDocuments(ctx, tx, user)
	if err != nil {
		return Manifest{}, err
	}
	libs = Expand(libs, groups, docs, states)
	ranks := map[reading.DocumentID]map[LibraryID]int{}
	for _, lib := range libs {
		for rank, id := range Members(lib, docs, states) {
			if ranks[id] == nil {
				ranks[id] = map[LibraryID]int{}
			}
			ranks[id][lib.ID] = rank
		}
	}
	m := Manifest{Libraries: libs, Groups: []Group{}, Documents: []ManifestDoc{}, Complete: true}
	for _, g := range groups {
		if slices.ContainsFunc(libs, func(l Library) bool { return l.Group == g.ID }) {
			m.Groups = append(m.Groups, g)
		}
	}
	for _, d := range docs {
		if r, ok := ranks[d.ID]; ok {
			m.Documents = append(m.Documents, ManifestDoc{Doc: d, State: states[d.ID], Ranks: r})
		}
	}
	m.Count = len(m.Documents)
	return m, nil
}

// File opens v if it is the current file of one of the user's documents still
// in its source, and returns ErrNotFound otherwise.
func (s *SyncService) File(ctx context.Context, user reading.UserID, v reading.FileVersion) (io.ReadSeekCloser, error) {
	var docs []Document
	err := s.tx(ctx, func(tx SyncStore) (err error) {
		docs, err = tx.Documents(ctx, user)
		return err
	})
	if err != nil {
		return nil, err
	}
	for _, d := range docs {
		if d.File == v && !d.Deleted {
			return s.files.Open(v)
		}
	}
	return nil, ErrNotFound
}
