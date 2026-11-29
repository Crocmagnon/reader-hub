package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
	"github.com/Crocmagnon/reader-hub/internal/domain/upstream"
)

var (
	_ hub.Users     = (*Store)(nil)
	_ hub.Documents = (*Store)(nil)
	_ hub.States    = (*Store)(nil)
	_ hub.Devices   = (*Store)(nil)
	_ hub.Echoes    = (*Store)(nil)
	_ hub.Outbox    = (*Store)(nil)
	_ hub.Cursors   = (*Store)(nil)
	_ hub.SyncStore = (*Store)(nil)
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
	if err := s.db.QueryRow("SELECT version FROM schema_version").Scan(&v); err != nil || v != 2 {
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

	if err := s.PutDevice(ctx, "a", "dev1", "Kobo", "kobo", "hash1"); err != nil {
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
	for range 2 { // the second open finds version 2 and does nothing
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var v int
		if err := s.db.QueryRow("SELECT version FROM schema_version").Scan(&v); err != nil || v != 2 {
			t.Fatalf("schema_version = %d, %v", v, err)
		}
		want := []hub.Library{{ID: "l", Name: "L", Sources: []string{"readeck"}, Labels: []string{}, Status: hub.NotRead, Sort: []hub.SortKey{}}}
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
	libs := []hub.Library{{ID: "flux", Name: "Flux", Sources: []string{"miniflux"}, Max: 50}}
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
