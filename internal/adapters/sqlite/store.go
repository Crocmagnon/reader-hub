// Package sqlite implements the hub's ports on SQLite (modernc.org/sqlite, no cgo).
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

// schema is the v1 baseline. It never changes: later versions are migrations.
//
//go:embed schema.sql
var schema string

// migrations[i] takes the database from version i+1 to i+2. Append only.
var migrations = []string{
	/* v2 */ "ALTER TABLE libraries ADD COLUMN max_count INTEGER NOT NULL DEFAULT 0",
	/* v3 */ `ALTER TABLE users ADD COLUMN libraries_seeded INTEGER NOT NULL DEFAULT 0;
	UPDATE users SET libraries_seeded = 1;
	ALTER TABLE devices ADD COLUMN created_at INTEGER;
	ALTER TABLE devices ADD COLUMN last_seen_at INTEGER;
	CREATE TABLE web_sessions (
	    token_hash TEXT PRIMARY KEY,
	    user_id    TEXT NOT NULL REFERENCES users(id),
	    expires_at INTEGER NOT NULL
	);`,
	/* v4 */ `ALTER TABLE documents ADD COLUMN file_tag TEXT NOT NULL DEFAULT '';
	CREATE TABLE spines (
	    version  TEXT NOT NULL,
	    idx      INTEGER NOT NULL,
	    hash     TEXT NOT NULL,
	    text_len INTEGER NOT NULL,
	    PRIMARY KEY (version, idx)
	);
	ALTER TABLE libraries ADD COLUMN excluded_labels TEXT NOT NULL DEFAULT '[]';`,
	/* v5 */ `CREATE TABLE poll_statuses (
	    user_id     TEXT NOT NULL REFERENCES users(id),
	    source      TEXT NOT NULL,
	    last_ok_at  INTEGER,         -- NULL: never succeeded
	    error_since INTEGER,         -- NULL: the latest poll succeeded
	    error       TEXT NOT NULL,
	    PRIMARY KEY (user_id, source)
	);`,
	// v6: library_groups.template is the JSON of a hub.Library with Go field names, like
	// libraries.sort: renaming a field of Library (or SortKey) breaks the stored templates.
	// The table is not called groups: GROUPS is an SQLite keyword.
	/* v6 */ `ALTER TABLE libraries ADD COLUMN group_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE libraries ADD COLUMN authors TEXT NOT NULL DEFAULT '[]';
	ALTER TABLE libraries ADD COLUMN series TEXT NOT NULL DEFAULT '[]';
	ALTER TABLE documents ADD COLUMN series TEXT NOT NULL DEFAULT '';
	ALTER TABLE documents ADD COLUMN series_index REAL NOT NULL DEFAULT 0;
	CREATE TABLE library_groups (
	    user_id   TEXT NOT NULL REFERENCES users(id),
	    id        TEXT NOT NULL,
	    position  INTEGER NOT NULL,
	    name      TEXT NOT NULL,
	    repeat_by TEXT NOT NULL, -- '' for a plain group
	    template  TEXT NOT NULL, -- JSON of the template hub.Library (of Library{} for a plain group)
	    PRIMARY KEY (user_id, id)
	);`,
	// v7: hub.StatusFilter becomes a set of bits; the old Any (0) keeps all three
	// statuses (7), the old NotRead (1) unread and being read (3).
	/* v7 */ `UPDATE libraries SET status = CASE status WHEN 0 THEN 7 ELSE 3 END WHERE status IN (0, 1);
	UPDATE library_groups SET template = json_set(template, '$.Status',
	    CASE json_extract(template, '$.Status') WHEN 0 THEN 7 ELSE 3 END)
	WHERE json_extract(template, '$.Status') IN (0, 1);`,
	/* v8 */ `ALTER TABLE libraries ADD COLUMN excluded_series TEXT NOT NULL DEFAULT '[]';`,
}

// Several processes write the database: transactions take the write lock when
// they begin (_txlock=immediate) and wait up to 5 s for it.
const params = "?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"

