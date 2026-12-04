package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
	"github.com/Crocmagnon/reader-hub/internal/domain/upstream"
)

var (
	_ hub.Users        = (*Store)(nil)
	_ hub.Documents    = (*Store)(nil)
	_ hub.States       = (*Store)(nil)
	_ hub.Devices      = (*Store)(nil)
	_ hub.Echoes       = (*Store)(nil)
	_ hub.Outbox       = (*Store)(nil)
	_ hub.Cursors      = (*Store)(nil)
	_ hub.PollStatuses = (*Store)(nil)
	_ hub.SyncStore    = (*Store)(nil)
	_ hub.ManageStore  = (*Store)(nil)
)

func open(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// newStore opens a fresh store with users a and b, each owning one document.
func newStore(t *testing.T) *Store {
	t.Helper()
	s := open(t, filepath.Join(t.TempDir(), "hub.db"))
	ctx := t.Context()
	for _, u := range []reading.UserID{"a", "b"} {
		if err := s.PutUser(ctx, u, ""); err != nil {
			t.Fatal(err)
		}
		if err := s.PutDocument(ctx, hub.Document{ID: reading.DocumentID("doc-" + u), User: u, Source: "readeck"}); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

type result[T any] struct {
	v   T
	err error
}

func get[T any](v T, err error) result[T] { return result[T]{v, err} }

func (r result[T]) must(t *testing.T) T {
	t.Helper()
	if r.err != nil {
		t.Fatal(r.err)
	}
	return r.v
}

func TestStore_Pragmas(t *testing.T) {
	s := newStore(t)
	for pragma, want := range map[string]string{"foreign_keys": "1", "journal_mode": "wal", "busy_timeout": "5000"} {
		var got string
		if err := s.db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("PRAGMA %s = %s, want %s", pragma, got, want)
		}
	}
	var v int
	if err := s.db.QueryRow("SELECT version FROM schema_version").Scan(&v); err != nil || v != 8 {
		t.Fatalf("schema_version = %d, %v", v, err)
	}
}

func TestStore_ReopenKeepsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	s := open(t, path)
	if err := s.PutUser(t.Context(), "a", "sub"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open(t, path) // schema applied again, idempotently
	if err := s.PutDocument(t.Context(), hub.Document{ID: "d", User: "a"}); err != nil {
		t.Fatal(err)
	}
}

func TestStore_RoundTrip(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()

	doc := hub.Document{
		ID: "doc-a", User: "a", Source: "readeck", UpstreamID: "up1",
		Title: "T", Site: "S", Lang: "fr", Description: "D",
		Authors: []string{"x", "y"}, Labels: []string{"l"},
		AddedAt: time.Date(2026, 11, 29, 10, 0, 0, 123, time.UTC),
		File:    "f1", FileSize: 42, Deleted: true,
	}
	if err := s.PutDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Document(ctx, "a", "doc-a")
	if err != nil || !ok || !got.AddedAt.Equal(doc.AddedAt) {
		t.Fatalf("document: %+v %v", got, ok)
	}
	got.AddedAt = doc.AddedAt
	if !reflect.DeepEqual(got, doc) {
		t.Fatalf("document: got %+v, want %+v", got, doc)
	}
	if docs := get(s.Documents(ctx, "a")).must(t); len(docs) != 1 || docs[0].ID != "doc-a" {
		t.Fatalf("documents: %+v", docs)
	}

	pos, _ := reading.NewPosition(1, "f1", 2, 0.25, true)
	st, _ := reading.RestoreState(3, reading.Reading, pos, 7, "w1", reading.Writer{Kind: reading.Source, ID: "readeck"})
	if _, err := s.State(ctx, "a", "doc-a"); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("missing state: %v", err)
	}
	if err := s.PutState(ctx, "a", "doc-a", st); err != nil {
		t.Fatal(err)
	}
	if gotSt := get(s.State(ctx, "a", "doc-a")).must(t); gotSt != st {
		t.Fatalf("state: got %+v, want %+v", gotSt, st)
	}

	if toks := get(s.Tokens(ctx, "a", "doc-a")).must(t); toks == nil || len(toks) != 0 {
		t.Fatalf("tokens: want empty map, got %#v", toks)
	}
	toks := reading.Tokens{"T1": 1, "T2": 3}
	if err := s.PutTokens(ctx, "a", "doc-a", toks); err != nil {
		t.Fatal(err)
	}
	if err := s.PutTokens(ctx, "a", "doc-a", reading.Tokens{"T2": 3}); err != nil { // replaces
		t.Fatal(err)
	}
	if got := get(s.Tokens(ctx, "a", "doc-a")).must(t); !reflect.DeepEqual(got, reading.Tokens{"T2": 3}) {
		t.Fatalf("tokens: %v", got)
	}

	if _, err := s.Echo(ctx, "a", "doc-a"); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("missing echo: %v", err)
	}
	pending, empty := upstream.Raw("p"), upstream.Raw("")
	for _, e := range []upstream.Echo{
		{Confirmed: "c", Pending: &pending},
		{Confirmed: "c2"},
		{Pending: &empty},
	} {
		if err := s.PutEcho(ctx, "a", "doc-a", e); err != nil {
			t.Fatal(err)
		}
		if got := get(s.Echo(ctx, "a", "doc-a")).must(t); !reflect.DeepEqual(got, e) {
			t.Fatalf("echo: got %+v, want %+v", got, e)
		}
	}

	if c, retry, err := s.Cursor(ctx, "a", "readeck"); err != nil || !c.IsZero() || len(retry) != 0 {
		t.Fatalf("cursor: %v %v %v", c, retry, err)
	}
	when := time.Date(2026, 11, 29, 11, 0, 0, 5, time.FixedZone("x", 3600))
	for _, retry := range [][]string{{"b1", "b2"}, nil} {
		if err := s.PutCursor(ctx, "a", "readeck", when, retry); err != nil {
			t.Fatal(err)
		}
		c, got, err := s.Cursor(ctx, "a", "readeck")
		if err != nil || !c.Equal(when) || !slices.Equal(got, retry) {
			t.Fatalf("cursor: got %v %v %v, want %v %v", c, got, err, when, retry)
		}
	}

	libs := []hub.Library{
		{ID: "z", Name: "Z", Sources: []string{"readeck"}, Labels: []string{"l"}, Status: hub.NotRead, Sort: []hub.SortKey{{Field: hub.SortTitle, Desc: true}}},
		{ID: "a", Name: "A", Sources: []string{"readeck"}},
	}
	if err := s.PutLibraries(ctx, "a", libs); err != nil {
		t.Fatal(err)
	}
	if got := get(s.Libraries(ctx, "a")).must(t); !reflect.DeepEqual(got, libs) {
		t.Fatalf("libraries: got %+v, want %+v", got, libs)
	}

	if err := s.PutDevice(ctx, "a", "dev1", "Kobo", hub.Kobo, "hash1", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if u, d, err := s.DeviceUser(ctx, "hash1"); err != nil || u != "a" || d != "dev1" {
		t.Fatalf("device user: %s %s %v", u, d, err)
	}
	if _, _, err := s.DeviceUser(ctx, "nope"); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("unknown token: %v", err)
	}
	if applied := get(s.UpdateApplied(ctx, "dev1", "u1")).must(t); applied {
		t.Fatal("update applied before marking")
	}
	for range 2 { // idempotent
		if err := s.MarkUpdateApplied(ctx, "dev1", "u1"); err != nil {
			t.Fatal(err)
		}
	}
	if applied := get(s.UpdateApplied(ctx, "dev1", "u1")).must(t); !applied {
		t.Fatal("update not applied after marking")
	}
}

