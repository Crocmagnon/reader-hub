package hub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
	"github.com/Crocmagnon/reader-hub/internal/domain/upstream"
)

// testTranslator follows Readeck's main rules on "a=<0|1>;p=<0-100>" raws:
// archiving is read, unarchiving is unread, progress only moves forward.
type testTranslator struct{}

func encode(archived bool, progress int) upstream.Raw {
	a := 0
	if archived {
		a = 1
	}
	return upstream.Raw(fmt.Sprintf("a=%d;p=%d", a, progress))
}

func decode(r upstream.Raw) (archived bool, progress int) {
	var a int
	_, _ = fmt.Sscanf(string(r), "a=%d;p=%d", &a, &progress)
	return a == 1, progress
}

func (testTranslator) Gesture(prev, cur upstream.Raw) (upstream.Gesture, bool) {
	pa, pp := decode(prev)
	ca, cp := decode(cur)
	switch {
	case !pa && ca:
		return upstream.Gesture{Kind: upstream.Read}, true
	case pa && !ca:
		return upstream.Gesture{Kind: upstream.Unread}, true
	case cp > pp:
		return upstream.Gesture{Kind: upstream.Progress, Fraction: float64(cp) / 100}, true
	}
	return upstream.Gesture{}, false
}

func (testTranslator) Target(status reading.Status, fraction float64) upstream.Raw {
	switch status {
	case reading.Read:
		return encode(true, 100)
	case reading.Reading:
		return encode(false, min(max(int(fraction*100), 1), 99))
	}
	return encode(false, 0)
}

type bookmark struct {
	archived  bool
	progress  int
	notLoaded bool
	file      string // content of its file; "epub <id>" if empty
	fileTag   string
	series    string
	index     float64
}

type push struct {
	id                string
	confirmed, target upstream.Raw
}

// fakeSource is an in-memory Readeck-like source with its own clock.
type fakeSource struct {
	testTranslator
	name      string
	clock     time.Time
	bookmarks map[string]bookmark
	log       []Change
	sinces    []time.Time
	pushes    []push
	failItem  map[string]int // remaining failures per ID
	failPush  int
	downloads int
}

func newFakeSource() *fakeSource {
	return &fakeSource{name: "src", clock: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		bookmarks: map[string]bookmark{}, failItem: map[string]int{}}
}

// set stores a bookmark and logs its change.
func (s *fakeSource) set(id string, b bookmark) {
	s.clock = s.clock.Add(time.Minute)
	s.bookmarks[id] = b
	s.log = append(s.log, Change{ID: id, Time: s.clock})
}

func (s *fakeSource) remove(id string) {
	s.clock = s.clock.Add(time.Minute)
	delete(s.bookmarks, id)
	s.log = append(s.log, Change{ID: id, Time: s.clock, Deleted: true})
}

func (s *fakeSource) Name() string { return s.name }

