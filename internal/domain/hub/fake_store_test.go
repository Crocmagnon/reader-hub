package hub

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
	"github.com/Crocmagnon/reader-hub/internal/domain/upstream"
)

// fakeStore is an in-memory store for every role. tx() works on a copy that
// replaces the data only when the callback succeeds; user-scoped methods only see the
// records reachable from that user's documents and devices.
type fakeStore struct {
	mu   *sync.Mutex // held by tx(), like SQLite's immediate transactions
	data *fakeData
}

type fakeData struct {
	users     map[reading.UserID]string
	seeded    map[reading.UserID]bool
	libraries map[reading.UserID][]Library
	groups    map[reading.UserID][]Group
	docs      map[reading.DocumentID]Document
	states    map[reading.DocumentID]reading.State
	tokens    map[reading.DocumentID]reading.Tokens
	echoes    map[reading.DocumentID]upstream.Echo
	outbound  map[reading.DocumentID]int64
	seq       int64
	applied   map[appliedKey]bool
	devices   map[string]fakeDevice // by token hash
	cursors   map[cursorKey]fakeCursor
	sessions  map[string]fakeSession // by token hash
	spines    map[reading.FileVersion]reading.Spine
	polls     map[cursorKey]PollStatus
	writes    int // committed calls to the poller's write methods
}

type fakeSession struct {
	user    reading.UserID
	expires time.Time
}

type fakeCursor struct {
	t     time.Time
	retry []string
}

type appliedKey struct {
	device reading.DeviceID
	id     reading.UpdateID
}

type cursorKey struct {
	user   reading.UserID
	source string
}

type fakeDevice struct {
	user            reading.UserID
	id              reading.DeviceID
	name            string
	client          ClientType
	added, lastSync time.Time
}

var _ ManageStore = (*fakeStore)(nil)

func newFakeStore() *fakeStore {
	return &fakeStore{mu: &sync.Mutex{}, data: &fakeData{
		users:     map[reading.UserID]string{},
		seeded:    map[reading.UserID]bool{},
		libraries: map[reading.UserID][]Library{},
		groups:    map[reading.UserID][]Group{},
		docs:      map[reading.DocumentID]Document{},
		states:    map[reading.DocumentID]reading.State{},
		tokens:    map[reading.DocumentID]reading.Tokens{},
		echoes:    map[reading.DocumentID]upstream.Echo{},
		outbound:  map[reading.DocumentID]int64{},
		applied:   map[appliedKey]bool{},
		devices:   map[string]fakeDevice{},
		cursors:   map[cursorKey]fakeCursor{},
		sessions:  map[string]fakeSession{},
		spines:    map[reading.FileVersion]reading.Spine{},
		polls:     map[cursorKey]PollStatus{},
	}}
}

// clone copies every map; stored values are never mutated in place.
func (d *fakeData) clone() *fakeData {
	c := *d
	c.users = maps.Clone(d.users)
	c.seeded = maps.Clone(d.seeded)
	c.libraries = maps.Clone(d.libraries)
	c.groups = maps.Clone(d.groups)
	c.docs = maps.Clone(d.docs)
	c.states = maps.Clone(d.states)
	c.tokens = maps.Clone(d.tokens)
	c.echoes = maps.Clone(d.echoes)
	c.outbound = maps.Clone(d.outbound)
	c.applied = maps.Clone(d.applied)
	c.devices = maps.Clone(d.devices)
	c.cursors = maps.Clone(d.cursors)
	c.sessions = maps.Clone(d.sessions)
	c.spines = maps.Clone(d.spines)
	c.polls = maps.Clone(d.polls)
	return &c
}