func TestStore_UserIsolation(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	pos, _ := reading.NewPosition(1, "f", 0, 0.5, false)
	st, _ := reading.RestoreState(1, reading.Reading, pos, 1, "", reading.Writer{})
	if err := s.PutState(ctx, "a", "doc-a", st); err != nil {
		t.Fatal(err)
	}
	if err := s.PutEcho(ctx, "a", "doc-a", upstream.Echo{}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutTokens(ctx, "a", "doc-a", reading.Tokens{"T": 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.QueueOutbound(ctx, "a", "doc-a"); err != nil {
		t.Fatal(err)
	}

	if _, ok, err := s.Document(ctx, "b", "doc-a"); err != nil || ok {
		t.Fatalf("b sees a's document: %v %v", ok, err)
	}
	if docs := get(s.Documents(ctx, "b")).must(t); len(docs) != 1 || docs[0].ID != "doc-b" {
		t.Fatalf("b's documents: %+v", docs)
	}
	if _, err := s.State(ctx, "b", "doc-a"); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("b reads a's state: %v", err)
	}
	if _, err := s.Echo(ctx, "b", "doc-a"); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("b reads a's echo: %v", err)
	}
	if toks := get(s.Tokens(ctx, "b", "doc-a")).must(t); len(toks) != 0 {
		t.Fatalf("b reads a's tokens: %v", toks)
	}
	if out := get(s.PendingOutbound(ctx, "b")).must(t); len(out) != 0 {
		t.Fatalf("b sees a's outbound: %v", out)
	}
	for name, err := range map[string]error{
		"state":    s.PutState(ctx, "b", "doc-a", st),
		"echo":     s.PutEcho(ctx, "b", "doc-a", upstream.Echo{}),
		"tokens":   s.PutTokens(ctx, "b", "doc-a", reading.Tokens{}),
		"outbound": s.QueueOutbound(ctx, "b", "doc-a"),
	} {
		if !errors.Is(err, hub.ErrNotFound) {
			t.Errorf("b writes a's %s: %v", name, err)
		}
	}
	if err := s.PutDocument(ctx, hub.Document{ID: "doc-a", User: "b"}); err == nil {
		t.Fatal("b took over a's document")
	}
	if err := s.DropOutbound(ctx, "b", "doc-a"); err != nil {
		t.Fatal(err)
	}
	if out := get(s.PendingOutbound(ctx, "a")).must(t); len(out) != 1 {
		t.Fatalf("b dropped a's outbound: %v", out)
	}
}

func TestStore_TxRollback(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	boom := errors.New("boom")
	err := s.WithTx(ctx, func(tx *Store) error {
		if err := tx.PutEcho(ctx, "a", "doc-a", upstream.Echo{}); err != nil {
			return err
		}
		return tx.WithTx(ctx, func(tx *Store) error { // nested: same transaction
			if err := tx.QueueOutbound(ctx, "a", "doc-a"); err != nil {
				return err
			}
			return boom
		})
	})
	if !errors.Is(err, boom) {
		t.Fatalf("WithTx: %v", err)
	}
	if _, err := s.Echo(ctx, "a", "doc-a"); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("echo kept after rollback: %v", err)
	}
	if out := get(s.PendingOutbound(ctx, "a")).must(t); len(out) != 0 {
		t.Fatalf("outbound kept after rollback: %v", out)
	}
}