type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Store implements the hub ports on a SQLite database. Inside WithTx, q is the transaction.
type Store struct {
	db *sql.DB
	q  querier
}

// Open opens (creating if needed) the database at path, applies the v1 baseline
// and then the migrations it lacks, in one transaction.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+params)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, q: db}
	if err := s.WithTx(context.Background(), migrate); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	return s, nil
}

func migrate(tx *Store) error {
	ctx := context.Background()
	if _, err := tx.q.ExecContext(ctx, schema); err != nil {
		return err
	}
	var v int
	if err := tx.q.QueryRowContext(ctx, `SELECT version FROM schema_version`).Scan(&v); err != nil {
		return err
	}
	if v < 1 {
		return fmt.Errorf("database schema version %d is invalid", v)
	}
	if latest := 1 + len(migrations); v > latest {
		return fmt.Errorf("database schema version %d is newer than this binary (%d)", v, latest)
	}
	for i := v - 1; i < len(migrations); i++ {
		if _, err := tx.q.ExecContext(ctx, migrations[i]); err != nil {
			return fmt.Errorf("migration to version %d: %w", i+2, err)
		}
		if _, err := tx.q.ExecContext(ctx, `UPDATE schema_version SET version = ?`, i+2); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Close() error { return s.db.Close() }

// WithTx runs fn in a transaction, or in the current one if s is bound to one:
// if fn fails, nothing it wrote is kept.
func (s *Store) WithTx(ctx context.Context, fn func(*Store) error) error {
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
	rows, err := s.q.QueryContext(ctx, `SELECT id, name, group_id, sources, labels, authors, series, excluded_labels, excluded_series, status, sort, max_count, position
		FROM libraries WHERE user_id = ? ORDER BY position, rowid`, user)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []hub.Library
	for rows.Next() {
		var l hub.Library
		var sources, labels, authors, series, excluded, excludedSeries, sort string
		if err := rows.Scan(&l.ID, &l.Name, &l.Group, &sources, &labels, &authors, &series, &excluded, &excludedSeries, &l.Status, &sort, &l.Max, &l.Position); err != nil {
			return nil, err
		}
		if err := errors.Join(json.Unmarshal([]byte(sources), &l.Sources),
			json.Unmarshal([]byte(labels), &l.Labels), json.Unmarshal([]byte(authors), &l.Authors),
			json.Unmarshal([]byte(series), &l.Series), json.Unmarshal([]byte(excluded), &l.ExcludedLabels),
			json.Unmarshal([]byte(excludedSeries), &l.ExcludedSeries),
			json.Unmarshal([]byte(sort), &l.Sort)); err != nil {
			return nil, fmt.Errorf("library %s: %w", l.ID, err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) PutLibraries(ctx context.Context, user reading.UserID, libs []hub.Library) error {
	return s.WithTx(ctx, func(tx *Store) error {
		if _, err := tx.q.ExecContext(ctx, `DELETE FROM libraries WHERE user_id = ?`, user); err != nil {
			return err
		}
		for _, l := range libs {
			if _, err := tx.q.ExecContext(ctx, `INSERT INTO libraries
				(user_id, id, position, name, group_id, sources, labels, authors, series, excluded_labels, excluded_series, status, sort, max_count)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				user, l.ID, l.Position, l.Name, l.Group, toJSON(l.Sources), toJSON(l.Labels), toJSON(l.Authors), toJSON(l.Series),
				toJSON(l.ExcludedLabels), toJSON(l.ExcludedSeries), l.Status, toJSON(l.Sort), l.Max); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) Groups(ctx context.Context, user reading.UserID) ([]hub.Group, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT id, name, repeat_by, template, position
		FROM library_groups WHERE user_id = ? ORDER BY position, rowid`, user)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []hub.Group
	for rows.Next() {
		var g hub.Group
		var by hub.RepeatKey
		var tmpl hub.Library
		var template string
		if err := rows.Scan(&g.ID, &g.Name, &by, &template, &g.Position); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(template), &tmpl); err != nil {
			return nil, fmt.Errorf("group %s: %w", g.ID, err)
		}
		if by != "" {
			g.Repeat = &hub.Repeat{By: by, Template: tmpl}
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) PutGroups(ctx context.Context, user reading.UserID, groups []hub.Group) error {
	return s.WithTx(ctx, func(tx *Store) error {
		if _, err := tx.q.ExecContext(ctx, `DELETE FROM library_groups WHERE user_id = ?`, user); err != nil {
			return err
		}
		for _, g := range groups {
			var r hub.Repeat
			if g.Repeat != nil {
				r = *g.Repeat
			}
			if _, err := tx.q.ExecContext(ctx, `INSERT INTO library_groups (user_id, id, position, name, repeat_by, template)
				VALUES (?, ?, ?, ?, ?, ?)`, user, g.ID, g.Position, g.Name, r.By, toJSON(r.Template)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) LibrariesSeeded(ctx context.Context, user reading.UserID) (bool, error) {
	var seeded bool
	err := s.q.QueryRowContext(ctx, `SELECT libraries_seeded FROM users WHERE id = ?`, user).Scan(&seeded)
	if errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("user %s: %w", user, hub.ErrNotFound)
	}
	return seeded, err
}

func (s *Store) MarkLibrariesSeeded(ctx context.Context, user reading.UserID) error {
	_, err := s.q.ExecContext(ctx, `UPDATE users SET libraries_seeded = 1 WHERE id = ?`, user)
	return err
}

const documentColumns = `id, user_id, source, upstream_id, title, site, lang, description,
	authors, labels, added_at, file, file_size, deleted, file_tag, series, series_index`

func scanDocument(row interface{ Scan(...any) error }) (hub.Document, error) {
	var d hub.Document
	var authors, labels, added string
	err := row.Scan(&d.ID, &d.User, &d.Source, &d.UpstreamID, &d.Title, &d.Site, &d.Lang, &d.Description,
		&authors, &labels, &added, &d.File, &d.FileSize, &d.Deleted, &d.FileTag, &d.Series, &d.SeriesIndex)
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
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET source = excluded.source, upstream_id = excluded.upstream_id,
			title = excluded.title, site = excluded.site, lang = excluded.lang,
			description = excluded.description, authors = excluded.authors, labels = excluded.labels,
			added_at = excluded.added_at, file = excluded.file, file_size = excluded.file_size,
			deleted = excluded.deleted, file_tag = excluded.file_tag,
			series = excluded.series, series_index = excluded.series_index
		WHERE documents.user_id = excluded.user_id`,
		d.ID, d.User, d.Source, d.UpstreamID, d.Title, d.Site, d.Lang, d.Description,
		toJSON(d.Authors), toJSON(d.Labels), d.AddedAt.Format(time.RFC3339Nano), d.File, d.FileSize, d.Deleted, d.FileTag,
		d.Series, d.SeriesIndex)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return cmpErr(err, fmt.Errorf("document %s belongs to another user", d.ID))
	}
	return nil
}

func (s *Store) FileInUse(ctx context.Context, v reading.FileVersion) (bool, error) {
	var used bool
	err := s.q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM documents WHERE file = ? AND deleted = 0)`, v).Scan(&used)
	return used, err
}

func (s *Store) Spine(ctx context.Context, v reading.FileVersion) (reading.Spine, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT hash, text_len FROM spines WHERE version = ? ORDER BY idx`, v)
	if err != nil {
		return reading.Spine{}, err
	}
	defer func() { _ = rows.Close() }()
	sp := reading.Spine{File: v}
	for rows.Next() {
		var d reading.SpineDoc
		if err := rows.Scan(&d.Hash, &d.TextLen); err != nil {
			return reading.Spine{}, err
		}
		sp.Docs = append(sp.Docs, d)
	}
	return sp, rows.Err()
}

// PutSpine stores sp in one transaction; a version already stored is kept as is.
func (s *Store) PutSpine(ctx context.Context, sp reading.Spine) error {
	return s.WithTx(ctx, func(tx *Store) error {
		var stored bool
		if err := tx.q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM spines WHERE version = ?)`, sp.File).Scan(&stored); err != nil || stored {
			return err
		}
		for i, d := range sp.Docs {
			if _, err := tx.q.ExecContext(ctx, `INSERT INTO spines (version, idx, hash, text_len) VALUES (?, ?, ?, ?)`,
				sp.File, i, d.Hash, d.TextLen); err != nil {
				return err
			}
		}
		return nil
	})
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
	return s.WithTx(ctx, func(tx *Store) error {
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
	var pending sql.NullString
	err := s.q.QueryRowContext(ctx, `SELECT echo_confirmed, echo_pending
		FROM echoes JOIN documents d ON d.id = echoes.doc_id WHERE doc_id = ? AND d.user_id = ?`, doc, user).
		Scan(&e.Confirmed, &pending)
	if errors.Is(err, sql.ErrNoRows) {
		return e, fmt.Errorf("echo of %s: %w", doc, hub.ErrNotFound)
	}
	if pending.Valid {
		p := upstream.Raw(pending.String)
		e.Pending = &p
	}
	return e, err
}

func (s *Store) PutEcho(ctx context.Context, user reading.UserID, doc reading.DocumentID, e upstream.Echo) error {
	var pending sql.NullString
	if e.Pending != nil {
		pending = sql.NullString{String: string(*e.Pending), Valid: true}
	}
	return s.putOwned(ctx, user, doc, `INSERT INTO echoes (doc_id, echo_confirmed, echo_pending)
		SELECT id, ?, ? FROM documents WHERE id = ? AND user_id = ?
		ON CONFLICT (doc_id) DO UPDATE SET echo_confirmed = excluded.echo_confirmed, echo_pending = excluded.echo_pending`,
		string(e.Confirmed), pending)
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

// unixOrNull stores a zero time as NULL.
func unixOrNull(t time.Time) sql.NullInt64 {
	return sql.NullInt64{Int64: t.Unix(), Valid: !t.IsZero()}
}

func timeOrZero(v sql.NullInt64) time.Time {
	if !v.Valid {
		return time.Time{}
	}
	return time.Unix(v.Int64, 0)
}

func (s *Store) PutDevice(ctx context.Context, user reading.UserID, device reading.DeviceID, name string, client hub.ClientType, tokenHash string, added time.Time) error {
	res, err := s.q.ExecContext(ctx, `INSERT INTO devices (id, user_id, name, client_type, token_hash, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET name = excluded.name, client_type = excluded.client_type,
			token_hash = excluded.token_hash
		WHERE devices.user_id = excluded.user_id`, device, user, name, client, tokenHash, unixOrNull(added))
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return cmpErr(err, fmt.Errorf("device %s belongs to another user", device))
	}
	return nil
}

func (s *Store) UserDevices(ctx context.Context, user reading.UserID) ([]hub.DeviceInfo, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT id, name, client_type, created_at, last_seen_at
		FROM devices WHERE user_id = ? ORDER BY created_at, id`, user)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []hub.DeviceInfo
	for rows.Next() {
		var d hub.DeviceInfo
		var added, seen sql.NullInt64
		if err := rows.Scan(&d.ID, &d.Name, &d.Client, &added, &seen); err != nil {
			return nil, err
		}
		d.Added, d.LastSync = timeOrZero(added), timeOrZero(seen)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) DeleteDevice(ctx context.Context, user reading.UserID, device reading.DeviceID) error {
	return s.WithTx(ctx, func(tx *Store) error {
		if _, err := tx.q.ExecContext(ctx, `DELETE FROM applied_updates WHERE device_id IN
			(SELECT id FROM devices WHERE id = ? AND user_id = ?)`, device, user); err != nil {
			return err
		}
		res, err := tx.q.ExecContext(ctx, `DELETE FROM devices WHERE id = ? AND user_id = ?`, device, user)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return cmpErr(err, fmt.Errorf("device %s of user %s: %w", device, user, hub.ErrNotFound))
		}
		return nil
	})
}

func (s *Store) TouchDevice(ctx context.Context, device reading.DeviceID, t time.Time) error {
	_, err := s.q.ExecContext(ctx, `UPDATE devices SET last_seen_at = ? WHERE id = ?`, t.Unix(), device)
	return err
}

func (s *Store) PutSession(ctx context.Context, tokenHash string, user reading.UserID, expires time.Time) error {
	_, err := s.q.ExecContext(ctx, `INSERT INTO web_sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		tokenHash, user, expires.Unix())
	return err
}

func (s *Store) SessionUser(ctx context.Context, tokenHash string, now time.Time) (reading.UserID, error) {
	var user reading.UserID
	err := s.q.QueryRowContext(ctx, `SELECT user_id FROM web_sessions WHERE token_hash = ? AND expires_at > ?`,
		tokenHash, now.Unix()).Scan(&user)
	if errors.Is(err, sql.ErrNoRows) {
		return "", hub.ErrNotFound
	}
	return user, err
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.q.ExecContext(ctx, `DELETE FROM web_sessions WHERE token_hash = ?`, tokenHash)
	return err
}

func (s *Store) DeleteExpiredSessions(ctx context.Context, now time.Time) error {
	_, err := s.q.ExecContext(ctx, `DELETE FROM web_sessions WHERE expires_at <= ?`, now.Unix())
	return err
}

func (s *Store) Cursor(ctx context.Context, user reading.UserID, source string) (time.Time, []string, error) {
	var v, retry string
	err := s.q.QueryRowContext(ctx, `SELECT time, retry FROM cursors WHERE user_id = ? AND source = ?`, user, source).Scan(&v, &retry)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil, nil
	}
	if err != nil {
		return time.Time{}, nil, err
	}
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return time.Time{}, nil, err
	}
	var ids []string
	if err := json.Unmarshal([]byte(retry), &ids); err != nil {
		return time.Time{}, nil, err
	}
	return t, ids, nil
}

func (s *Store) PutCursor(ctx context.Context, user reading.UserID, source string, t time.Time, retry []string) error {
	if retry == nil {
		retry = []string{}
	}
	_, err := s.q.ExecContext(ctx, `INSERT INTO cursors (user_id, source, time, retry) VALUES (?, ?, ?, ?)
		ON CONFLICT (user_id, source) DO UPDATE SET time = excluded.time, retry = excluded.retry`,
		user, source, t.Format(time.RFC3339Nano), toJSON(retry))
	return err
}

func (s *Store) PutPollSuccess(ctx context.Context, user reading.UserID, source string, t time.Time) error {
	_, err := s.q.ExecContext(ctx, `INSERT INTO poll_statuses (user_id, source, last_ok_at, error_since, error) VALUES (?, ?, ?, NULL, '')
		ON CONFLICT (user_id, source) DO UPDATE SET last_ok_at = excluded.last_ok_at, error_since = NULL, error = ''`,
		user, source, t.Unix())
	return err
}

func (s *Store) PutPollError(ctx context.Context, user reading.UserID, source string, t time.Time, msg string) error {
	_, err := s.q.ExecContext(ctx, `INSERT INTO poll_statuses (user_id, source, last_ok_at, error_since, error) VALUES (?, ?, NULL, ?, ?)
		ON CONFLICT (user_id, source) DO UPDATE SET error_since = coalesce(error_since, excluded.error_since), error = excluded.error`,
		user, source, t.Unix(), msg)
	return err
}

func (s *Store) PollStatuses(ctx context.Context, user reading.UserID) ([]hub.PollStatus, error) {
	rows, err := s.q.QueryContext(ctx, `SELECT source, last_ok_at, error_since, error
		FROM poll_statuses WHERE user_id = ? ORDER BY source`, user)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []hub.PollStatus
	for rows.Next() {
		var st hub.PollStatus
		var ok, since sql.NullInt64
		if err := rows.Scan(&st.Source, &ok, &since, &st.Error); err != nil {
			return nil, err
		}
		st.LastSuccess, st.ErrorSince = timeOrZero(ok), timeOrZero(since)
		out = append(out, st)
	}
	return out, rows.Err()
}
