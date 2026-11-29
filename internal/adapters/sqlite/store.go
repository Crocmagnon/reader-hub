// Package sqlite implements the hub's Store on SQLite (modernc.org/sqlite, no cgo).
package sqlite

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
	"github.com/Crocmagnon/reader-hub/internal/domain/upstream"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

// Several processes write the database: transactions take the write lock when
// they begin (_txlock=immediate) and wait up to 5 s for it.
const params = "?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"

type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Store is a hub.Store on a SQLite database. Inside WithTx, q is the transaction.
type Store struct {
	db *sql.DB
	q  querier
}

// Open opens (creating if needed) the database at path and applies the schema.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+params)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, q: db}
	err = s.tx(context.Background(), func(tx *Store) error {
		_, err := tx.q.ExecContext(context.Background(), schema)
		return err
	})
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) WithTx(ctx context.Context, fn func(hub.Store) error) error {
	return s.tx(ctx, func(tx *Store) error { return fn(tx) })
}

// tx runs fn in a transaction, or in the current one if s is bound to one.
func (s *Store) tx(ctx context.Context, fn func(*Store) error) error {
	if _, ok := s.q.(*sql.Tx); ok {
		// Nested: no savepoint, so an inner failure the outer fn swallows is committed with it.
		return fn(s)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // releases the write lock on error or panic; ErrTxDone after Commit
	if err := fn(&Store{db: s.db, q: tx}); err != nil {
		return err
	}
	return tx.Commit()
}

func toJSON(v any) string {
	b, _ := json.Marshal(v) // slices of strings and plain structs always marshal
	return string(b)
}

func notFound(user reading.UserID, doc reading.DocumentID) error {
	return fmt.Errorf("document %s of user %s: %w", doc, user, hub.ErrNotFound)
}

func (s *Store) mustOwn(ctx context.Context, user reading.UserID, doc reading.DocumentID) error {
	var ok bool
	err := s.q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM documents WHERE id = ? AND user_id = ?)`, doc, user).Scan(&ok)
	if err == nil && !ok {
		err = notFound(user, doc)
	}
	return err
}

// putOwned runs an "INSERT OR REPLACE ... SELECT ... FROM documents WHERE id = ? AND
// user_id = ?" query, whose last two arguments are doc and user: it writes nothing,
// and reports ErrNotFound, when user does not own doc.
func (s *Store) putOwned(ctx context.Context, user reading.UserID, doc reading.DocumentID, query string, args ...any) error {
	res, err := s.q.ExecContext(ctx, query, append(args, doc, user)...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return cmpErr(err, notFound(user, doc))
	}
	return nil
}

func cmpErr(err, otherwise error) error {
	if err != nil {
		return err
	}
	return otherwise
}

func (s *Store) PutUser(ctx context.Context, user reading.UserID, oidcSubject string) error {
	_, err := s.q.ExecContext(ctx, `INSERT INTO users (id, oidc_subject) VALUES (?, ?)
		ON CONFLICT (id) DO UPDATE SET oidc_subject = excluded.oidc_subject`,
		user, sql.NullString{String: oidcSubject, Valid: oidcSubject != ""})
	return err
}

func (s *Store) Libraries(ctx context.Context, user reading.UserID) ([]hub.Library, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT id, name, sources, labels, status, sort
		FROM libraries WHERE user_id = ? ORDER BY position`, user)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []hub.Library
	for rows.Next() {
		var l hub.Library
		var sources, labels, sort string
		if err := rows.Scan(&l.ID, &l.Name, &sources, &labels, &l.Status, &sort); err != nil {
			return nil, err
		}
		if err := errors.Join(json.Unmarshal([]byte(sources), &l.Sources),
			json.Unmarshal([]byte(labels), &l.Labels), json.Unmarshal([]byte(sort), &l.Sort)); err != nil {
			return nil, fmt.Errorf("library %s: %w", l.ID, err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) PutLibraries(ctx context.Context, user reading.UserID, libs []hub.Library) error {
	return s.tx(ctx, func(tx *Store) error {
		if _, err := tx.q.ExecContext(ctx, `DELETE FROM libraries WHERE user_id = ?`, user); err != nil {
			return err
		}
		for i, l := range libs {
			if _, err := tx.q.ExecContext(ctx, `INSERT INTO libraries
				(user_id, id, position, name, sources, labels, status, sort) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				user, l.ID, i, l.Name, toJSON(l.Sources), toJSON(l.Labels), l.Status, toJSON(l.Sort)); err != nil {
				return err
			}
		}
		return nil
	})
}

const documentColumns = `id, user_id, source, upstream_id, title, site, lang, description,
	authors, labels, added_at, file, file_size, deleted`

func scanDocument(row interface{ Scan(...any) error }) (hub.Document, error) {
	var d hub.Document
	var authors, labels, added string
	err := row.Scan(&d.ID, &d.User, &d.Source, &d.UpstreamID, &d.Title, &d.Site, &d.Lang, &d.Description,
		&authors, &labels, &added, &d.File, &d.FileSize, &d.Deleted)
	if err != nil {
		return d, err
	}
	d.AddedAt, err = time.Parse(time.RFC3339Nano, added)
	if err == nil {
		err = errors.Join(json.Unmarshal([]byte(authors), &d.Authors), json.Unmarshal([]byte(labels), &d.Labels))
	}
	if err != nil {
		return d, fmt.Errorf("document %s: %w", d.ID, err)
	}
	return d, nil
}

func (s *Store) Documents(ctx context.Context, user reading.UserID) ([]hub.Document, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT `+documentColumns+` FROM documents WHERE user_id = ? ORDER BY id`, user)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []hub.Document
	for rows.Next() {
		d, err := scanDocument(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) Document(ctx context.Context, user reading.UserID, id reading.DocumentID) (hub.Document, bool, error) {
	d, err := scanDocument(s.q.QueryRowContext(ctx,
		`SELECT `+documentColumns+` FROM documents WHERE id = ? AND user_id = ?`, id, user))
	if errors.Is(err, sql.ErrNoRows) {
		return hub.Document{}, false, nil
	}
	return d, err == nil, err
}

func (s *Store) PutDocument(ctx context.Context, d hub.Document) error {
	res, err := s.q.ExecContext(ctx, `INSERT INTO documents (`+documentColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET source = excluded.source, upstream_id = excluded.upstream_id,
			title = excluded.title, site = excluded.site, lang = excluded.lang,
			description = excluded.description, authors = excluded.authors, labels = excluded.labels,
			added_at = excluded.added_at, file = excluded.file, file_size = excluded.file_size,
			deleted = excluded.deleted
		WHERE documents.user_id = excluded.user_id`,
		d.ID, d.User, d.Source, d.UpstreamID, d.Title, d.Site, d.Lang, d.Description,
		toJSON(d.Authors), toJSON(d.Labels), d.AddedAt.Format(time.RFC3339Nano), d.File, d.FileSize, d.Deleted)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return cmpErr(err, fmt.Errorf("document %s belongs to another user", d.ID))
	}
	return nil
}

func (s *Store) State(ctx context.Context, user reading.UserID, doc reading.DocumentID) (reading.State, error) {
	var (
		cycle, format, spine int
		status               reading.Status
		file                 reading.FileVersion
		fraction             float64
		approximate          bool
		rev                  int64
		writeID              reading.UpdateID
		writer               reading.Writer
	)
	err := s.q.QueryRowContext(ctx, `SELECT cycle, status, pos_format, pos_file, pos_spine, pos_fraction,
			pos_approximate, pos_rev, pos_write_id, writer_kind, writer_id
		FROM states JOIN documents d ON d.id = states.doc_id WHERE doc_id = ? AND d.user_id = ?`, doc, user).
		Scan(&cycle, &status, &format, &file, &spine, &fraction, &approximate, &rev, &writeID, &writer.Kind, &writer.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return reading.State{}, fmt.Errorf("state of %s: %w", doc, hub.ErrNotFound)
	}
	if err != nil {
		return reading.State{}, err
	}
	pos, err := reading.NewPosition(format, file, spine, fraction, approximate)
	if err != nil {
		return reading.State{}, fmt.Errorf("state of %s: %w", doc, err)
	}
	return reading.RestoreState(cycle, status, pos, rev, writeID, writer)
}

func (s *Store) PutState(ctx context.Context, user reading.UserID, doc reading.DocumentID, st reading.State) error {
	p, w := st.Position(), st.PositionWriter()
	return s.putOwned(ctx, user, doc, `INSERT OR REPLACE INTO states (doc_id, cycle, status, pos_format,
			pos_file, pos_spine, pos_fraction, pos_approximate, pos_rev, pos_write_id, writer_kind, writer_id)
		SELECT id, ?, ?, 1, ?, ?, ?, ?, ?, ?, ?, ? FROM documents WHERE id = ? AND user_id = ?`,
		st.Cycle(), st.Status(), p.File(), p.Spine(), p.Fraction(), p.Approximate(),
		st.PositionRev(), st.PositionWriteID(), w.Kind, w.ID)
}

func (s *Store) Tokens(ctx context.Context, user reading.UserID, doc reading.DocumentID) (reading.Tokens, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT token, cycle FROM cycle_tokens t
		JOIN documents d ON d.id = t.doc_id WHERE t.doc_id = ? AND d.user_id = ?`, doc, user)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := reading.Tokens{}
	for rows.Next() {
		var tok reading.CycleToken
		var cycle int
		if err := rows.Scan(&tok, &cycle); err != nil {
			return nil, err
		}
		out[tok] = cycle
	}
	return out, rows.Err()
}

func (s *Store) PutTokens(ctx context.Context, user reading.UserID, doc reading.DocumentID, t reading.Tokens) error {
	return s.tx(ctx, func(tx *Store) error {
		if err := tx.mustOwn(ctx, user, doc); err != nil {
			return err
		}
		if _, err := tx.q.ExecContext(ctx, `DELETE FROM cycle_tokens WHERE doc_id = ?`, doc); err != nil {
			return err
		}
		for tok, cycle := range t {
			if _, err := tx.q.ExecContext(ctx, `INSERT INTO cycle_tokens (doc_id, token, cycle) VALUES (?, ?, ?)`,
				doc, tok, cycle); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) UpdateApplied(ctx context.Context, device reading.DeviceID, id reading.UpdateID) (bool, error) {
	var ok bool
	err := s.q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM applied_updates
		WHERE device_id = ? AND update_id = ?)`, device, id).Scan(&ok)
	return ok, err
}

func (s *Store) MarkUpdateApplied(ctx context.Context, device reading.DeviceID, id reading.UpdateID) error {
	_, err := s.q.ExecContext(ctx, `INSERT OR IGNORE INTO applied_updates (device_id, update_id) VALUES (?, ?)`, device, id)
	return err
}

func (s *Store) Echo(ctx context.Context, user reading.UserID, doc reading.DocumentID) (upstream.Echo, error) {
	var e upstream.Echo
	var pArchived sql.NullBool
	var pProgress sql.NullInt64
	err := s.q.QueryRowContext(ctx, `SELECT confirmed_archived, confirmed_progress, pending_archived, pending_progress
		FROM echoes JOIN documents d ON d.id = echoes.doc_id WHERE doc_id = ? AND d.user_id = ?`, doc, user).
		Scan(&e.Confirmed.Archived, &e.Confirmed.Progress, &pArchived, &pProgress)
	if errors.Is(err, sql.ErrNoRows) {
		return e, fmt.Errorf("echo of %s: %w", doc, hub.ErrNotFound)
	}
	if pArchived.Valid {
		e.Pending = &upstream.ReadeckRaw{Archived: pArchived.Bool, Progress: int(pProgress.Int64)}
	}
	return e, err
}

func (s *Store) PutEcho(ctx context.Context, user reading.UserID, doc reading.DocumentID, e upstream.Echo) error {
	var pArchived sql.NullBool
	var pProgress sql.NullInt64
	if e.Pending != nil {
		pArchived = sql.NullBool{Bool: e.Pending.Archived, Valid: true}
		pProgress = sql.NullInt64{Int64: int64(e.Pending.Progress), Valid: true}
	}
	return s.putOwned(ctx, user, doc, `INSERT OR REPLACE INTO echoes
			(doc_id, confirmed_archived, confirmed_progress, pending_archived, pending_progress)
		SELECT id, ?, ?, ?, ? FROM documents WHERE id = ? AND user_id = ?`,
		e.Confirmed.Archived, e.Confirmed.Progress, pArchived, pProgress)
}

func (s *Store) QueueOutbound(ctx context.Context, user reading.UserID, doc reading.DocumentID) error {
	return s.putOwned(ctx, user, doc,
		`INSERT OR REPLACE INTO outbound (doc_id) SELECT id FROM documents WHERE id = ? AND user_id = ?`)
}

func (s *Store) PendingOutbound(ctx context.Context, user reading.UserID) ([]hub.OutboundEntry, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT o.doc_id, o.seq FROM outbound o
		JOIN documents d ON d.id = o.doc_id WHERE d.user_id = ? ORDER BY o.seq`, user)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []hub.OutboundEntry
	for rows.Next() {
		var e hub.OutboundEntry
		if err := rows.Scan(&e.Doc, &e.Seq); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) DoneOutbound(ctx context.Context, user reading.UserID, e hub.OutboundEntry) error {
	_, err := s.q.ExecContext(ctx, `DELETE FROM outbound WHERE doc_id = ? AND seq = ?
		AND doc_id IN (SELECT id FROM documents WHERE user_id = ?)`, e.Doc, e.Seq, user)
	return err
}

func (s *Store) DropOutbound(ctx context.Context, user reading.UserID, doc reading.DocumentID) error {
	_, err := s.q.ExecContext(ctx, `DELETE FROM outbound WHERE doc_id = ?
		AND doc_id IN (SELECT id FROM documents WHERE user_id = ?)`, doc, user)
	return err
}

func (s *Store) DeviceUser(ctx context.Context, tokenHash string) (reading.UserID, reading.DeviceID, error) {
	var user reading.UserID
	var device reading.DeviceID
	err := s.q.QueryRowContext(ctx, `SELECT user_id, id FROM devices WHERE token_hash = ?`, tokenHash).Scan(&user, &device)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", hub.ErrNotFound
	}
	return user, device, err
}

func (s *Store) PutDevice(ctx context.Context, user reading.UserID, device reading.DeviceID, name, clientType, tokenHash string) error {
	res, err := s.q.ExecContext(ctx, `INSERT INTO devices (id, user_id, name, client_type, token_hash)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET name = excluded.name, client_type = excluded.client_type,
			token_hash = excluded.token_hash
		WHERE devices.user_id = excluded.user_id`, device, user, name, clientType, tokenHash)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return cmpErr(err, fmt.Errorf("device %s belongs to another user", device))
	}
	return nil
}

func (s *Store) Cursor(ctx context.Context, user reading.UserID, source string) (time.Time, error) {
	var v string
	err := s.q.QueryRowContext(ctx, `SELECT time FROM cursors WHERE user_id = ? AND source = ?`, user, source).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return time.Parse(time.RFC3339Nano, v)
}

func (s *Store) PutCursor(ctx context.Context, user reading.UserID, source string, t time.Time) error {
	_, err := s.q.ExecContext(ctx, `INSERT OR REPLACE INTO cursors (user_id, source, time) VALUES (?, ?, ?)`,
		user, source, t.Format(time.RFC3339Nano))
	return err
}