func TestStore_OutboundCoalesced(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	for range 2 {
		if err := s.QueueOutbound(ctx, "a", "doc-a"); err != nil {
			t.Fatal(err)
		}
	}
	out := get(s.PendingOutbound(ctx, "a")).must(t)
	if len(out) != 1 || out[0].Doc != "doc-a" {
		t.Fatalf("pending: %v", out)
	}
	if err := s.DoneOutbound(ctx, "a", out[0]); err != nil {
		t.Fatal(err)
	}
	if out := get(s.PendingOutbound(ctx, "a")).must(t); len(out) != 0 {
		t.Fatalf("pending after done: %v", out)
	}
}

func TestStore_OutboundDoneKeepsRequeue(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	if err := s.QueueOutbound(ctx, "a", "doc-a"); err != nil {
		t.Fatal(err)
	}
	old := get(s.PendingOutbound(ctx, "a")).must(t)[0]
	if err := s.QueueOutbound(ctx, "a", "doc-a"); err != nil {
		t.Fatal(err)
	}
	if err := s.DoneOutbound(ctx, "a", old); err != nil {
		t.Fatal(err)
	}
	out := get(s.PendingOutbound(ctx, "a")).must(t)
	if len(out) != 1 || out[0].Seq == old.Seq {
		t.Fatalf("pending after done with old seq: %v (old %v)", out, old)
	}
}

// TestStore_ConcurrentProcesses runs read-modify-write transactions from two
// stores on one file, as the server and the poller do: no write is lost and
// no "database is locked" error surfaces.
func TestStore_ConcurrentProcesses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	first := open(t, path)
	ctx := t.Context()
	if err := first.PutUser(ctx, "a", ""); err != nil {
		t.Fatal(err)
	}
	if err := first.PutDocument(ctx, hub.Document{ID: "d", User: "a"}); err != nil {
		t.Fatal(err)
	}
	stores := []*Store{first, open(t, path)}

	const n = 50
	var wg sync.WaitGroup
	errs := make(chan error, 2*n)
	for _, s := range stores {
		wg.Go(func() {
			for range n {
				errs <- s.WithTx(ctx, func(tx *Store) error { return increment(ctx, tx) })
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := get(first.Tokens(ctx, "a", "d")).must(t)["n"]; got != 2*n {
		t.Fatalf("counter = %d, want %d", got, 2*n)
	}
}

func increment(ctx context.Context, tx *Store) error {
	toks, err := tx.Tokens(ctx, "a", "d")
	if err != nil {
		return err
	}
	toks["n"]++
	return tx.PutTokens(ctx, "a", "d", toks)
}

// TestStore_TxPanicReleasesLock checks a panicking WithTx rolls back, so the
// write lock is released for the other process.
func TestStore_TxPanicReleasesLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	s, other := open(t, path), open(t, path)
	ctx := t.Context()
	func() {
		defer func() { _ = recover() }()
		_ = s.WithTx(ctx, func(*Store) error { panic("boom") })
	}()
	start := time.Now()
	if err := other.WithTx(ctx, func(tx *Store) error { return tx.PutUser(ctx, "a", "") }); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("second transaction waited %v for the lock", d)
	}
}

// TestStore_MigratesV1 starts from a database built by the v1 baseline, as on srv-1.
func TestStore_MigratesV1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO users (id) VALUES ('a');
		INSERT INTO libraries (user_id, id, position, name, sources, labels, status, sort)
		VALUES ('a', 'l', 0, 'L', '["readeck"]', '[]', 1, '[]')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second open finds version 7 and does nothing
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var v int
		if err := s.db.QueryRow("SELECT version FROM schema_version").Scan(&v); err != nil || v != 8 {
			t.Fatalf("schema_version = %d, %v", v, err)
		}
		if !get(s.LibrariesSeeded(t.Context(), "a")).must(t) {
			t.Fatal("existing user not marked seeded")
		}
		want := []hub.Library{{ID: "l", Name: "L", Sources: []string{"readeck"}, Labels: []string{}, Authors: []string{}, Series: []string{}, ExcludedLabels: []string{}, ExcludedSeries: []string{}, Status: hub.NotRead, Sort: []hub.SortKey{}}}
		if got := get(s.Libraries(t.Context(), "a")).must(t); !reflect.DeepEqual(got, want) {
			t.Fatalf("libraries: got %+v, want %+v", got, want)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStore_RefusesNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	s := open(t, path)
	if _, err := s.db.Exec("UPDATE schema_version SET version = 99"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "newer than this binary") {
		t.Fatalf("err = %v, want a newer schema error", err)
	}
}

func TestStore_RefusesInvalidSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	s := open(t, path)
	if _, err := s.db.Exec("UPDATE schema_version SET version = 0"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "is invalid") {
		t.Fatalf("err = %v, want an invalid schema error", err)
	}
}