// Changes returns the latest change of each record, like Readeck.
func (s *fakeSource) Changes(_ context.Context, since time.Time) ([]Change, error) {
	s.sinces = append(s.sinces, since)
	var out []Change
	for _, c := range s.log {
		if !c.Time.Before(since) {
			out = slices.DeleteFunc(out, func(o Change) bool { return o.ID == c.ID })
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *fakeSource) Item(_ context.Context, id string) (Item, error) {
	if s.failItem[id] > 0 {
		s.failItem[id]--
		return Item{}, errors.New("item unavailable")
	}
	b, ok := s.bookmarks[id]
	if !ok {
		return Item{}, ErrNotFound
	}
	return Item{ID: id, Title: "T " + id, Readable: !b.notLoaded, Raw: encode(b.archived, b.progress), FileTag: b.fileTag,
		Series: b.series, SeriesIndex: b.index}, nil
}

func (s *fakeSource) File(_ context.Context, id string) (io.ReadCloser, error) {
	s.downloads++
	content := s.bookmarks[id].file
	if content == "" {
		content = "epub " + id
	}
	return io.NopCloser(strings.NewReader(content)), nil
}

func (s *fakeSource) Push(_ context.Context, id string, confirmed, target upstream.Raw) error {
	if s.failPush > 0 {
		s.failPush--
		return errors.New("push failed")
	}
	s.pushes = append(s.pushes, push{id, confirmed, target})
	b := s.bookmarks[id]
	b.archived, b.progress = decode(target)
	s.set(id, b)
	return nil
}

func pollerFixture() (*fakeStore, *fakeSource, *Poller) {
	store := newFakeStore()
	return store, newFakeSource(), NewPoller(store.pollerTx(), fakeFiles{})
}

func cycle(t *testing.T, p *Poller, src Source) {
	t.Helper()
	must(t, p.Cycle(t.Context(), "alice", src))
}

func docID(id string) reading.DocumentID { return reading.DocumentIDFor("alice", "src", id) }

func echoOf(t *testing.T, store *fakeStore, id string) upstream.Echo {
	t.Helper()
	e, err := store.Echo(t.Context(), "alice", docID(id))
	must(t, err)
	return e
}

func TestPoller_FirstSightPushesNothing(t *testing.T) {
	store, src, p := pollerFixture()
	for i := range 300 {
		src.set(fmt.Sprint(i), bookmark{archived: true, progress: 100})
	}
	cycle(t, p, src)
	docs, err := store.Documents(t.Context(), "alice")
	must(t, err)
	if len(docs) != 300 {
		t.Fatalf("%d documents", len(docs))
	}
	for _, d := range docs {
		if s := stateOf(t, store, "alice", d.ID); s.Status() != reading.Read {
			t.Fatalf("%s: %v", d.UpstreamID, s.Status())
		}
		if d.Source != "src" || d.File == "" || d.Title != "T "+d.UpstreamID {
			t.Fatalf("%+v", d)
		}
	}
	if len(src.pushes) != 0 || len(pending(t, store, "alice")) != 0 {
		t.Fatalf("pushes %v, pending %v", src.pushes, pending(t, store, "alice"))
	}
}

func TestPoller_SkipsNotLoadedOrNoArticle(t *testing.T) {
	store, src, p := pollerFixture()
	src.set("1", bookmark{notLoaded: true})
	cycle(t, p, src)
	if _, found, _ := store.Document(t.Context(), "alice", docID("1")); found {
		t.Fatal("unreadable bookmark stored")
	}
}

func TestPoller_DeleteMarksDeleted(t *testing.T) {
	store, src, p := pollerFixture()
	src.set("1", bookmark{})
	cycle(t, p, src)
	must(t, store.QueueOutbound(t.Context(), "alice", docID("1")))
	src.remove("1")
	cycle(t, p, src)
	d, _, _ := store.Document(t.Context(), "alice", docID("1"))
	if !d.Deleted || len(pending(t, store, "alice")) != 0 {
		t.Fatalf("%+v, pending %v", d, pending(t, store, "alice"))
	}
}

func TestPoller_ReadableAgainAfterDelete(t *testing.T) {
	store, src, p := pollerFixture()
	src.set("1", bookmark{progress: 40})
	cycle(t, p, src)
	src.remove("1") // a spurious 404 would do the same
	cycle(t, p, src)
	src.set("1", bookmark{progress: 40})
	cycle(t, p, src)
	d, _, _ := store.Document(t.Context(), "alice", docID("1"))
	if d.Deleted {
		t.Fatal("still deleted")
	}
	if s := stateOf(t, store, "alice", docID("1")); s.Status() != reading.Reading || s.Position().Fraction() != 0.4 {
		t.Fatalf("%v at %v", s.Status(), s.Position().Fraction())
	}
	docs, err := store.Documents(t.Context(), "alice")
	must(t, err)
	if members := Members(Library{Status: AllStatuses, Sources: []string{"src"}}, docs, nil); len(members) != 1 {
		t.Fatalf("members %v", members)
	}
}

func TestPoller_ArchiveInReadeckMarksRead(t *testing.T) {
	store, src, p := pollerFixture()
	src.set("1", bookmark{progress: 30})
	cycle(t, p, src)
	src.set("1", bookmark{archived: true, progress: 30})
	cycle(t, p, src)
	if s := stateOf(t, store, "alice", docID("1")); s.Status() != reading.Read {
		t.Fatal(s.Status())
	}
	// The normalisation push sets read_progress 100.
	if len(src.pushes) != 1 || src.pushes[0].target != encode(true, 100) {
		t.Fatalf("%+v", src.pushes)
	}
}

// deviceReads applies a device's reading position to d and queues it, like SyncService.
func deviceReads(t *testing.T, store *fakeStore, d reading.DocumentID, f float64) {
	t.Helper()
	deviceReadsAt(t, store, d, 0, f)
}

// deviceReadsAt is deviceReads in spine document spine.
func deviceReadsAt(t *testing.T, store *fakeStore, d reading.DocumentID, spine int, f float64) {
	t.Helper()
	s := stateOf(t, store, "alice", d)
	p, err := reading.NewPosition(1, s.Position().File(), spine, f, false)
	must(t, err)
	s, _, o := reading.Apply(s, nil, reading.Update{ID: "u", Writer: reading.Writer{Kind: reading.Device, ID: "kobo"},
		Cycle: reading.CycleRef{Number: s.Cycle()}, Kind: reading.SetPosition, Position: p, BaseRev: s.PositionRev()})
	if o != reading.Applied {
		t.Fatal(o)
	}
	must(t, store.PutState(t.Context(), "alice", d, s))
	must(t, store.QueueOutbound(t.Context(), "alice", d))
}

func TestPoller_SpineRecordedAtDownload(t *testing.T) {
	store, src, p := pollerFixture()
	src.set("1", bookmark{file: "a:100|b:300", progress: 62})
	cycle(t, p, src)
	d := docOf(t, store, "alice", docID("1"))
	sp, err := store.Spine(t.Context(), d.File)
	must(t, err)
	want := []reading.SpineDoc{{Hash: "a", TextLen: 100}, {Hash: "b", TextLen: 300}}
	if sp.File != d.File || !slices.Equal(sp.Docs, want) {
		t.Fatalf("%+v", sp)
	}
	pos := stateOf(t, store, "alice", docID("1")).Position()
	if pos.Spine() != 1 || math.Abs(pos.Fraction()-(0.62*400-100)/300) > 1e-9 || !pos.Approximate() || pos.File() != d.File {
		t.Fatalf("%+v", pos)
	}
}

// spineErrFiles cannot read any spine.
type spineErrFiles struct{ fakeFiles }

func (spineErrFiles) Spine(reading.FileVersion) (reading.Spine, error) {
	return reading.Spine{}, errors.New("bad chapter")
}

func TestPoller_UnreadableSpineIsUnknown(t *testing.T) {
	store := newFakeStore()
	src, p := newFakeSource(), NewPoller(store.pollerTx(), spineErrFiles{fakeFiles{}})
	src.set("1", bookmark{file: "a:100|b:300", progress: 62})
	cycle(t, p, src)
	d := docOf(t, store, "alice", docID("1"))
	if sp, _ := store.Spine(t.Context(), d.File); len(sp.Docs) > 0 {
		t.Fatal("unknown spine stored")
	}
	pos := stateOf(t, store, "alice", docID("1")).Position()
	if pos.Spine() != 0 || pos.Fraction() != 0.62 {
		t.Fatalf("%+v", pos)
	}
}

func TestPoller_PushUsesSpine(t *testing.T) {
	store, src, p := pollerFixture()
	src.set("1", bookmark{file: "a:100|b:300"})
	cycle(t, p, src)
	deviceReadsAt(t, store, docID("1"), 1, 0.5)
	cycle(t, p, src)
	if len(src.pushes) != 1 || src.pushes[0].target != encode(false, 62) {
		t.Fatalf("%+v", src.pushes)
	}
}

func TestPoller_PollsBeforePush(t *testing.T) {
	store, src, p := pollerFixture()
	src.set("1", bookmark{})
	cycle(t, p, src)
	deviceReads(t, store, docID("1"), 0.5)
	src.set("1", bookmark{archived: true, progress: 100})
	cycle(t, p, src)
	if s := stateOf(t, store, "alice", docID("1")); s.Status() != reading.Read {
		t.Fatal(s.Status())
	}
	if len(src.pushes) != 0 || len(pending(t, store, "alice")) != 0 {
		t.Fatalf("pushes %v, pending %v", src.pushes, pending(t, store, "alice"))
	}
}

func TestPoller_PushSkipsOtherSources(t *testing.T) {
	store, src, p := pollerFixture()
	other := newFakeSource()
	other.name = "other"
	src.set("1", bookmark{})
	other.set("1", bookmark{})
	cycle(t, p, src)
	cycle(t, p, other)
	srcDoc, otherDoc := docID("1"), reading.DocumentIDFor("alice", "other", "1")
	deviceReads(t, store, srcDoc, 0.5)
	deviceReads(t, store, otherDoc, 0.5)

	cycle(t, p, src)
	if len(src.pushes) != 1 || len(other.pushes) != 0 {
		t.Fatalf("src %v, other %v", src.pushes, other.pushes)
	}
	if got := pending(t, store, "alice"); len(got) != 1 || got[0].Doc != otherDoc {
		t.Fatalf("pending %v", got)
	}

	cycle(t, p, other)
	if len(src.pushes) != 1 || len(other.pushes) != 1 || len(pending(t, store, "alice")) != 0 {
		t.Fatalf("src %v, other %v", src.pushes, other.pushes)
	}
}

func TestPoller_PushFailureRetries(t *testing.T) {
	store, src, p := pollerFixture()
	src.set("1", bookmark{})
	cycle(t, p, src)
	deviceReads(t, store, docID("1"), 0.5)
	src.failPush = 1
	if err := p.Cycle(t.Context(), "alice", src); err == nil {
		t.Fatal("no error")
	}
	if e := echoOf(t, store, "1"); e.Pending == nil || *e.Pending != encode(false, 50) {
		t.Fatalf("%+v", e)
	}
	if len(pending(t, store, "alice")) != 1 {
		t.Fatal("entry not kept")
	}
	cycle(t, p, src)
	if e := echoOf(t, store, "1"); e.Pending != nil || e.Confirmed != encode(false, 50) {
		t.Fatalf("%+v", e)
	}
	if len(pending(t, store, "alice")) != 0 || len(src.pushes) != 1 {
		t.Fatalf("pending %v, pushes %v", pending(t, store, "alice"), src.pushes)
	}
	if src.pushes[0].confirmed != encode(false, 0) {
		t.Fatalf("%+v", src.pushes[0])
	}
}

func TestPoller_CursorUsesReadeckTime(t *testing.T) {
	store, src, p := pollerFixture()
	src.set("1", bookmark{})
	src.set("2", bookmark{})
	cycle(t, p, src)
	cur, _, err := store.Cursor(t.Context(), "alice", "src")
	must(t, err)
	if !cur.Equal(src.clock) {
		t.Fatalf("cursor %v, want %v", cur, src.clock)
	}
	cycle(t, p, src)
	if !src.sinces[0].IsZero() || !src.sinces[1].Equal(src.clock.Add(-5*time.Second)) {
		t.Fatalf("sinces %v", src.sinces)
	}
}

func cursorOf(t *testing.T, store *fakeStore) (time.Time, []string) {
	t.Helper()
	cur, retry, err := store.Cursor(t.Context(), "alice", "src")
	must(t, err)
	return cur, retry
}

func TestPoller_FailedItemRetriedByID(t *testing.T) {
	store, src, p := pollerFixture()
	src.set("1", bookmark{})
	src.set("2", bookmark{archived: true})
	src.failItem["1"] = 2
	if err := p.Cycle(t.Context(), "alice", src); err == nil {
		t.Fatal("no error")
	}
	if cur, retry := cursorOf(t, store); !cur.Equal(src.clock) || !slices.Equal(retry, []string{"1"}) {
		t.Fatalf("cursor %v, retry %v", cur, retry)
	}
	if _, found, _ := store.Document(t.Context(), "alice", docID("2")); !found {
		t.Fatal("the other change was not processed")
	}
	// Out of the window from now on: retried by ID, still failing.
	src.clock = src.clock.Add(time.Hour)
	src.set("3", bookmark{})
	if err := p.Cycle(t.Context(), "alice", src); err == nil {
		t.Fatal("no error")
	}
	if _, retry := cursorOf(t, store); !slices.Equal(retry, []string{"1"}) {
		t.Fatalf("retry %v", retry)
	}
	cycle(t, p, src)
	if _, found, _ := store.Document(t.Context(), "alice", docID("1")); !found {
		t.Fatal("retried change not processed")
	}
	if cur, retry := cursorOf(t, store); !cur.Equal(src.clock) || len(retry) != 0 {
		t.Fatalf("cursor %v, retry %v", cur, retry)
	}
}

func TestPoller_RetryNotFoundMeansDeleted(t *testing.T) {
	store, src, p := pollerFixture()
	src.set("1", bookmark{})
	cycle(t, p, src)
	must(t, store.QueueOutbound(t.Context(), "alice", docID("1")))
	src.set("1", bookmark{progress: 10})
	src.clock = src.clock.Add(time.Hour) // "1" leaves the next window
	src.set("2", bookmark{})
	src.failItem["1"] = 1
	if err := p.Cycle(t.Context(), "alice", src); err == nil {
		t.Fatal("no error")
	}
	// Gone from the source, with no deletion logged.
	delete(src.bookmarks, "1")
	cycle(t, p, src)
	d, _, _ := store.Document(t.Context(), "alice", docID("1"))
	if _, retry := cursorOf(t, store); !d.Deleted || len(retry) != 0 || len(pending(t, store, "alice")) != 0 {
		t.Fatalf("%+v, retry %v, pending %v", d, retry, pending(t, store, "alice"))
	}
}

func TestPoller_DeletedDocumentNotPushed(t *testing.T) {
	store, src, p := pollerFixture()
	src.set("1", bookmark{})
	cycle(t, p, src)
	deviceReads(t, store, docID("1"), 0.5)
	src.remove("1")
	cycle(t, p, src)
	if len(src.pushes) != 0 || len(pending(t, store, "alice")) != 0 {
		t.Fatalf("pushes %v, pending %v", src.pushes, pending(t, store, "alice"))
	}
}

func TestPoller_UnarchiveNormalises(t *testing.T) {
	store, src, p := pollerFixture()
	src.set("1", bookmark{archived: true, progress: 100})
	cycle(t, p, src)
	src.set("1", bookmark{progress: 100})
	cycle(t, p, src)
	if s := stateOf(t, store, "alice", docID("1")); s.Status() != reading.Unread || s.Cycle() != 2 {
		t.Fatalf("%v cycle %d", s.Status(), s.Cycle())
	}
	want := []push{{"1", encode(false, 100), encode(false, 0)}}
	if !slices.Equal(src.pushes, want) {
		t.Fatalf("%+v", src.pushes)
	}
}

func TestPoller_EchoStable(t *testing.T) {
	store, src, p := pollerFixture()
	src.set("1", bookmark{})
	cycle(t, p, src)
	deviceReads(t, store, docID("1"), 0.5)
	cycle(t, p, src) // pushes; the source logs a newer change with the pushed values
	before := stateOf(t, store, "alice", docID("1"))
	cycle(t, p, src)
	if s := stateOf(t, store, "alice", docID("1")); s != before {
		t.Fatalf("%+v != %+v", s, before)
	}
	if len(src.pushes) != 1 || len(pending(t, store, "alice")) != 0 {
		t.Fatalf("pushes %v, pending %v", src.pushes, pending(t, store, "alice"))
	}
}

// expiringSource ends the cycle's context after n items, like a deadline would.
type expiringSource struct {
	*fakeSource
	n      int
	cancel context.CancelFunc
}

func (s *expiringSource) Item(ctx context.Context, id string) (Item, error) {
	if s.n == 0 {
		s.cancel()
	}
	s.n--
	if err := ctx.Err(); err != nil {
		return Item{}, err
	}
	return s.fakeSource.Item(ctx, id)
}

func TestPoller_CursorStoredWhenContextEnds(t *testing.T) {
	store, src, p := pollerFixture()
	for i := range 10 {
		src.set(fmt.Sprint(i), bookmark{})
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := p.Cycle(ctx, "alice", &expiringSource{fakeSource: src, n: 4, cancel: cancel}); err == nil {
		t.Fatal("no error")
	}
	cur, retry := cursorOf(t, store)
	if !cur.Equal(src.clock) || !slices.Equal(retry, []string{"4", "5", "6", "7", "8", "9"}) {
		t.Fatalf("cursor %v, retry %v", cur, retry)
	}
	cycle(t, p, src) // the next cycle catches up by ID
	if docs, _ := store.Documents(t.Context(), "alice"); len(docs) != 10 {
		t.Fatalf("%d documents", len(docs))
	}
	if _, retry := cursorOf(t, store); len(retry) != 0 {
		t.Fatalf("retry %v", retry)
	}
}

// listerSource is a fakeSource that also lists its records, like Miniflux. A
// record deleted from bookmarks without remove() leaves no trace in the log.
type listerSource struct {
	*fakeSource
	idsErr error
}

func newListerSource(name string) *listerSource {
	s := newFakeSource()
	s.name = name
	return &listerSource{fakeSource: s}
}

func (s *listerSource) IDs(context.Context) ([]string, error) {
	if s.idsErr != nil {
		return nil, s.idsErr
	}
	return slices.Collect(maps.Keys(s.bookmarks)), nil
}

func listerFixture() (*fakeStore, fakeFiles, *listerSource, *Poller) {
	store, files := newFakeStore(), fakeFiles{}
	return store, files, newListerSource("src"), NewPoller(store.pollerTx(), files)
}

func docOf(t *testing.T, store *fakeStore, user reading.UserID, id reading.DocumentID) Document {
	t.Helper()
	d, found, err := store.Document(t.Context(), user, id)
	must(t, err)
	if !found {
		t.Fatalf("document %s not found", id)
	}
	return d
}

func TestPoller_FullComparisonSoftDeletes(t *testing.T) {
	store, files, src, p := listerFixture()
	for _, id := range []string{"1", "2", "3"} {
		src.set(id, bookmark{})
	}
	cycle(t, p, src)
	deviceReads(t, store, docID("2"), 0.5)
	file := docOf(t, store, "alice", docID("2")).File
	delete(src.bookmarks, "2")
	cycle(t, p, src)

	if d := docOf(t, store, "alice", docID("2")); !d.Deleted {
		t.Fatal("2 not deleted")
	}
	if len(pending(t, store, "alice")) != 0 || len(src.pushes) != 0 {
		t.Fatalf("pending %v, pushes %v", pending(t, store, "alice"), src.pushes)
	}
	if s := stateOf(t, store, "alice", docID("2")); s.Position().Fraction() != 0.5 {
		t.Fatalf("state lost: %v", s.Position().Fraction())
	}
	if _, ok := files[file]; ok {
		t.Fatal("file of 2 kept")
	}
	for _, id := range []string{"1", "3"} {
		if d := docOf(t, store, "alice", docID(id)); d.Deleted || files[d.File] == nil {
			t.Fatalf("%s: %+v", id, d)
		}
	}
}

func TestPoller_FullComparisonRefusesMassDelete(t *testing.T) {
	store, files, src, p := listerFixture()
	for i := range 40 {
		src.set(fmt.Sprint(i), bookmark{})
	}
	src.set("kept", bookmark{})
	cycle(t, p, src)
	deviceReads(t, store, docID("kept"), 0.5)
	for i := range 40 {
		delete(src.bookmarks, fmt.Sprint(i))
	}

	err := p.Cycle(t.Context(), "alice", src)
	if err == nil || !strings.Contains(err.Error(), "refusing to delete 40 of 41 unread src documents") {
		t.Fatalf("error %v", err)
	}
	docs, _ := store.Documents(t.Context(), "alice")
	for _, d := range docs {
		if d.Deleted || files[d.File] == nil {
			t.Fatalf("%+v deleted or its file removed", d)
		}
	}
	if len(src.pushes) != 1 || src.pushes[0].id != "kept" {
		t.Fatalf("pushes %v", src.pushes)
	}

	p.ConfirmDeletions = true
	cycle(t, p, src)
	docs, _ = store.Documents(t.Context(), "alice")
	for _, d := range docs {
		if d.Deleted != (d.UpstreamID != "kept") {
			t.Fatalf("%+v", d)
		}
	}
	if len(files) != 1 {
		t.Fatalf("%d files kept", len(files))
	}
}

func TestPoller_FullComparisonReadNeverTrips(t *testing.T) {
	store, _, src, p := listerFixture()
	for i := range 40 {
		src.set(fmt.Sprint("r", i), bookmark{archived: true, progress: 100})
	}
	for i := range 5 {
		src.set(fmt.Sprint("u", i), bookmark{})
	}
	cycle(t, p, src)
	for i := range 40 {
		delete(src.bookmarks, fmt.Sprint("r", i))
	}
	cycle(t, p, src)
	docs, _ := store.Documents(t.Context(), "alice")
	for _, d := range docs {
		if d.Deleted != strings.HasPrefix(d.UpstreamID, "r") {
			t.Fatalf("%+v", d)
		}
	}
}

func TestPoller_FullComparisonScopedToSource(t *testing.T) {
	store, files := newFakeStore(), fakeFiles{}
	p := NewPoller(store.pollerTx(), files)
	p.ConfirmDeletions = true
	readeck := newFakeSource()
	readeck.name = "readeck"
	other := newListerSource("other")
	for i := range 5 {
		readeck.set(fmt.Sprint("r", i), bookmark{progress: 30})
	}
	for i := range 3 {
		other.set(fmt.Sprint("o", i), bookmark{})
	}
	cycle(t, p, readeck)
	cycle(t, p, other)
	other.bookmarks = map[string]bookmark{}
	cycle(t, p, other)

	docs, _ := store.Documents(t.Context(), "alice")
	if len(docs) != 8 {
		t.Fatalf("%d documents", len(docs))
	}
	for _, d := range docs {
		if d.Deleted != (d.Source == "other") {
			t.Fatalf("%+v", d)
		}
		if d.Source == "readeck" {
			if files[d.File] == nil {
				t.Fatalf("file of %s removed", d.UpstreamID)
			}
			if s := stateOf(t, store, "alice", d.ID); s.Status() != reading.Reading || s.Position().Fraction() != 0.3 {
				t.Fatalf("%s: %v at %v", d.UpstreamID, s.Status(), s.Position().Fraction())
			}
		}
	}
	if len(files) != 5 {
		t.Fatalf("%d files", len(files))
	}
}

func TestPoller_FullComparisonIDsFailure(t *testing.T) {
	store, _, src, p := listerFixture()
	p.ConfirmDeletions = true
	src.set("1", bookmark{})
	src.set("2", bookmark{}) // keeps "1" out of the next window
	cycle(t, p, src)
	delete(src.bookmarks, "1")
	src.idsErr = errors.New("boom")
	if err := p.Cycle(t.Context(), "alice", src); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("error %v", err)
	}
	if docOf(t, store, "alice", docID("1")).Deleted {
		t.Fatal("deleted")
	}
}

func TestPoller_DeletedFileKeptWhileShared(t *testing.T) {
	store, files, src, p := listerFixture()
	src.set("1", bookmark{})
	cycle(t, p, src)
	must(t, p.Cycle(t.Context(), "bob", src))
	bobDoc := reading.DocumentIDFor("bob", "src", "1")
	file := docOf(t, store, "alice", docID("1")).File
	if docOf(t, store, "bob", bobDoc).File != file {
		t.Fatal("files not shared")
	}

	src.remove("1")
	cycle(t, p, src)
	if !docOf(t, store, "alice", docID("1")).Deleted || files[file] == nil {
		t.Fatal("alice's deleted, file must stay for bob")
	}
	must(t, p.Cycle(t.Context(), "bob", src))
	if !docOf(t, store, "bob", bobDoc).Deleted {
		t.Fatal("bob's not deleted")
	}
	if _, ok := files[file]; ok {
		t.Fatal("unused file kept")
	}
}

func TestPoller_RestoredDocumentRedownloads(t *testing.T) {
	store, files, src, p := listerFixture()
	src.set("1", bookmark{})
	cycle(t, p, src)
	src.remove("1")
	cycle(t, p, src)
	if len(files) != 0 {
		t.Fatal("file kept")
	}
	src.set("1", bookmark{})
	cycle(t, p, src)
	d := docOf(t, store, "alice", docID("1"))
	if d.Deleted || src.downloads != 2 {
		t.Fatalf("%+v, %d downloads", d, src.downloads)
	}
	f, err := NewSyncService(store.tx(), files, nil).File(t.Context(), "alice", d.File)
	must(t, err)
	b, err := io.ReadAll(f)
	must(t, err)
	if string(b) != "epub 1" || int64(len(b)) != d.FileSize {
		t.Fatalf("file %q, size %d", b, d.FileSize)
	}

	// Still stored for bob: alice's restored document keeps it, no download.
	must(t, p.Cycle(t.Context(), "bob", src))
	src.remove("1")
	cycle(t, p, src)
	src.set("1", bookmark{})
	cycle(t, p, src)
	if d := docOf(t, store, "alice", docID("1")); d.Deleted || src.downloads != 3 || files[d.File] == nil {
		t.Fatalf("%+v, %d downloads", d, src.downloads)
	}
}

func TestPoller_NewVersionTranslatesPosition(t *testing.T) {
	store, files, src, p := listerFixture()
	src.set("1", bookmark{file: "a:100|b:100", fileTag: "t1"})
	cycle(t, p, src)
	old := docOf(t, store, "alice", docID("1")).File
	deviceReadsAt(t, store, docID("1"), 1, 0.4)
	rev := stateOf(t, store, "alice", docID("1")).PositionRev()

	src.set("1", bookmark{file: "a:100|x:50|b:100", fileTag: "t2"})
	cycle(t, p, src)
	d := docOf(t, store, "alice", docID("1"))
	if d.File == old || d.FileTag != "t2" || string(files[d.File]) != "a:100|x:50|b:100" || d.FileSize != int64(len("a:100|x:50|b:100")) {
		t.Fatalf("%+v", d)
	}
	s := stateOf(t, store, "alice", docID("1"))
	if pos := s.Position(); pos.File() != d.File || pos.Spine() != 2 || pos.Fraction() != 0.4 || pos.Approximate() || s.PositionRev() != rev {
		t.Fatalf("%+v rev %d", pos, s.PositionRev())
	}
	if _, ok := files[old]; ok {
		t.Fatal("old version kept")
	}
	if src.downloads != 2 {
		t.Fatalf("%d downloads", src.downloads)
	}
}

func TestPoller_SameSignatureKeepsVersion(t *testing.T) {
	store, files, src, p := listerFixture()
	src.set("1", bookmark{file: "a:100|b:100", fileTag: "t1"})
	cycle(t, p, src)
	old := docOf(t, store, "alice", docID("1")).File

	src.set("1", bookmark{file: "a:100|b:100#opf2", fileTag: "t2"})
	cycle(t, p, src)
	if d := docOf(t, store, "alice", docID("1")); d.File != old || d.FileTag != "t2" {
		t.Fatalf("%+v", d)
	}
	if len(files) != 1 || files[old] == nil {
		t.Fatalf("files %v", slices.Collect(maps.Keys(files)))
	}
	src.set("1", bookmark{file: "a:100|b:100#opf2", fileTag: "t2"})
	cycle(t, p, src)
	if src.downloads != 2 {
		t.Fatalf("%d downloads", src.downloads)
	}
}

func TestPoller_NewVersionKeptWhileShared(t *testing.T) {
	store, files, src, p := listerFixture()
	src.set("1", bookmark{file: "a:100|b:100", fileTag: "t1"})
	cycle(t, p, src)
	must(t, p.Cycle(t.Context(), "bob", src))
	old := docOf(t, store, "alice", docID("1")).File

	src.set("1", bookmark{file: "a:100|x:50|b:100", fileTag: "t2"})
	cycle(t, p, src)
	if docOf(t, store, "alice", docID("1")).File == old || files[old] == nil {
		t.Fatal("bob's live file removed, or alice kept the old version")
	}
}

func TestPoller_UnknownOldSpineFallsBack(t *testing.T) {
	store, _, src, p := listerFixture()
	src.set("1", bookmark{file: "a:100|b:100", fileTag: "t1"})
	cycle(t, p, src)
	delete(store.data.spines, docOf(t, store, "alice", docID("1")).File)
	deviceReadsAt(t, store, docID("1"), 1, 0.4)

	src.set("1", bookmark{file: "a:100|x:50|b:100", fileTag: "t2"})
	cycle(t, p, src)
	d := docOf(t, store, "alice", docID("1"))
	sp, err := store.Spine(t.Context(), d.File)
	must(t, err)
	if pos, want := stateOf(t, store, "alice", docID("1")).Position(), sp.At(0.4); pos != want || !pos.Approximate() {
		t.Fatalf("%+v, want %+v", pos, want)
	}
}

func TestPoller_PushUsesSpineOfPositionFile(t *testing.T) {
	store, src, p := pollerFixture()
	src.set("1", bookmark{file: "x:300|a:100|b:300"})
	cycle(t, p, src)
	ctx := t.Context()
	must(t, store.PutSpine(ctx, reading.Spine{File: "v1", Docs: []reading.SpineDoc{{Hash: "a", TextLen: 100}, {Hash: "b", TextLen: 300}}}))
	// A position in an older version, applied as is: pushed through that version's spine.
	pos, err := reading.NewPosition(1, "v1", 1, 0.5, false)
	must(t, err)
	s := stateOf(t, store, "alice", docID("1"))
	s, _, o := reading.Apply(s, nil, reading.Update{ID: "u", Writer: reading.Writer{Kind: reading.Device, ID: "kobo"},
		Cycle: reading.CycleRef{Number: s.Cycle()}, Kind: reading.SetPosition, Position: pos, BaseRev: s.PositionRev()})
	if o != reading.Applied {
		t.Fatal(o)
	}
	must(t, store.PutState(ctx, "alice", docID("1"), s))
	must(t, store.QueueOutbound(ctx, "alice", docID("1")))
	cycle(t, p, src)
	if len(src.pushes) != 1 || src.pushes[0].target != encode(false, 62) {
		t.Fatalf("%+v", src.pushes)
	}
}

// A legacy document (no stored spine) restored with the same bytes keeps the
// spine computed at its new download.
func TestPoller_RestoredSameBytesStoresSpine(t *testing.T) {
	store, _, src, p := listerFixture()
	src.set("1", bookmark{file: "a:100|b:300"})
	cycle(t, p, src)
	v := docOf(t, store, "alice", docID("1")).File
	delete(store.data.spines, v)
	src.remove("1")
	cycle(t, p, src)
	src.set("1", bookmark{file: "a:100|b:300"})
	cycle(t, p, src)
	if d := docOf(t, store, "alice", docID("1")); d.Deleted || d.File != v {
		t.Fatalf("%+v", d)
	}
	if sp, err := store.Spine(t.Context(), v); err != nil || len(sp.Docs) != 2 {
		t.Fatalf("%+v, %v", sp, err)
	}
}

// catalogueSource lists every record each cycle, like BookOrbit.
type catalogueSource struct{ *fakeSource }

func (s catalogueSource) Changes(ctx context.Context, _ time.Time) ([]Change, error) {
	return s.fakeSource.Changes(ctx, time.Time{})
}

func TestPoller_UnchangedCycleWritesNothing(t *testing.T) {
	store, fs, p := pollerFixture()
	src := catalogueSource{fs}
	fs.set("1", bookmark{})
	fs.set("2", bookmark{archived: true})
	fs.set("3", bookmark{progress: 40})
	cycle(t, p, src)
	before := store.data.writes
	cycle(t, p, src)
	if n := store.data.writes - before; n != 0 {
		t.Fatalf("an unchanged cycle wrote %d times", n)
	}
}

func TestPoller_RefusedPushWritesNothingAgain(t *testing.T) {
	store, src, p := pollerFixture()
	src.set("1", bookmark{})
	cycle(t, p, src)
	deviceReads(t, store, docID("1"), 0.5)
	src.failPush = 3
	_ = p.Cycle(t.Context(), "alice", src) // the push fails: its pending value is stored
	if echoOf(t, store, "1").Pending == nil {
		t.Fatal("no pending value")
	}
	before := store.data.writes
	if err := p.Cycle(t.Context(), "alice", src); err == nil {
		t.Fatal("the push did not fail")
	}
	if n := store.data.writes - before; n != 0 {
		t.Fatalf("a cycle retrying the same push wrote %d times", n)
	}
}

// failingChanges fails its listing while fail is set.
type failingChanges struct {
	*fakeSource
	fail error
}

func (s *failingChanges) Changes(ctx context.Context, since time.Time) ([]Change, error) {
	if s.fail != nil {
		return nil, s.fail
	}
	return s.fakeSource.Changes(ctx, since)
}

func pollStatus(t *testing.T, store *fakeStore) PollStatus {
	t.Helper()
	sts, err := store.PollStatuses(t.Context(), "alice")
	must(t, err)
	if len(sts) != 1 || sts[0].Source != "src" {
		t.Fatalf("statuses %+v", sts)
	}
	return sts[0]
}

func TestPoller_RecordsPollStatus(t *testing.T) {
	store, fs, p := pollerFixture()
	src := &failingChanges{fakeSource: fs}
	clock := t0
	p.now = func() time.Time { clock = clock.Add(time.Minute); return clock }

	cycle(t, p, src)
	ok := clock
	if st := pollStatus(t, store); !st.LastSuccess.Equal(ok) || !st.ErrorSince.IsZero() || st.Error != "" {
		t.Fatalf("after a success: %+v", st)
	}

	src.fail = errors.New("boom " + strings.Repeat("x", 300))
	if err := p.Cycle(t.Context(), "alice", src); err == nil {
		t.Fatal("the cycle did not fail")
	}
	since := clock
	st := pollStatus(t, store)
	if !st.LastSuccess.Equal(ok) || !st.ErrorSince.Equal(since) || !strings.HasPrefix(st.Error, "changes of src: boom xxx") ||
		len([]rune(st.Error)) > MaxPollErrorLen {
		t.Fatalf("after a failure: %+v", st)
	}
	src.fail = errors.New("again")
	_ = p.Cycle(t.Context(), "alice", src)
	if st := pollStatus(t, store); !st.LastSuccess.Equal(ok) || !st.ErrorSince.Equal(since) || st.Error != "changes of src: again" {
		t.Fatalf("after a second failure: %+v", st)
	}

	src.fail = nil
	cycle(t, p, src)
	if st := pollStatus(t, store); !st.LastSuccess.Equal(clock) || !st.ErrorSince.IsZero() || st.Error != "" {
		t.Fatalf("after a new success: %+v", st)
	}
}

func TestPoller_SeriesChangeRewritesDocument(t *testing.T) {
	store, src, p := pollerFixture()
	src.set("1", bookmark{})
	cycle(t, p, src)
	if d := docOf(t, store, "alice", docID("1")); d.Series != "" || d.SeriesIndex != 0 {
		t.Fatalf("%+v", d)
	}
	src.set("1", bookmark{series: "Lupin", index: 2.5})
	cycle(t, p, src)
	d := docOf(t, store, "alice", docID("1"))
	if d.Series != "Lupin" || d.SeriesIndex != 2.5 || src.downloads != 1 {
		t.Fatalf("%+v, %d downloads", d, src.downloads)
	}
}
