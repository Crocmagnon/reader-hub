package hub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

var srcLib = Library{ID: "src", Name: "Src", Sources: []string{"src"}, Status: NotRead,
	Sort: []SortKey{{Field: SortAdded, Desc: true}}}

// syncFixture holds a store with alice's library and one document, "d1", in its initial state.
func syncFixture(t *testing.T) (*fakeStore, *SyncService) {
	t.Helper()
	store := newFakeStore()
	ctx := t.Context()
	must(t, store.PutLibraries(ctx, "alice", []Library{srcLib}))
	addDoc(t, store, doc("d1", "First", 0))
	return store, NewSyncService(store.tx(), fakeFiles{}, nil)
}

func addDoc(t *testing.T, store *fakeStore, d Document) {
	t.Helper()
	must(t, store.PutDocument(t.Context(), d))
	must(t, store.PutState(t.Context(), d.User, d.ID, reading.NewState(d.File)))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func pos(t *testing.T, f float64) reading.Position {
	t.Helper()
	p, err := reading.NewPosition(1, "f-d1", 0, f, false)
	must(t, err)
	return p
}

func setPosition(t *testing.T, id reading.UpdateID, d reading.DocumentID, f float64, base int64, prev reading.UpdateID) DeviceUpdate {
	t.Helper()
	return DeviceUpdate{DocumentID: d, Update: reading.Update{ID: id, Cycle: reading.CycleRef{Number: 1},
		Kind: reading.SetPosition, Position: pos(t, f), BaseRev: base, PrevWriteID: prev}}
}

func doSync(t *testing.T, svc *SyncService, user reading.UserID, device reading.DeviceID, updates ...DeviceUpdate) Manifest {
	t.Helper()
	m, err := svc.Sync(t.Context(), user, device, SyncRequest{Updates: updates})
	must(t, err)
	return m
}

func stateOf(t *testing.T, store *fakeStore, user reading.UserID, d reading.DocumentID) reading.State {
	t.Helper()
	s, err := store.State(t.Context(), user, d)
	must(t, err)
	return s
}

func pending(t *testing.T, store *fakeStore, user reading.UserID) []OutboundEntry {
	t.Helper()
	out, err := store.PendingOutbound(t.Context(), user)
	must(t, err)
	return out
}

func TestSync_AppliesInOrderAndBuildsManifest(t *testing.T) {
	store, svc := syncFixture(t)
	addDoc(t, store, doc("d2", "Second", 1))

	u1 := setPosition(t, "u1", "d1", 0.5, 0, "")
	u1.Writer = reading.Writer{Kind: reading.Source, ID: "readeck"} // a client-declared writer is never trusted
	m := doSync(t, svc, "alice", "kobo",
		u1,
		DeviceUpdate{DocumentID: "d1", Update: reading.Update{ID: "u2", Cycle: reading.CycleRef{Number: 1}, Kind: reading.MarkRead}},
	)

	s := stateOf(t, store, "alice", "d1")
	if s.Status() != reading.Read || s.Position().Fraction() != 0.5 {
		t.Fatalf("state = %v at %v, want read at 0.5", s.Status(), s.Position().Fraction())
	}
	if want := (reading.Writer{Kind: reading.Device, ID: "kobo"}); s.PositionWriter() != want {
		t.Fatalf("writer = %v, want %v", s.PositionWriter(), want)
	}
	if !m.Complete || m.Count != len(m.Documents) {
		t.Fatalf("complete = %v, count = %d, documents = %d", m.Complete, m.Count, len(m.Documents))
	}
	if len(m.Libraries) != 1 || m.Libraries[0].ID != "src" {
		t.Fatalf("libraries = %v", m.Libraries)
	}
	// d1 is read and the library holds not-read documents only.
	if len(m.Documents) != 1 || m.Documents[0].Doc.ID != "d2" || m.Documents[0].Ranks["src"] != 0 {
		t.Fatalf("documents = %+v, want d2 alone at rank 0", m.Documents)
	}
	if m.Documents[0].State.Status() != reading.Unread {
		t.Fatalf("d2 state = %v", m.Documents[0].State.Status())
	}
}

func TestSync_ResendAfterLostAnswer(t *testing.T) {
	store, svc := syncFixture(t)
	// The device read to 0.3, then went back to 0.2: replaying u1 alone would move it forward again.
	queue := []DeviceUpdate{
		setPosition(t, "u1", "d1", 0.3, 0, ""),
		setPosition(t, "u2", "d1", 0.2, 0, "u1"),
	}

	doSync(t, svc, "alice", "kobo", queue...)
	first := stateOf(t, store, "alice", "d1")
	doSync(t, svc, "alice", "kobo", queue...) // the answer was lost: same queue again
	if again := stateOf(t, store, "alice", "d1"); again != first {
		t.Fatalf("resend changed the state: %+v, then %+v", first, again)
	}

	// The device never learned rev 2, but continues its own write: moving back is accepted.
	doSync(t, svc, "alice", "kobo", setPosition(t, "u3", "d1", 0.1, 0, "u2"))
	s := stateOf(t, store, "alice", "d1")
	if s.Position().Fraction() != 0.1 || s.PositionRev() != 3 || s.PositionWriteID() != "u3" {
		t.Fatalf("position = %v rev %d write %q, want 0.1 rev 3 write u3",
			s.Position().Fraction(), s.PositionRev(), s.PositionWriteID())
	}
}

func TestSync_UpdateForDeletedDocument(t *testing.T) {
	store, svc := syncFixture(t)
	gone := doc("d1", "First", 0)
	gone.Deleted = true
	must(t, store.PutDocument(t.Context(), gone))

	m := doSync(t, svc, "alice", "kobo", setPosition(t, "u1", "d1", 0.4, 0, ""))

	if f := stateOf(t, store, "alice", "d1").Position().Fraction(); f != 0.4 {
		t.Fatalf("position = %v, want 0.4", f)
	}
	if len(m.Documents) != 0 || m.Count != 0 || !m.Complete {
		t.Fatalf("manifest = %+v, want complete and empty", m)
	}
}

func TestSync_QueuesOutbound(t *testing.T) {
	store, svc := syncFixture(t)
	gone := doc("d2", "Gone", 1)
	gone.Deleted = true
	addDoc(t, store, gone)

	doSync(t, svc, "alice", "kobo",
		setPosition(t, "u1", "d1", 0.3, 0, ""),
		setPosition(t, "u2", "d1", 0.4, 1, "u1"),
		setPosition(t, "u3", "d2", 0.5, 0, ""),
	)

	out := pending(t, store, "alice")
	if len(out) != 1 || out[0].Doc != "d1" {
		t.Fatalf("outbound = %v, want d1 once", out)
	}
}

func TestSync_OtherUsersDocumentIgnored(t *testing.T) {
	store, svc := syncFixture(t)
	before := stateOf(t, store, "alice", "d1")

	doSync(t, svc, "bob", "bob-kobo", setPosition(t, "u1", "d1", 0.7, 0, ""))
	m := doSync(t, svc, "bob", "bob-kobo", setPosition(t, "u1", "d1", 0.7, 0, "")) // resend

	if after := stateOf(t, store, "alice", "d1"); after != before {
		t.Fatalf("alice's state changed: %+v", after)
	}
	applied, err := store.UpdateApplied(t.Context(), "bob-kobo", "u1")
	must(t, err)
	if !applied {
		t.Fatal("update not marked applied")
	}
	if len(pending(t, store, "alice")) != 0 || len(m.Documents) != 0 {
		t.Fatalf("bob's sync leaked alice's document: manifest %+v", m)
	}
}

func TestSync_FileOnlyForOwner(t *testing.T) {
	store := newFakeStore()
	files := fakeFiles{}
	v, _, err := files.Put(strings.NewReader("epub"))
	must(t, err)
	d := doc("d1", "First", 0)
	d.File = v
	addDoc(t, store, d)
	svc := NewSyncService(store.tx(), files, nil)

	f, err := svc.File(t.Context(), "alice", v)
	must(t, err)
	b, err := io.ReadAll(f)
	must(t, err)
	must(t, f.Close())
	if string(b) != "epub" {
		t.Fatalf("file = %q", b)
	}

	if _, err := svc.File(t.Context(), "bob", v); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob's File error = %v, want ErrNotFound", err)
	}
}