func TestStore_LibraryMaxRoundTrip(t *testing.T) {
	s := newStore(t)
	libs := []hub.Library{{ID: "flux", Name: "Flux", Sources: []string{"miniflux"}, ExcludedLabels: []string{"hors-liseuse"}, ExcludedSeries: []string{"Fondation"}, Max: 50}}
	if err := s.PutLibraries(t.Context(), "a", libs); err != nil {
		t.Fatal(err)
	}
	if got := get(s.Libraries(t.Context(), "a")).must(t); !reflect.DeepEqual(got, libs) {
		t.Fatalf("libraries: got %+v, want %+v", got, libs)
	}
}

func TestStore_FileInUse(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	put := func(id reading.DocumentID, user reading.UserID, deleted bool) {
		t.Helper()
		if err := s.PutDocument(ctx, hub.Document{ID: id, User: user, Source: "miniflux", File: "f1", Deleted: deleted}); err != nil {
			t.Fatal(err)
		}
	}
	put("doc-a", "a", true)
	if get(s.FileInUse(ctx, "f1")).must(t) {
		t.Fatal("a deleted document counts")
	}
	put("doc-b", "b", false)
	if !get(s.FileInUse(ctx, "f1")).must(t) {
		t.Fatal("another user's live document does not count")
	}
	if get(s.FileInUse(ctx, "f2")).must(t) {
		t.Fatal("unknown file in use")
	}
}