// tx returns the SyncTx of the fake.
func (f *fakeStore) tx() SyncTx {
	return func(ctx context.Context, fn func(SyncStore) error) error {
		if err := ctx.Err(); err != nil {
			return err // like sql.DB.BeginTx
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		tx := &fakeStore{mu: &sync.Mutex{}, data: f.data.clone()}
		if err := fn(tx); err != nil {
			return err
		}
		f.data = tx.data
		return nil
	}
}

// owned reports whether doc exists and belongs to user.
func (f *fakeStore) owned(user reading.UserID, doc reading.DocumentID) bool {
	d, ok := f.data.docs[doc]
	return ok && d.User == user
}

func (f *fakeStore) mustOwn(user reading.UserID, doc reading.DocumentID) error {
	if !f.owned(user, doc) {
		return fmt.Errorf("document %s of user %s: %w", doc, user, ErrNotFound)
	}
	return nil
}

func (f *fakeStore) PutUser(_ context.Context, user reading.UserID, oidcSubject string) error {
	f.data.users[user] = oidcSubject
	return nil
}

func (f *fakeStore) Libraries(_ context.Context, user reading.UserID) ([]Library, error) {
	return slices.Clone(f.data.libraries[user]), nil
}

func (f *fakeStore) PutLibraries(_ context.Context, user reading.UserID, libs []Library) error {
	f.data.libraries[user] = slices.Clone(libs)
	return nil
}

func (f *fakeStore) Groups(_ context.Context, user reading.UserID) ([]Group, error) {
	return slices.Clone(f.data.groups[user]), nil
}

func (f *fakeStore) PutGroups(_ context.Context, user reading.UserID, groups []Group) error {
	f.data.groups[user] = slices.Clone(groups)
	return nil
}

func (f *fakeStore) LibrariesSeeded(_ context.Context, user reading.UserID) (bool, error) {
	return f.data.seeded[user], nil
}

func (f *fakeStore) MarkLibrariesSeeded(_ context.Context, user reading.UserID) error {
	f.data.seeded[user] = true
	return nil
}

func (f *fakeStore) Documents(_ context.Context, user reading.UserID) ([]Document, error) {
	var out []Document
	for _, d := range f.data.docs {
		if d.User == user {
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(a, b Document) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

func (f *fakeStore) Document(_ context.Context, user reading.UserID, id reading.DocumentID) (Document, bool, error) {
	if !f.owned(user, id) {
		return Document{}, false, nil
	}
	return f.data.docs[id], true, nil
}

func (f *fakeStore) PutDocument(_ context.Context, d Document) error {
	// Not counted in writes: SQLite's upsert writes no page for an unchanged document.
	if old, ok := f.data.docs[d.ID]; ok && old.User != d.User {
		return fmt.Errorf("document %s belongs to another user", d.ID)
	}
	f.data.docs[d.ID] = d
	return nil
}

func (f *fakeStore) State(_ context.Context, user reading.UserID, doc reading.DocumentID) (reading.State, error) {
	if err := f.mustOwn(user, doc); err != nil {
		return reading.State{}, err
	}
	s, ok := f.data.states[doc]
	if !ok {
		return reading.State{}, fmt.Errorf("state of %s: %w", doc, ErrNotFound)
	}
	return s, nil
}

func (f *fakeStore) PutState(_ context.Context, user reading.UserID, doc reading.DocumentID, s reading.State) error {
	f.data.writes++
	if err := f.mustOwn(user, doc); err != nil {
		return err
	}
	f.data.states[doc] = s
	return nil
}

func (f *fakeStore) Tokens(_ context.Context, user reading.UserID, doc reading.DocumentID) (reading.Tokens, error) {
	if !f.owned(user, doc) {
		return reading.Tokens{}, nil
	}
	return maps.Clone(f.data.tokens[doc]), nil
}

func (f *fakeStore) PutTokens(_ context.Context, user reading.UserID, doc reading.DocumentID, t reading.Tokens) error {
	f.data.writes++
	if err := f.mustOwn(user, doc); err != nil {
		return err
	}
	f.data.tokens[doc] = maps.Clone(t)
	return nil
}

func (f *fakeStore) UpdateApplied(_ context.Context, device reading.DeviceID, id reading.UpdateID) (bool, error) {
	return f.data.applied[appliedKey{device, id}], nil
}

// MarkUpdateApplied is stricter than the port: a duplicate mark fails, so tests
// prove SyncService never marks twice.
func (f *fakeStore) MarkUpdateApplied(_ context.Context, device reading.DeviceID, id reading.UpdateID) error {
	if f.data.applied[appliedKey{device, id}] {
		return fmt.Errorf("update %s of device %s already marked applied", id, device)
	}
	f.data.applied[appliedKey{device, id}] = true
	return nil
}

func (f *fakeStore) Echo(_ context.Context, user reading.UserID, doc reading.DocumentID) (upstream.Echo, error) {
	if err := f.mustOwn(user, doc); err != nil {
		return upstream.Echo{}, err
	}
	e, ok := f.data.echoes[doc]
	if !ok {
		return upstream.Echo{}, fmt.Errorf("echo of %s: %w", doc, ErrNotFound)
	}
	return e, nil
}

func (f *fakeStore) PutEcho(_ context.Context, user reading.UserID, doc reading.DocumentID, e upstream.Echo) error {
	f.data.writes++
	if err := f.mustOwn(user, doc); err != nil {
		return err
	}
	f.data.echoes[doc] = e
	return nil
}

func (f *fakeStore) QueueOutbound(_ context.Context, user reading.UserID, doc reading.DocumentID) error {
	f.data.writes++
	if err := f.mustOwn(user, doc); err != nil {
		return err
	}
	f.data.seq++
	f.data.outbound[doc] = f.data.seq
	return nil
}

func (f *fakeStore) PendingOutbound(_ context.Context, user reading.UserID) ([]OutboundEntry, error) {
	var out []OutboundEntry
	for doc, seq := range f.data.outbound {
		if f.owned(user, doc) {
			out = append(out, OutboundEntry{Doc: doc, Seq: seq})
		}
	}
	slices.SortFunc(out, func(a, b OutboundEntry) int { return cmp.Compare(a.Seq, b.Seq) })
	return out, nil
}

func (f *fakeStore) DoneOutbound(_ context.Context, user reading.UserID, e OutboundEntry) error {
	f.data.writes++
	if f.owned(user, e.Doc) && f.data.outbound[e.Doc] == e.Seq {
		delete(f.data.outbound, e.Doc)
	}
	return nil
}

func (f *fakeStore) DropOutbound(_ context.Context, user reading.UserID, doc reading.DocumentID) error {
	f.data.writes++
	if f.owned(user, doc) {
		delete(f.data.outbound, doc)
	}
	return nil
}

func (f *fakeStore) DeviceUser(_ context.Context, tokenHash string) (reading.UserID, reading.DeviceID, error) {
	d, ok := f.data.devices[tokenHash]
	if !ok {
		return "", "", ErrNotFound
	}
	return d.user, d.id, nil
}

func (f *fakeStore) PutDevice(_ context.Context, user reading.UserID, device reading.DeviceID, name string, client ClientType, tokenHash string, added time.Time) error {
	d := fakeDevice{user: user, id: device, name: name, client: client, added: added}
	if hash, old, ok := f.device(device); ok {
		if old.user != user {
			return fmt.Errorf("device %s belongs to another user", device)
		}
		d.added, d.lastSync = old.added, old.lastSync
		delete(f.data.devices, hash)
	}
	f.data.devices[tokenHash] = d
	return nil
}

// device finds a device by ID, and its token hash.
func (f *fakeStore) device(id reading.DeviceID) (string, fakeDevice, bool) {
	for hash, d := range f.data.devices {
		if d.id == id {
			return hash, d, true
		}
	}
	return "", fakeDevice{}, false
}

func (f *fakeStore) UserDevices(_ context.Context, user reading.UserID) ([]DeviceInfo, error) {
	var out []DeviceInfo
	for _, d := range f.data.devices {
		if d.user == user {
			out = append(out, DeviceInfo{ID: d.id, Name: d.name, Client: d.client, Added: d.added, LastSync: d.lastSync})
		}
	}
	slices.SortFunc(out, func(a, b DeviceInfo) int {
		return cmp.Or(a.Added.Compare(b.Added), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

func (f *fakeStore) DeleteDevice(_ context.Context, user reading.UserID, device reading.DeviceID) error {
	hash, d, ok := f.device(device)
	if !ok || d.user != user {
		return fmt.Errorf("device %s of user %s: %w", device, user, ErrNotFound)
	}
	delete(f.data.devices, hash)
	for k := range f.data.applied {
		if k.device == device {
			delete(f.data.applied, k)
		}
	}
	return nil
}

func (f *fakeStore) TouchDevice(_ context.Context, device reading.DeviceID, t time.Time) error {
	if hash, d, ok := f.device(device); ok {
		d.lastSync = t
		f.data.devices[hash] = d
	}
	return nil
}

func (f *fakeStore) Cursor(_ context.Context, user reading.UserID, source string) (time.Time, []string, error) {
	c := f.data.cursors[cursorKey{user, source}]
	return c.t, slices.Clone(c.retry), nil
}

func (f *fakeStore) PutCursor(_ context.Context, user reading.UserID, source string, t time.Time, retry []string) error {
	f.data.writes++
	f.data.cursors[cursorKey{user, source}] = fakeCursor{t, slices.Clone(retry)}
	return nil
}

func (f *fakeStore) FileInUse(_ context.Context, v reading.FileVersion) (bool, error) {
	for _, d := range f.data.docs {
		if d.File == v && !d.Deleted {
			return true, nil
		}
	}
	return false, nil
}

// fakeFiles is an in-memory Files, addressed by content like the real one.
type fakeFiles map[reading.FileVersion][]byte

var _ Files = fakeFiles(nil)

func (f fakeFiles) Put(r io.Reader) (reading.FileVersion, int64, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return "", 0, err
	}
	v := reading.FileVersion("f:" + string(b))
	f[v] = b
	return v, int64(len(b)), nil
}

func (f fakeFiles) Remove(v reading.FileVersion) error {
	delete(f, v)
	return nil
}

type nopCloser struct{ *bytes.Reader }

func (nopCloser) Close() error { return nil }

func (f fakeFiles) Open(v reading.FileVersion) (io.ReadSeekCloser, error) {
	b, ok := f[v]
	if !ok {
		return nil, ErrNotFound
	}
	return nopCloser{bytes.NewReader(b)}, nil
}

// Spine reads a file's content up to an optional '#' as "hash:len" items
// separated by '|' ("a:100|b:300#opf2" has the spine of "a:100|b:300" and
// other bytes, standing for an OPF rewrite); any other content is one
// document whose hash is the content and whose length is its byte count.
func (f fakeFiles) Spine(v reading.FileVersion) (reading.Spine, error) {
	b, ok := f[v]
	if !ok {
		return reading.Spine{}, ErrNotFound
	}
	sp := reading.Spine{File: v}
	items, _, _ := strings.Cut(string(b), "#")
	for item := range strings.SplitSeq(items, "|") {
		hash, n, ok := strings.Cut(item, ":")
		l, err := strconv.Atoi(n)
		if !ok || err != nil {
			return reading.Spine{File: v, Docs: []reading.SpineDoc{{Hash: string(b), TextLen: len(b)}}}, nil
		}
		sp.Docs = append(sp.Docs, reading.SpineDoc{Hash: hash, TextLen: l})
	}
	return sp, nil
}

func (f *fakeStore) Spine(_ context.Context, v reading.FileVersion) (reading.Spine, error) {
	return reading.Spine{File: v, Docs: slices.Clone(f.data.spines[v].Docs)}, nil
}

func (f *fakeStore) PutSpine(_ context.Context, sp reading.Spine) error {
	f.data.writes++
	if _, ok := f.data.spines[sp.File]; !ok && len(sp.Docs) > 0 {
		sp.Docs = slices.Clone(sp.Docs)
		f.data.spines[sp.File] = sp
	}
	return nil
}

var _ PollerStore = (*fakeStore)(nil)

// pollerTx returns the PollerTx of the fake.
func (f *fakeStore) pollerTx() PollerTx {
	tx := f.tx()
	return func(ctx context.Context, fn func(PollerStore) error) error {
		return tx(ctx, func(s SyncStore) error { return fn(s.(*fakeStore)) })
	}
}

// manageTx returns the ManageTx of the fake.
func (f *fakeStore) manageTx() ManageTx {
	tx := f.tx()
	return func(ctx context.Context, fn func(ManageStore) error) error {
		return tx(ctx, func(s SyncStore) error { return fn(s.(*fakeStore)) })
	}
}

func (f *fakeStore) PutSession(_ context.Context, tokenHash string, user reading.UserID, expires time.Time) error {
	f.data.sessions[tokenHash] = fakeSession{user, expires}
	return nil
}

func (f *fakeStore) SessionUser(_ context.Context, tokenHash string, now time.Time) (reading.UserID, error) {
	s, ok := f.data.sessions[tokenHash]
	if !ok || !s.expires.After(now) {
		return "", ErrNotFound
	}
	return s.user, nil
}

func (f *fakeStore) DeleteSession(_ context.Context, tokenHash string) error {
	delete(f.data.sessions, tokenHash)
	return nil
}

func (f *fakeStore) DeleteExpiredSessions(_ context.Context, now time.Time) error {
	maps.DeleteFunc(f.data.sessions, func(_ string, s fakeSession) bool { return !s.expires.After(now) })
	return nil
}

// The poll status is not counted in writes: every cycle rewrites it by design.
func (f *fakeStore) PutPollSuccess(_ context.Context, user reading.UserID, source string, t time.Time) error {
	f.data.polls[cursorKey{user, source}] = PollStatus{Source: source, LastSuccess: t}
	return nil
}

func (f *fakeStore) PutPollError(_ context.Context, user reading.UserID, source string, t time.Time, msg string) error {
	st := f.data.polls[cursorKey{user, source}]
	st.Source, st.Error = source, msg
	if st.ErrorSince.IsZero() {
		st.ErrorSince = t
	}
	f.data.polls[cursorKey{user, source}] = st
	return nil
}

func (f *fakeStore) PollStatuses(_ context.Context, user reading.UserID) ([]PollStatus, error) {
	var out []PollStatus
	for k, st := range f.data.polls {
		if k.user == user {
			out = append(out, st)
		}
	}
	slices.SortFunc(out, func(a, b PollStatus) int { return cmp.Compare(a.Source, b.Source) })
	return out, nil
}