func TestSync_TokensReturned(t *testing.T) {
	_, svc := syncFixture(t)

	m := doSync(t, svc, "alice", "kobo", DeviceUpdate{DocumentID: "d1", Update: reading.Update{ID: "u1",
		Cycle: reading.CycleRef{Number: 1}, Kind: reading.MarkUnread, NewCycleToken: "T"}})

	if len(m.Tokens) != 1 || m.Tokens["T"] != 2 {
		t.Fatalf("tokens = %v, want T: 2", m.Tokens)
	}
}

func TestSync_TouchesDevice(t *testing.T) {
	store, svc := syncFixture(t)
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	must(t, store.PutDevice(t.Context(), "alice", "kobo", "Kobo", Kobo, "h", time.Time{}))
	doSync(t, svc, "alice", "kobo")
	devs, err := store.UserDevices(t.Context(), "alice")
	must(t, err)
	if len(devs) != 1 || !devs[0].LastSync.Equal(now) {
		t.Fatalf("devices = %+v, want last sync %v", devs, now)
	}
}

// versionsFixture holds d1 on v2 ("a,x,b"), and the spines of v1 ("a,b") and v2.
func versionsFixture(t *testing.T) (*fakeStore, *SyncService) {
	t.Helper()
	store := newFakeStore()
	d := doc("d1", "First", 0)
	d.File = "v2"
	addDoc(t, store, d)
	must(t, store.PutSpine(t.Context(), reading.Spine{File: "v1", Docs: []reading.SpineDoc{{Hash: "a", TextLen: 100}, {Hash: "b", TextLen: 100}}}))
	must(t, store.PutSpine(t.Context(), reading.Spine{File: "v2", Docs: []reading.SpineDoc{{Hash: "a", TextLen: 100}, {Hash: "x", TextLen: 50}, {Hash: "b", TextLen: 100}}}))
	return store, NewSyncService(store.tx(), fakeFiles{}, nil)
}