// TestStore_MigratesV2 starts from srv-1's exact state: the v1 baseline, then migration v2.
func TestStore_MigratesV2(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{schema, migrations[0], `UPDATE schema_version SET version = 2`,
		`INSERT INTO users (id) VALUES ('a');
		INSERT INTO libraries (user_id, id, position, name, sources, labels, status, sort, max_count)
		VALUES ('a', 'flux', 0, 'Flux', '["miniflux"]', '[]', 1, '[]', 50);
		INSERT INTO devices (id, user_id, name, client_type, token_hash) VALUES ('dev1', 'a', 'Kobo', 'kobo', 'hash1');
		INSERT INTO applied_updates (device_id, update_id) VALUES ('dev1', 'u1')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	for range 2 {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var v int
		if err := s.db.QueryRow("SELECT version FROM schema_version").Scan(&v); err != nil || v != 8 {
			t.Fatalf("schema_version = %d, %v", v, err)
		}
		wantLibs := []hub.Library{{ID: "flux", Name: "Flux", Sources: []string{"miniflux"}, Labels: []string{}, Authors: []string{}, Series: []string{}, ExcludedLabels: []string{}, ExcludedSeries: []string{}, Status: hub.NotRead, Sort: []hub.SortKey{}, Max: 50}}
		if got := get(s.Libraries(ctx, "a")).must(t); !reflect.DeepEqual(got, wantLibs) {
			t.Fatalf("libraries: got %+v, want %+v", got, wantLibs)
		}
		wantDevs := []hub.DeviceInfo{{ID: "dev1", Name: "Kobo", Client: hub.Kobo}}
		if got := get(s.UserDevices(ctx, "a")).must(t); !reflect.DeepEqual(got, wantDevs) {
			t.Fatalf("devices: got %+v, want %+v", got, wantDevs)
		}
		if u, d, err := s.DeviceUser(ctx, "hash1"); err != nil || u != "a" || d != "dev1" {
			t.Fatalf("device user: %s %s %v", u, d, err)
		}
		if !get(s.UpdateApplied(ctx, "dev1", "u1")).must(t) {
			t.Fatal("applied update lost")
		}
		if !get(s.LibrariesSeeded(ctx, "a")).must(t) {
			t.Fatal("existing user not marked seeded")
		}
		already, err := hub.Seed(ctx, s, "a", []hub.Library{{ID: "other", Name: "Other", Sources: []string{"miniflux"}, Labels: []string{}, Status: hub.NotRead, Sort: []hub.SortKey{}, Max: 10}}, []string{"miniflux"})
		if err != nil || !already {
			t.Fatalf("seed after migration: already = %v, %v", already, err)
		}
		if got := get(s.Libraries(ctx, "a")).must(t); !reflect.DeepEqual(got, wantLibs) {
			t.Fatalf("libraries after seed: got %+v, want %+v", got, wantLibs)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStore_Seeded(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	if get(s.LibrariesSeeded(ctx, "a")).must(t) {
		t.Fatal("new user already seeded")
	}
	if err := s.MarkLibrariesSeeded(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if !get(s.LibrariesSeeded(ctx, "a")).must(t) {
		t.Fatal("user not seeded after marking")
	}
	if get(s.LibrariesSeeded(ctx, "b")).must(t) {
		t.Fatal("marking a seeded b")
	}
}

func TestStore_Sessions(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	exp := time.Unix(1_800_000_000, 0)
	if err := s.PutSession(ctx, "live", "a", exp); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSession(ctx, "old", "b", exp.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if u, err := s.SessionUser(ctx, "live", exp.Add(-time.Second)); err != nil || u != "a" {
		t.Fatalf("before expiry: %q %v", u, err)
	}
	if _, err := s.SessionUser(ctx, "live", exp); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("at expiry: %v", err)
	}
	if _, err := s.SessionUser(ctx, "nope", exp.Add(-time.Hour*2)); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	if err := s.DeleteExpiredSessions(ctx, exp.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionUser(ctx, "old", exp.Add(-2*time.Hour)); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("expired session kept: %v", err)
	}
	if u, err := s.SessionUser(ctx, "live", exp.Add(-time.Second)); err != nil || u != "a" {
		t.Fatalf("live session deleted: %q %v", u, err)
	}
	if err := s.DeleteSession(ctx, "unknown"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSession(ctx, "live"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionUser(ctx, "live", exp.Add(-time.Second)); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("deleted session: %v", err)
	}
}

func TestStore_DevicesScoped(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	t1, t2 := time.Unix(1_700_000_000, 0), time.Unix(1_700_000_100, 0)
	for _, d := range []struct {
		user  reading.UserID
		id    reading.DeviceID
		added time.Time
	}{{"a", "a2", t2}, {"a", "a1", t1}, {"b", "b1", t1}} {
		if err := s.PutDevice(ctx, d.user, d.id, "N"+string(d.id), hub.CrossPoint, "h-"+string(d.id), d.added); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.MarkUpdateApplied(ctx, "b1", "u1"); err != nil {
		t.Fatal(err)
	}
	want := []hub.DeviceInfo{
		{ID: "a1", Name: "Na1", Client: hub.CrossPoint, Added: t1},
		{ID: "a2", Name: "Na2", Client: hub.CrossPoint, Added: t2},
	}
	if got := get(s.UserDevices(ctx, "a")).must(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("a's devices: got %+v, want %+v", got, want)
	}

	if err := s.DeleteDevice(ctx, "a", "b1"); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("a deletes b's device: %v", err)
	}
	if err := s.DeleteDevice(ctx, "a", "missing"); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("missing device: %v", err)
	}
	if len(get(s.UserDevices(ctx, "b")).must(t)) != 1 {
		t.Fatal("b's device deleted by a")
	}
	if err := s.DeleteDevice(ctx, "b", "b1"); err != nil {
		t.Fatal(err)
	}
	if len(get(s.UserDevices(ctx, "b")).must(t)) != 0 {
		t.Fatal("b's device kept")
	}
	if get(s.UpdateApplied(ctx, "b1", "u1")).must(t) {
		t.Fatal("applied updates of the deleted device kept")
	}

	seen := time.Unix(1_700_000_500, 0)
	if err := s.TouchDevice(ctx, "a1", seen); err != nil {
		t.Fatal(err)
	}
	if err := s.TouchDevice(ctx, "unknown", seen); err != nil {
		t.Fatal(err)
	}
	if got := get(s.UserDevices(ctx, "a")).must(t)[0]; !got.LastSync.Equal(seen) {
		t.Fatalf("last sync = %v, want %v", got.LastSync, seen)
	}

	if err := s.PutDevice(ctx, "a", "a1", "Renamed", hub.Kobo, "h-new", t2); err != nil {
		t.Fatal(err)
	}
	if got := get(s.UserDevices(ctx, "a")).must(t)[0]; got.ID != "a1" || !got.Added.Equal(t1) || got.Name != "Renamed" {
		t.Fatalf("after second put: %+v, want a1 added at %v", got, t1)
	}
	if err := s.PutDevice(ctx, "a", "a0", "Old", hub.Kobo, "h-a0", time.Time{}); err != nil {
		t.Fatal(err)
	}
	devs := get(s.UserDevices(ctx, "a")).must(t)
	if devs[0].ID != "a0" || !devs[0].Added.IsZero() {
		t.Fatalf("zero added: %+v", devs)
	}
}

// TestStore_MigratesV3 starts from srv-1's state before slice 3: v3, with a document.
func TestStore_MigratesV3(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{schema, migrations[0], migrations[1], `UPDATE schema_version SET version = 3`,
		`INSERT INTO users (id) VALUES ('a');
		INSERT INTO libraries (user_id, id, position, name, sources, labels, status, sort, max_count) VALUES ('a', 'l', 0, 'L', '["readeck"]', '[]', 0, '[]', 0);
		INSERT INTO documents (id, user_id, source, upstream_id, title, site, lang, description, authors, labels, added_at, file, file_size, deleted)
		VALUES ('d', 'a', 'readeck', 'up', 'T', '', '', '', '[]', '[]', '2026-11-29T10:00:00Z', 'f1', 42, 0)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	want := hub.Document{ID: "d", User: "a", Source: "readeck", UpstreamID: "up", Title: "T",
		Authors: []string{}, Labels: []string{}, AddedAt: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC), File: "f1", FileSize: 42}
	for range 2 { // the second open finds version 7 and does nothing
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var v int
		if err := s.db.QueryRow("SELECT version FROM schema_version").Scan(&v); err != nil || v != 8 {
			t.Fatalf("schema_version = %d, %v", v, err)
		}
		got, ok, err := s.Document(t.Context(), "a", "d")
		if err != nil || !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("document: got %+v %v %v, want %+v", got, ok, err, want)
		}
		if libs := get(s.Libraries(t.Context(), "a")).must(t); len(libs) != 1 || len(libs[0].ExcludedLabels) != 0 {
			t.Fatalf("libraries: %+v", libs)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStore_FileTagRoundTrip(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	if err := s.PutDocument(ctx, hub.Document{ID: "doc-a", User: "a", Source: "bookorbit", FileTag: "12:3456"}); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := s.Document(ctx, "a", "doc-a"); err != nil || !ok || got.FileTag != "12:3456" {
		t.Fatalf("file tag = %q, %v %v", got.FileTag, ok, err)
	}
}

func TestStore_SpineRoundTrip(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	if got, err := s.Spine(ctx, "v1"); err != nil || !reflect.DeepEqual(got, reading.Spine{File: "v1"}) {
		t.Fatalf("missing spine: %+v, %v", got, err)
	}
	sp := reading.Spine{File: "v1", Docs: []reading.SpineDoc{{Hash: "a", TextLen: 100}, {Hash: "b", TextLen: 300}}}
	if err := s.PutSpine(ctx, sp); err != nil {
		t.Fatal(err)
	}
	other := reading.Spine{File: "v1", Docs: []reading.SpineDoc{{Hash: "x", TextLen: 1}, {Hash: "y", TextLen: 2}, {Hash: "z", TextLen: 3}}}
	if err := s.PutSpine(ctx, other); err != nil { // a version's spine never changes: no-op
		t.Fatal(err)
	}
	got, err := s.Spine(ctx, "v1")
	if err != nil || !reflect.DeepEqual(got, sp) {
		t.Fatalf("spine: got %+v %v, want %+v", got, err, sp)
	}
}

// TestStore_MigratesV4 starts from srv-1's state before the poll statuses: v4, with a cursor.
func TestStore_MigratesV4(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{schema, migrations[0], migrations[1], migrations[2], `UPDATE schema_version SET version = 4`,
		`INSERT INTO users (id) VALUES ('a');
		INSERT INTO cursors (user_id, source, time, retry) VALUES ('a', 'readeck', '2026-11-29T10:00:00Z', '["x"]')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second open finds version 7 and does nothing
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var v int
		if err := s.db.QueryRow("SELECT version FROM schema_version").Scan(&v); err != nil || v != 8 {
			t.Fatalf("schema_version = %d, %v", v, err)
		}
		cur, retry, err := s.Cursor(t.Context(), "a", "readeck")
		if err != nil || !cur.Equal(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)) || !slices.Equal(retry, []string{"x"}) {
			t.Fatalf("cursor: %v %v %v", cur, retry, err)
		}
		if sts := get(s.PollStatuses(t.Context(), "a")).must(t); len(sts) != 0 {
			t.Fatalf("statuses: %+v", sts)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStore_PollStatusRoundTrip(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	at := func(m int) time.Time { return time.Date(2026, 11, 30, 10, m, 0, 0, time.UTC) }
	want := func(step string, st ...hub.PollStatus) {
		t.Helper()
		got := get(s.PollStatuses(ctx, "a")).must(t)
		if len(got) != len(st) {
			t.Fatalf("%s: got %+v, want %+v", step, got, st)
		}
		for i := range st {
			if got[i].Source != st[i].Source || !got[i].LastSuccess.Equal(st[i].LastSuccess) ||
				!got[i].ErrorSince.Equal(st[i].ErrorSince) || got[i].Error != st[i].Error {
				t.Fatalf("%s: got %+v, want %+v", step, got, st)
			}
		}
	}
	if err := s.PutPollError(ctx, "a", "miniflux", at(1), "down"); err != nil {
		t.Fatal(err)
	}
	want("first poll failed", hub.PollStatus{Source: "miniflux", ErrorSince: at(1), Error: "down"})
	if err := s.PutPollSuccess(ctx, "a", "miniflux", at(2)); err != nil {
		t.Fatal(err)
	}
	if err := s.PutPollSuccess(ctx, "a", "readeck", at(2)); err != nil {
		t.Fatal(err)
	}
	want("success clears the error", hub.PollStatus{Source: "miniflux", LastSuccess: at(2)}, hub.PollStatus{Source: "readeck", LastSuccess: at(2)})
	if err := s.PutPollError(ctx, "a", "readeck", at(3), "e1"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutPollError(ctx, "a", "readeck", at(4), "e2"); err != nil {
		t.Fatal(err)
	}
	want("failures keep the success and the first failure", hub.PollStatus{Source: "miniflux", LastSuccess: at(2)},
		hub.PollStatus{Source: "readeck", LastSuccess: at(2), ErrorSince: at(3), Error: "e2"})
	if sts := get(s.PollStatuses(ctx, "b")).must(t); len(sts) != 0 {
		t.Fatalf("user b sees %+v", sts)
	}
}

// TestStore_MigratesV5 starts from srv-1's state before the groups: v5, with a collection and a document.
func TestStore_MigratesV5(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{schema, migrations[0], migrations[1], migrations[2], migrations[3], `UPDATE schema_version SET version = 5`,
		`INSERT INTO users (id) VALUES ('a');
		INSERT INTO libraries (user_id, id, position, name, sources, labels, excluded_labels, status, sort, max_count)
		VALUES ('a', 'l', 0, 'L', '["bookorbit"]', '["x"]', '[]', 1, '[]', 0);
		INSERT INTO documents (id, user_id, source, upstream_id, title, site, lang, description, authors, labels, added_at, file, file_size, deleted, file_tag)
		VALUES ('d', 'a', 'bookorbit', 'up', 'T', '', '', '', '["Leblanc"]', '[]', '2026-11-29T10:00:00Z', 'f1', 42, 0, 'tag')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	wantDoc := hub.Document{ID: "d", User: "a", Source: "bookorbit", UpstreamID: "up", Title: "T",
		Authors: []string{"Leblanc"}, Labels: []string{}, AddedAt: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC),
		File: "f1", FileSize: 42, FileTag: "tag"}
	wantLibs := []hub.Library{{ID: "l", Name: "L", Sources: []string{"bookorbit"}, Labels: []string{"x"},
		Authors: []string{}, Series: []string{}, ExcludedLabels: []string{}, ExcludedSeries: []string{}, Status: hub.NotRead, Sort: []hub.SortKey{}}}
	for range 2 { // the second open finds version 7 and does nothing
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var v int
		if err := s.db.QueryRow("SELECT version FROM schema_version").Scan(&v); err != nil || v != 8 {
			t.Fatalf("schema_version = %d, %v", v, err)
		}
		if got := get(s.Libraries(ctx, "a")).must(t); !reflect.DeepEqual(got, wantLibs) {
			t.Fatalf("libraries: got %+v, want %+v", got, wantLibs)
		}
		got, ok, err := s.Document(ctx, "a", "d")
		if err != nil || !ok || !reflect.DeepEqual(got, wantDoc) {
			t.Fatalf("document: got %+v %v %v, want %+v", got, ok, err, wantDoc)
		}
		if gs := get(s.Groups(ctx, "a")).must(t); len(gs) != 0 {
			t.Fatalf("groups: %+v", gs)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// TestStore_MigratesV6 starts from srv-1's state before status sets: v6, with
// « Toutes » (0) and « Pas encore lues » (1) collections and group templates.
func TestStore_MigratesV6(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	// The templates as v6 wrote them: json.Marshal of a hub.Library.
	tpl := func(status int) string {
		return `{"ID":"","Name":"","Group":"","Sources":["bookorbit"],"Labels":null,"Authors":null,"Series":null,` +
			`"ExcludedLabels":["perso"],"Status":` + strconv.Itoa(status) + `,"Sort":[{"Field":"series","Desc":true}],"Max":20}`
	}
	plain := `{"ID":"","Name":"","Group":"","Sources":null,"Labels":null,"Authors":null,"Series":null,"ExcludedLabels":null,"ExcludedSeries":null,"Status":0,"Sort":null,"Max":0}`
	for _, q := range []string{schema, migrations[0], migrations[1], migrations[2], migrations[3], migrations[4], `UPDATE schema_version SET version = 6`,
		`INSERT INTO users (id) VALUES ('a');
		INSERT INTO libraries (user_id, id, position, name, sources, labels, status, sort)
		VALUES ('a', 'all', 0, 'Toutes', '["bookorbit"]', '[]', 0, '[]'), ('a', 'notread', 1, 'Pas lues', '["bookorbit"]', '[]', 1, '[]');
		INSERT INTO library_groups (user_id, id, position, name, repeat_by, template)
		VALUES ('a', 'all', 0, 'Toutes', 'series', '` + tpl(0) + `'), ('a', 'notread', 1, 'Pas lues', 'author', '` + tpl(1) + `'),
		('a', 'plain', 2, 'Main', '', '` + plain + `')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	lib := func(id hub.LibraryID, name string, st hub.StatusFilter) hub.Library {
		return hub.Library{ID: id, Name: name, Sources: []string{"bookorbit"}, Labels: []string{}, Authors: []string{}, Series: []string{},
			ExcludedLabels: []string{}, ExcludedSeries: []string{}, Status: st, Sort: []hub.SortKey{}}
	}
	wantLibs := []hub.Library{lib("all", "Toutes", hub.AllStatuses), lib("notread", "Pas lues", hub.NotRead)}
	wantLibs[1].Position = 1
	template := func(st hub.StatusFilter) hub.Library {
		return hub.Library{Sources: []string{"bookorbit"}, ExcludedLabels: []string{"perso"}, Status: st,
			Sort: []hub.SortKey{{Field: hub.SortSeries, Desc: true}}, Max: 20}
	}
	wantGroups := []hub.Group{
		{ID: "all", Name: "Toutes", Repeat: &hub.Repeat{By: hub.RepeatSeries, Template: template(hub.AllStatuses)}},
		{ID: "notread", Name: "Pas lues", Repeat: &hub.Repeat{By: hub.RepeatAuthor, Template: template(hub.NotRead)}, Position: 1},
		{ID: "plain", Name: "Main", Position: 2},
	}
	for range 2 { // the second open finds version 7 and converts nothing again
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var v int
		if err := s.db.QueryRow("SELECT version FROM schema_version").Scan(&v); err != nil || v != 8 {
			t.Fatalf("schema_version = %d, %v", v, err)
		}
		if got := get(s.Libraries(ctx, "a")).must(t); !reflect.DeepEqual(got, wantLibs) {
			t.Fatalf("libraries: got %+v, want %+v", got, wantLibs)
		}
		got := get(s.Groups(ctx, "a")).must(t)
		if len(got) != len(wantGroups) {
			t.Fatalf("groups: got %+v", got)
		}
		for i := range got {
			if !reflect.DeepEqual(got[i], wantGroups[i]) {
				t.Fatalf("group %d: got %+v %+v, want %+v %+v", i, got[i], got[i].Repeat, wantGroups[i], wantGroups[i].Repeat)
			}
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStore_GroupsRoundTrip(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	groups := []hub.Group{
		{ID: "romans", Name: "Romans"},
		{ID: "series", Name: "Séries", Repeat: &hub.Repeat{By: hub.RepeatSeries, Template: hub.Library{
			Sources: []string{"bookorbit"}, Labels: []string{"roman"}, ExcludedLabels: []string{"perso"},
			Authors: []string{"Leblanc"}, Series: []string{"Arsène Lupin"}, Status: hub.NotRead,
			Sort: []hub.SortKey{{Field: hub.SortSeries}, {Field: hub.SortAuthor, Desc: true}}, Max: 20,
		}}},
	}
	if err := s.PutGroups(ctx, "a", groups); err != nil {
		t.Fatal(err)
	}
	if got := get(s.Groups(ctx, "a")).must(t); !reflect.DeepEqual(got, groups) {
		t.Fatalf("groups: got %+v, want %+v", got, groups)
	}
	if gs := get(s.Groups(ctx, "b")).must(t); len(gs) != 0 {
		t.Fatalf("user b sees %+v", gs)
	}
	if err := s.PutGroups(ctx, "a", groups[1:]); err != nil { // replaces
		t.Fatal(err)
	}
	if got := get(s.Groups(ctx, "a")).must(t); !reflect.DeepEqual(got, groups[1:]) {
		t.Fatalf("groups after replace: got %+v, want %+v", got, groups[1:])
	}
}

func TestStore_LibraryGroupAndFiltersRoundTrip(t *testing.T) {
	s := newStore(t)
	libs := []hub.Library{{ID: "lupin", Name: "Lupin", Group: "romans", Sources: []string{"bookorbit"},
		Authors: []string{"Leblanc", "Doyle"}, Series: []string{"Arsène Lupin"}}}
	if err := s.PutLibraries(t.Context(), "a", libs); err != nil {
		t.Fatal(err)
	}
	if got := get(s.Libraries(t.Context(), "a")).must(t); !reflect.DeepEqual(got, libs) {
		t.Fatalf("libraries: got %+v, want %+v", got, libs)
	}
}

func TestStore_DocumentSeriesRoundTrip(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	d := hub.Document{ID: "doc-a", User: "a", Source: "bookorbit"} // already exists: the upsert path
	if err := s.PutDocument(ctx, d); err != nil {
		t.Fatal(err)
	}
	d.Series, d.SeriesIndex = "Arsène Lupin", 2.5
	if err := s.PutDocument(ctx, d); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Document(ctx, "a", "doc-a")
	if err != nil || !ok || got.Series != "Arsène Lupin" || got.SeriesIndex != 2.5 {
		t.Fatalf("document: %+v %v %v", got, ok, err)
	}
}

func TestStore_PositionsRoundTrip(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	lib := func(id hub.LibraryID, pos int) hub.Library {
		return hub.Library{ID: id, Name: string(id), Position: pos}
	}
	if err := s.PutLibraries(ctx, "a", []hub.Library{lib("p", 5), lib("q", 2), lib("r", 2)}); err != nil {
		t.Fatal(err)
	}
	if got, want := get(s.Libraries(ctx, "a")).must(t), []hub.Library{lib("q", 2), lib("r", 2), lib("p", 5)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("libraries: got %+v, want %+v", got, want)
	}
	groups := []hub.Group{{ID: "g", Name: "G", Position: 1}, {ID: "h", Name: "H"}}
	if err := s.PutGroups(ctx, "a", groups); err != nil {
		t.Fatal(err)
	}
	if got, want := get(s.Groups(ctx, "a")).must(t), []hub.Group{groups[1], groups[0]}; !reflect.DeepEqual(got, want) {
		t.Fatalf("groups: got %+v, want %+v", got, want)
	}
	zero := []hub.Library{lib("z", 0), lib("y", 0), lib("x", 0)}
	if err := s.PutLibraries(ctx, "a", zero); err != nil {
		t.Fatal(err)
	}
	if got := get(s.Libraries(ctx, "a")).must(t); !reflect.DeepEqual(got, zero) {
		t.Fatalf("all-zero libraries: got %+v, want %+v", got, zero)
	}
}