func positionUpdate(t *testing.T, file reading.FileVersion, spine int, f float64) DeviceUpdate {
	t.Helper()
	p, err := reading.NewPosition(1, file, spine, f, false)
	must(t, err)
	return DeviceUpdate{DocumentID: "d1", Update: reading.Update{ID: "u1", Cycle: reading.CycleRef{Number: 1},
		Kind: reading.SetPosition, Position: p}}
}

func TestSync_PositionFromOlderVersionTranslated(t *testing.T) {
	store, svc := versionsFixture(t)
	doSync(t, svc, "alice", "kobo", positionUpdate(t, "v1", 1, 0.3))
	if p := stateOf(t, store, "alice", "d1").Position(); p.File() != "v2" || p.Spine() != 2 || p.Fraction() != 0.3 || p.Approximate() {
		t.Fatalf("%+v", p)
	}
}

func TestSync_PositionUnknownVersionAppliedAsIs(t *testing.T) {
	store, svc := versionsFixture(t)
	doSync(t, svc, "alice", "kobo", positionUpdate(t, "vX", 1, 0.3))
	if p := stateOf(t, store, "alice", "d1").Position(); p.File() != "vX" || p.Spine() != 1 || p.Fraction() != 0.3 {
		t.Fatalf("%+v", p)
	}
}

var byLabel = Group{ID: "veille", Name: "Veille", Repeat: &Repeat{By: RepeatLabel,
	Template: Library{Sources: []string{"src"}, Status: NotRead}}}

func TestSync_ManifestExpandsGroups(t *testing.T) {
	store, svc := syncFixture(t)
	must(t, store.PutGroups(t.Context(), "alice", []Group{byLabel}))
	addDoc(t, store, doc("d2", "Second", 1, "go"))
	addDoc(t, store, doc("d3", "Third", 2, "ci/cd", "go"))

	m := doSync(t, svc, "alice", "kobo")
	var ids []LibraryID
	for _, l := range m.Libraries {
		ids = append(ids, l.ID)
	}
	if want := []LibraryID{"src", "veille:ci/cd", "veille:go"}; !slices.Equal(ids, want) {
		t.Fatalf("libraries = %v, want %v", ids, want)
	}
	ranks := map[reading.DocumentID]map[LibraryID]int{}
	for _, d := range m.Documents {
		ranks[d.Doc.ID] = d.Ranks
	}
	if r := ranks["d3"]; len(r) != 3 || r["veille:ci/cd"] != 0 || r["veille:go"] != 1 {
		t.Errorf("d3 ranks = %v", r)
	}
	if r := ranks["d2"]; len(r) != 2 || r["veille:go"] != 0 {
		t.Errorf("d2 ranks = %v", r)
	}
	if len(m.Groups) != 1 || m.Groups[0].ID != "veille" {
		t.Errorf("groups = %+v", m.Groups)
	}
}

func TestSync_EmptyGroupNotSent(t *testing.T) {
	store, svc := syncFixture(t)
	ctx := t.Context()
	plain := Group{ID: "plain", Name: "Plain"}
	must(t, store.PutGroups(ctx, "alice", []Group{plain, byLabel}))
	addDoc(t, store, doc("d2", "Second", 1, "go"))
	must(t, store.PutState(ctx, "alice", "d2", statusState(t, reading.Read)))

	if m := doSync(t, svc, "alice", "kobo"); len(m.Groups) != 0 {
		t.Fatalf("groups = %+v, want none", m.Groups)
	}

	// A hand-made collection in the plain group, even an empty one, sends it.
	empty := Library{Status: AllStatuses, ID: "empty", Name: "Empty", Group: "plain", Sources: []string{"src"}, Labels: []string{"none"}}
	must(t, store.PutLibraries(ctx, "alice", []Library{srcLib, empty}))
	if m := doSync(t, svc, "alice", "kobo"); len(m.Groups) != 1 || m.Groups[0].ID != "plain" {
		t.Fatalf("groups = %+v, want plain", m.Groups)
	}
}

// fakeSaver saves links for alice only; errs answers some URLs with an error.
type fakeSaver struct {
	saved []string
	errs  map[string]error
}

func (f *fakeSaver) SaveURL(_ context.Context, user reading.UserID, url string) error {
	if user != "alice" {
		return ErrNotConfigured
	}
	if err := f.errs[url]; err != nil {
		return err
	}
	f.saved = append(f.saved, url)
	return nil
}

func TestSync_Saves(t *testing.T) {
	store, _ := syncFixture(t)
	saver := &fakeSaver{errs: map[string]error{
		"https://bad.example/":  fmt.Errorf("readeck: status 422: %w", ErrRejected),
		"https://down.example/": errors.New("readeck: status 503"),
	}}
	svc := NewSyncService(store.tx(), fakeFiles{}, saver)
	req := SyncRequest{Saves: []SaveRequest{
		{ID: "s1", URL: "https://ok.example/a"},
		{ID: "s2", URL: "ftp://ok.example/a"},
		{ID: "s3", URL: "https://bad.example/"},
		{ID: "", URL: "https://ok.example/no-id"}, // cannot be acknowledged: never saved
		{ID: "s1", URL: "https://ok.example/dup"}, // the same ID twice: the first one only
		{ID: "s5", URL: "http://ok.example/b"},
		{ID: "s6", URL: "https:///no-host"},
		{ID: "s7", URL: "https://down.example/"}, // transient: not acknowledged, the device retries
		{ID: "s8", URL: "https://ok.example/c"},  // after a transient failure: left for the next sync
	}}
	m, err := svc.Sync(t.Context(), "alice", "kobo", req)
	must(t, err)
	want := []SaveResult{
		{ID: "s1"},
		{ID: "s2", Error: "Lien non pris en charge"},
		{ID: "s3", Error: "Readeck a refusé le lien"},
		{ID: "s5"},
		{ID: "s6", Error: "Lien non pris en charge"},
	}
	if !slices.Equal(m.Saves, want) {
		t.Fatalf("saves = %+v, want %+v", m.Saves, want)
	}
	if want := []string{"https://ok.example/a", "http://ok.example/b"}; !slices.Equal(saver.saved, want) {
		t.Fatalf("saved = %v, want %v", saver.saved, want)
	}
	if !m.Complete || len(m.Libraries) != 1 {
		t.Fatalf("manifest = %+v", m)
	}

	m, err = svc.Sync(t.Context(), "bob", "x4", SyncRequest{Saves: []SaveRequest{{ID: "b1", URL: "https://ok.example/"}}})
	must(t, err)
	if want := []SaveResult{{ID: "b1", Error: "Readeck n'est pas configuré"}}; !slices.Equal(m.Saves, want) {
		t.Fatalf("bob's saves = %+v, want %+v", m.Saves, want)
	}
}

func TestSync_SavesWithoutSaver(t *testing.T) {
	_, svc := syncFixture(t) // no saver
	m, err := svc.Sync(t.Context(), "alice", "kobo", SyncRequest{Saves: []SaveRequest{
		{ID: "s1", URL: "https://ok.example/"}, {ID: "s2", URL: "ftp://ok.example/"}}})
	must(t, err)
	if len(m.Saves) != 0 || !m.Complete {
		t.Fatalf("saves = %+v, complete %v; want none handled", m.Saves, m.Complete)
	}
}
