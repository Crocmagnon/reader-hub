package hub

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

var t0 = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

func newManage(store *fakeStore, logins map[string]reading.UserID) *ManageService {
	svc := NewManageService(store.manageTx(),
		map[reading.UserID][]string{"a": {"src"}, "b": {"src"}, "c": {"src"}}, logins)
	svc.now = func() time.Time { return t0 }
	return svc
}

var abLogins = map[string]reading.UserID{"login-a": "a", "login-b": "b"}

func login(t *testing.T, svc *ManageService, l, previous string) string {
	t.Helper()
	tok, _, err := svc.Login(t.Context(), l, previous)
	must(t, err)
	return tok
}

func wantSession(t *testing.T, svc *ManageService, tok string, want reading.UserID) {
	t.Helper()
	got, err := svc.SessionUser(t.Context(), tok)
	if want == "" {
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("SessionUser = %q, %v; want ErrNotFound", got, err)
		}
		return
	}
	if err != nil || got != want {
		t.Fatalf("SessionUser = %q, %v; want %q", got, err, want)
	}
}

func TestManage_Login(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	svc := newManage(store, abLogins)
	must(t, store.PutSession(ctx, "stale", "a", t0))

	tok, user, err := svc.Login(ctx, "login-a", "")
	must(t, err)
	if user != "a" || len(tok) != 43 {
		t.Fatalf("Login = %q (len %d), %q", tok, len(tok), user)
	}
	wantSession(t, svc, tok, "a")
	if _, ok := store.data.sessions["stale"]; ok {
		t.Fatal("expired session not deleted by login")
	}

	if _, _, err := svc.Login(ctx, "nobody", tok); !errors.Is(err, ErrUnknownLogin) {
		t.Fatalf("unknown login: %v", err)
	}
	wantSession(t, svc, tok, "a")

	tok2 := login(t, svc, "login-a", tok)
	wantSession(t, svc, tok, "")
	wantSession(t, svc, tok2, "a")
}

func TestManage_SessionOfRemovedUser(t *testing.T) {
	for name, logins := range map[string]map[string]reading.UserID{
		"user removed":        {"login-a": "a"},
		"login removed":       {"login-a": "a"}, // b stays in sources
		"login maps to other": {"login-a": "a", "login-b": "c"},
	} {
		t.Run(name, func(t *testing.T) {
			store := newFakeStore()
			tok := login(t, newManage(store, abLogins), "login-b", "")
			svc := newManage(store, logins)
			if name == "user removed" {
				svc.sources = map[reading.UserID][]string{"a": {"src"}}
			}
			wantSession(t, svc, tok, "")
			if _, ok := store.data.sessions[TokenHash(tok)]; ok {
				t.Fatal("session of removed user kept")
			}
		})
	}
}

func TestManage_SessionExpiry(t *testing.T) {
	store := newFakeStore()
	svc := newManage(store, abLogins)
	tok := login(t, svc, "login-a", "")
	svc.now = func() time.Time { return t0.Add(SessionLifetime) }
	wantSession(t, svc, tok, "")
}

func TestManage_Logout(t *testing.T) {
	store := newFakeStore()
	svc := newManage(store, abLogins)
	tok := login(t, svc, "login-a", "")
	must(t, svc.Logout(t.Context(), tok))
	wantSession(t, svc, tok, "")
}

func TestManage_LogoutUnknown(t *testing.T) {
	if err := newManage(newFakeStore(), abLogins).Logout(t.Context(), "unknown"); err != nil {
		t.Fatal(err)
	}
}

func TestManage_Devices(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	svc := newManage(store, abLogins)
	tok, id, err := svc.AddDevice(ctx, "a", "  Kobo Libra  ", Kobo)
	must(t, err)
	if !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(string(id)) || len(tok) != 43 {
		t.Fatalf("AddDevice = %q, %q", tok, id)
	}
	user, dev, err := store.DeviceUser(ctx, TokenHash(tok))
	if err != nil || user != "a" || dev != id {
		t.Fatalf("DeviceUser = %q, %q, %v", user, dev, err)
	}
	devs, err := svc.Devices(ctx, "a")
	must(t, err)
	want := []DeviceInfo{{ID: id, Name: "Kobo Libra", Client: Kobo, Added: t0}}
	if !slices.Equal(devs, want) {
		t.Fatalf("Devices = %+v, want %+v", devs, want)
	}
	if _, _, err := svc.AddDevice(ctx, "a", " \t", Kobo); !errors.Is(err, ErrEmptyName) {
		t.Fatalf("empty name: %v", err)
	}
	must(t, svc.RevokeDevice(ctx, "a", id))
	if _, _, err := store.DeviceUser(ctx, TokenHash(tok)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked device: %v", err)
	}
}

func TestManage_ForeignIDs(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	svc := newManage(store, abLogins)
	tok, dev, err := svc.AddDevice(ctx, "b", "B's", Kobo)
	must(t, err)
	lib, err := svc.CreateLibrary(ctx, "b", Library{Status: AllStatuses, Name: "B", Sources: []string{"src"}})
	must(t, err)
	before, _ := store.Libraries(ctx, "b")

	if err := svc.RevokeDevice(ctx, "a", dev); !errors.Is(err, ErrNotFound) {
		t.Errorf("RevokeDevice: %v", err)
	}
	if _, err := svc.Library(ctx, "a", lib); !errors.Is(err, ErrNotFound) {
		t.Errorf("Library: %v", err)
	}
	if err := svc.UpdateLibrary(ctx, "a", Library{Status: AllStatuses, ID: lib, Name: "Mine", Sources: []string{"src"}}); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdateLibrary: %v", err)
	}
	if err := svc.DeleteLibrary(ctx, "a", lib); !errors.Is(err, ErrNotFound) {
		t.Errorf("DeleteLibrary: %v", err)
	}
	if user, _, err := store.DeviceUser(ctx, TokenHash(tok)); err != nil || user != "b" {
		t.Errorf("b's device: %q, %v", user, err)
	}
	if after, _ := store.Libraries(ctx, "b"); !slices.EqualFunc(before, after, libEqual) {
		t.Errorf("b's libraries changed: %v", after)
	}
	if mine, _ := store.Libraries(ctx, "a"); len(mine) != 0 {
		t.Errorf("a's libraries: %v", mine)
	}
}

func libEqual(x, y Library) bool {
	return x.ID == y.ID && x.Name == y.Name && slices.Equal(x.Sources, y.Sources) &&
		slices.Equal(x.Labels, y.Labels) && x.Status == y.Status && slices.Equal(x.Sort, y.Sort) && x.Max == y.Max &&
		slices.Equal(x.ExcludedLabels, y.ExcludedLabels) && slices.Equal(x.ExcludedSeries, y.ExcludedSeries)
}

func libIDs(t *testing.T, store *fakeStore) []LibraryID {
	t.Helper()
	libs, err := store.Libraries(t.Context(), "a")
	must(t, err)
	var ids []LibraryID
	for _, l := range libs {
		ids = append(ids, l.ID)
	}
	return ids
}

func TestManage_Libraries(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	svc := newManage(store, abLogins)
	mk := func(name string) Library { return Library{Status: AllStatuses, Name: name, Sources: []string{"src"}} }
	var ids []LibraryID
	for _, n := range []string{"One", "Two", "Three"} {
		id, err := svc.CreateLibrary(ctx, "a", mk(n))
		must(t, err)
		if !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(string(id)) {
			t.Fatalf("new ID %q", id)
		}
		ids = append(ids, id)
	}
	if got := libIDs(t, store); !slices.Equal(got, ids) {
		t.Fatalf("after creates: %v, want %v", got, ids)
	}

	upd := mk("Deux")
	upd.ID = ids[1]
	must(t, svc.UpdateLibrary(ctx, "a", upd))
	got, err := svc.Library(ctx, "a", ids[1])
	must(t, err)
	if got.Name != "Deux" || !slices.Equal(libIDs(t, store), ids) {
		t.Fatalf("after update: %+v, order %v", got, libIDs(t, store))
	}

	dup := mk("One")
	dup.ID = ids[2]
	var le *LibraryError
	if err := svc.UpdateLibrary(ctx, "a", dup); !errors.As(err, &le) {
		t.Fatalf("duplicate name: %v", err)
	}
	if got, _ := svc.Library(ctx, "a", ids[2]); got.Name != "Three" {
		t.Fatalf("failed update wrote: %+v", got)
	}

	must(t, svc.DeleteLibrary(ctx, "a", ids[1]))
	if got := libIDs(t, store); !slices.Equal(got, []LibraryID{ids[0], ids[2]}) {
		t.Fatalf("after delete: %v", got)
	}
}

func TestManage_LibraryCounts(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	svc := newManage(store, abLogins)
	for i, id := range []reading.DocumentID{"d1", "d2", "d3"} {
		d := doc(id, string(id), i)
		d.User = "a"
		addDoc(t, store, d)
	}
	must(t, store.PutState(ctx, "a", "d1", statusState(t, reading.Reading)))
	capped := Library{Name: "Capped", Sources: []string{"src"}, Status: NotRead, Max: 1,
		Sort: []SortKey{{Field: SortAdded, Desc: true}}}
	_, err := svc.CreateLibrary(ctx, "a", capped)
	must(t, err)
	_, err = svc.CreateLibrary(ctx, "a", Library{Status: AllStatuses, Name: "All", Sources: []string{"src"}})
	must(t, err)

	infos, err := svc.Libraries(ctx, "a")
	must(t, err)
	docs, _ := store.Documents(ctx, "a")
	states := map[reading.DocumentID]reading.State{}
	for _, d := range docs {
		states[d.ID] = stateOf(t, store, "a", d.ID)
	}
	if len(infos) != 2 || infos[0].Count != 2 || infos[1].Count != 3 {
		t.Fatalf("Libraries = %+v", infos)
	}
	for _, info := range infos {
		if n := len(Members(info.Library, docs, states)); info.Count != n {
			t.Errorf("%s: Count %d, Members %d", info.Name, info.Count, n)
		}
	}
}

func TestManage_SourceStatuses(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	svc := NewManageService(store.manageTx(), map[reading.UserID][]string{"a": {"readeck", "miniflux"}}, abLogins)
	must(t, store.PutPollSuccess(ctx, "a", "miniflux", t0))
	must(t, store.PutPollSuccess(ctx, "b", "readeck", t0))
	must(t, store.PutPollSuccess(ctx, "a", "gone", t0)) // no longer configured
	got, err := svc.SourceStatuses(ctx, "a")
	must(t, err)
	want := []PollStatus{{Source: "readeck"}, {Source: "miniflux", LastSuccess: t0}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestManage_CheckLibrary(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	svc := newManage(store, abLogins)
	id, err := svc.CreateLibrary(ctx, "a", Library{Status: AllStatuses, Name: "One", Sources: []string{"src"}})
	must(t, err)
	before, _ := store.Libraries(ctx, "a")

	var le *LibraryError
	if err := svc.CheckLibrary(ctx, "a", Library{Status: AllStatuses, Name: "One", Sources: []string{"src"}}); !errors.As(err, &le) || le.Field != "name" {
		t.Errorf("new duplicate: %v", err)
	}
	must(t, svc.CheckLibrary(ctx, "a", Library{Status: AllStatuses, Name: "Two", Sources: []string{"src"}}))
	must(t, svc.CheckLibrary(ctx, "a", Library{Status: AllStatuses, ID: id, Name: "Uno", Sources: []string{"src"}}))
	if err := svc.CheckLibrary(ctx, "a", Library{Status: AllStatuses, ID: id, Sources: []string{"src"}}); !errors.As(err, &le) || le.ID != id || le.Field != "name" {
		t.Errorf("update without a name: %v", err)
	}
	if err := svc.CheckLibrary(ctx, "b", Library{Status: AllStatuses, ID: id, Name: "Mine", Sources: []string{"src"}}); !errors.Is(err, ErrNotFound) {
		t.Errorf("foreign ID: %v", err)
	}
	if after, _ := store.Libraries(ctx, "a"); !slices.EqualFunc(before, after, libEqual) {
		t.Errorf("CheckLibrary wrote: %v", after)
	}
}

func TestManage_GroupLifecycle(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	svc := newManage(store, abLogins)
	id, err := svc.CreateGroup(ctx, "a", Group{Name: "Veille"})
	must(t, err)
	if !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(string(id)) {
		t.Fatalf("new ID %q", id)
	}
	if gs, err := svc.Groups(ctx, "a"); err != nil || len(gs) != 1 || gs[0].ID != id || gs[0].Name != "Veille" {
		t.Fatalf("Groups = %+v, %v", gs, err)
	}
	if g, err := svc.Group(ctx, "a", id); err != nil || g.Name != "Veille" {
		t.Fatalf("Group = %+v, %v", g, err)
	}

	must(t, svc.UpdateGroup(ctx, "a", Group{ID: id, Name: "Lectures"}))
	if g, _ := svc.Group(ctx, "a", id); g.Name != "Lectures" {
		t.Fatalf("after update: %+v", g)
	}

	var ge *GroupError
	if err := svc.UpdateGroup(ctx, "a", Group{ID: id}); !errors.As(err, &ge) || ge.Field != "name" {
		t.Fatalf("invalid update: %v", err)
	}
	if _, err := svc.CreateGroup(ctx, "a", Group{Name: "Bad", Repeat: &Repeat{By: "colour"}}); !errors.As(err, &ge) || ge.Field != "repeat" {
		t.Fatalf("invalid create: %v", err)
	}
	if gs, _ := svc.Groups(ctx, "a"); len(gs) != 1 || gs[0].Name != "Lectures" {
		t.Fatalf("invalid group written: %+v", gs)
	}

	lib, err := svc.CreateLibrary(ctx, "a", Library{Status: AllStatuses, Name: "Go", Group: id, Sources: []string{"src"}})
	must(t, err)

	for name, err := range map[string]error{
		"Group":       func() error { _, err := svc.Group(ctx, "b", id); return err }(),
		"UpdateGroup": svc.UpdateGroup(ctx, "b", Group{ID: id, Name: "Mine"}),
		"DeleteGroup": svc.DeleteGroup(ctx, "b", id),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s of another user's group: %v", name, err)
		}
	}

	must(t, svc.DeleteGroup(ctx, "a", id))
	if gs, _ := svc.Groups(ctx, "a"); len(gs) != 0 {
		t.Fatalf("after delete: %+v", gs)
	}
	if l, err := svc.Library(ctx, "a", lib); err != nil || l.Group != "" {
		t.Fatalf("collection after delete: %+v, %v", l, err)
	}
}

func TestManage_LibraryInUnknownGroup(t *testing.T) {
	svc := newManage(newFakeStore(), abLogins)
	var le *LibraryError
	_, err := svc.CreateLibrary(t.Context(), "a", Library{Status: AllStatuses, Name: "Go", Group: "nope", Sources: []string{"src"}})
	if !errors.As(err, &le) || le.Field != "group" {
		t.Fatalf("CreateLibrary = %v", err)
	}
}

func TestManage_LibraryCountsGenerated(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	svc := newManage(store, abLogins)
	for i, labels := range [][]string{{"go"}, {"go", "rust"}, nil} {
		d := doc(reading.DocumentID(fmt.Sprint("d", i)), "Doc", i, labels...)
		d.User = "a"
		addDoc(t, store, d)
	}
	_, err := svc.CreateGroup(ctx, "a", Group{Name: "Par étiquette",
		Repeat: &Repeat{By: RepeatLabel, Template: Library{Status: AllStatuses, Sources: []string{"src"}}}})
	must(t, err)

	infos, err := svc.Libraries(ctx, "a")
	must(t, err)
	got := map[string]int{}
	for _, info := range infos {
		got[info.Name] = info.Count
	}
	if len(infos) != 2 || got["go"] != 2 || got["rust"] != 1 {
		t.Fatalf("Libraries = %+v", infos)
	}
}

func TestManage_GroupPreview(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	svc := newManage(store, abLogins)
	p, err := reading.NewPosition(1, "f-d1", 1, 0.5, false)
	must(t, err)
	for i, labels := range [][]string{{"rust"}, {"go", "rust"}, {"lu"}} {
		d := doc(reading.DocumentID(fmt.Sprint("d", i)), fmt.Sprint("Doc ", i), i, labels...)
		d.User = "a"
		addDoc(t, store, d)
	}
	st, err := reading.RestoreState(1, reading.Reading, p, 1, "", reading.Writer{})
	must(t, err)
	must(t, store.PutState(ctx, "a", "d1", st))
	must(t, store.PutState(ctx, "a", "d2", statusState(t, reading.Read))) // "lu" has no unread document
	must(t, store.PutSpine(ctx, reading.Spine{File: "f-d1", Docs: []reading.SpineDoc{{Hash: "a", TextLen: 100}, {Hash: "b", TextLen: 100}}}))
	gid, err := svc.CreateGroup(ctx, "a", Group{Name: "Par étiquette",
		Repeat: &Repeat{By: RepeatLabel, Template: Library{Sources: []string{"src"}, Status: NotRead}}})
	must(t, err)
	_, err = svc.CreateLibrary(ctx, "a", Library{Status: AllStatuses, Name: "Notes", Group: gid, Sources: []string{"src"}})
	must(t, err)
	_, err = svc.CreateLibrary(ctx, "a", Library{Status: AllStatuses, Name: "Seule", Sources: []string{"src"}})
	must(t, err)

	g, err := svc.Group(ctx, "a", gid)
	must(t, err)
	got, err := svc.PreviewGroup(ctx, "a", g)
	must(t, err)
	infos, err := svc.Libraries(ctx, "a")
	must(t, err)
	var want []Library
	for _, info := range infos {
		if info.Group == gid {
			want = append(want, info.Library)
		}
	}
	if len(got) != 3 || len(want) != 3 {
		t.Fatalf("preview = %+v, manifest = %+v", got, want)
	}
	for i, c := range got {
		if c.Library.Name != []string{"Notes", "go", "rust"}[i] || !libEqual(c.Library, want[i]) {
			t.Errorf("collection %d = %+v, want %+v", i, c.Library, want[i])
		}
		p, err := svc.Preview(ctx, "a", c.Library)
		must(t, err)
		if !reflect.DeepEqual(c.LibraryPreview, p) {
			t.Errorf("%s: %+v, want %+v", c.Library.Name, c.LibraryPreview, p)
		}
	}
	if d := got[1].Documents; len(d) != 1 || d[0].Doc.ID != "d1" || !d[0].HasProgress || d[0].Progress != 0.75 {
		t.Errorf("go documents = %+v", d)
	}

	unsaved, err := svc.PreviewGroup(ctx, "a", Group{Name: "Neuf", Repeat: &Repeat{By: RepeatLabel, Template: Library{Status: AllStatuses, Sources: []string{"src"}}}})
	must(t, err)
	if len(unsaved) != 3 || unsaved[0].Library.Name != "go" || unsaved[2].Library.Name != "rust" {
		t.Errorf("unsaved group preview = %+v", unsaved)
	}
}

func TestManage_CheckGroup(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	svc := newManage(store, abLogins)
	id, err := svc.CreateGroup(ctx, "a", Group{Name: "Un"})
	must(t, err)
	before, _ := store.Groups(ctx, "a")

	bad := Group{Name: "Bad", Repeat: &Repeat{By: "colour"}}
	_, createErr := svc.CreateGroup(ctx, "a", bad)
	var want, got *GroupError
	// A new group's own error has no ID: the caller never saw the generated one.
	if !errors.As(createErr, &want) || want.ID != "" {
		t.Fatalf("CreateGroup = %#v", createErr)
	}
	if err := svc.CheckGroup(ctx, "a", bad); !errors.As(err, &got) || *got != *want {
		t.Errorf("CheckGroup = %v, want %v", err, createErr)
	}
	if err := svc.CheckGroup(ctx, "a", Group{ID: id}); !errors.As(err, &got) || got.ID != id || got.Field != "name" {
		t.Errorf("update without a name: %v", err)
	}
	must(t, svc.CheckGroup(ctx, "a", Group{Name: "Deux"}))
	must(t, svc.CheckGroup(ctx, "a", Group{ID: id, Name: "Uno"}))
	if err := svc.CheckGroup(ctx, "b", Group{ID: id, Name: "Mine"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("foreign ID: %v", err)
	}
	if after, _ := store.Groups(ctx, "a"); !reflect.DeepEqual(before, after) {
		t.Errorf("CheckGroup wrote: %+v", after)
	}
}

func coll(name string, group GroupID) Library {
	return Library{Status: AllStatuses, Name: name, Group: group, Sources: []string{"src"}}
}

// orderSetup creates, in order, the items of spec: a name alone is a
// collection, "G:C" a collection C in group G (created with the group's first one).
func orderSetup(t *testing.T, svc *ManageService, spec ...string) (map[string]LibraryID, map[string]GroupID) {
	t.Helper()
	libs, groups := map[string]LibraryID{}, map[string]GroupID{}
	for _, s := range spec {
		gname, name, grouped := strings.Cut(s, ":")
		var gid GroupID
		if grouped {
			if gid = groups[gname]; gid == "" {
				var err error
				gid, err = svc.CreateGroup(t.Context(), "a", Group{Name: gname})
				must(t, err)
				groups[gname] = gid
			}
		} else {
			name = s
		}
		id, err := svc.CreateLibrary(t.Context(), "a", coll(name, gid))
		must(t, err)
		libs[name] = id
	}
	return libs, groups
}

func wantNames(t *testing.T, svc *ManageService, want ...string) {
	t.Helper()
	infos, err := svc.Libraries(t.Context(), "a")
	must(t, err)
	var got []string
	for _, i := range infos {
		got = append(got, i.Name)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func TestManage_NewItemsGoLast(t *testing.T) {
	store := newFakeStore()
	svc := newManage(store, abLogins)
	_, groups := orderSetup(t, svc, "A", "G:C", "B", "G:D")
	wantNames(t, svc, "A", "C", "D", "B")
	for _, g := range store.data.groups["a"] {
		if g.Position >= 3 {
			t.Errorf("group %s at %d", g.Name, g.Position)
		}
	}
	for _, l := range store.data.libraries["a"] {
		if siblings := map[GroupID]int{"": 3, groups["G"]: 2}[l.Group]; l.Position >= siblings {
			t.Errorf("collection %s at %d", l.Name, l.Position)
		}
	}
}

func TestManage_UpdateKeepsPlace(t *testing.T) {
	ctx := t.Context()
	svc := newManage(newFakeStore(), abLogins)
	libs, groups := orderSetup(t, svc, "A", "G:C", "B")
	for _, name := range []string{"A", "B"} {
		l := coll(name+"2", "")
		l.ID = libs[name] // Position 0, as from a form
		must(t, svc.UpdateLibrary(ctx, "a", l))
	}
	must(t, svc.UpdateGroup(ctx, "a", Group{ID: groups["G"], Name: "G2"}))
	wantNames(t, svc, "A2", "C", "B2")
}

func TestManage_RegroupGoesLast(t *testing.T) {
	ctx := t.Context()
	svc := newManage(newFakeStore(), abLogins)
	libs, groups := orderSetup(t, svc, "A", "G:C", "G:D", "H:E", "B")
	c := coll("C", groups["H"])
	c.ID = libs["C"]
	must(t, svc.UpdateLibrary(ctx, "a", c))
	wantNames(t, svc, "A", "D", "E", "C", "B")
	e := coll("E", "")
	e.ID = libs["E"]
	must(t, svc.UpdateLibrary(ctx, "a", e))
	wantNames(t, svc, "A", "D", "C", "B", "E")
}

func TestManage_DeleteGroupFreesCollectionsLast(t *testing.T) {
	svc := newManage(newFakeStore(), abLogins)
	_, groups := orderSetup(t, svc, "A", "G:C", "G:D", "H:E")
	must(t, svc.DeleteGroup(t.Context(), "a", groups["G"]))
	wantNames(t, svc, "A", "E", "C", "D")
}

func TestManage_LegacyOrderSurvivesFirstWrite(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	svc := newManage(store, abLogins)
	at := func(l Library, id LibraryID, pos int) Library { l.ID, l.Position = id, pos; return l }
	must(t, store.PutGroups(ctx, "a", []Group{{ID: "g0", Name: "G0"}, {ID: "g1", Name: "G1", Position: 1}}))
	y := at(coll("y", ""), "y", 2)
	must(t, store.PutLibraries(ctx, "a", []Library{at(coll("x", ""), "x", 0), at(coll("z", "g0"), "z", 1), y, at(coll("w", "g1"), "w", 3)}))
	wantNames(t, svc, "x", "z", "w", "y")
	y.Name = "y2"
	must(t, svc.UpdateLibrary(ctx, "a", y))
	wantNames(t, svc, "x", "z", "w", "y2")
	got := map[string]int{}
	for _, g := range store.data.groups["a"] {
		got[string(g.ID)] = g.Position
	}
	for _, l := range store.data.libraries["a"] {
		got[string(l.ID)] = l.Position
	}
	if want := map[string]int{"x": 0, "g0": 1, "g1": 2, "y": 3, "z": 0, "w": 0}; !reflect.DeepEqual(got, want) {
		t.Fatalf("positions = %v, want %v", got, want)
	}
}

func TestManage_MoveTopLevel(t *testing.T) {
	ctx := t.Context()
	svc := newManage(newFakeStore(), abLogins)
	libs, groups := orderSetup(t, svc, "A", "G:C", "B")
	must(t, svc.MoveGroup(ctx, "a", groups["G"], Up))
	wantNames(t, svc, "C", "A", "B")
	must(t, svc.MoveLibrary(ctx, "a", libs["B"], Up))
	wantNames(t, svc, "C", "B", "A")
}

func TestManage_MoveInGroup(t *testing.T) {
	ctx := t.Context()
	svc := newManage(newFakeStore(), abLogins)
	libs, _ := orderSetup(t, svc, "A", "G:C", "G:D")
	must(t, svc.MoveLibrary(ctx, "a", libs["D"], Up))
	wantNames(t, svc, "A", "D", "C")
	must(t, svc.MoveLibrary(ctx, "a", libs["D"], Down))
	wantNames(t, svc, "A", "C", "D")
}

func TestManage_MoveAtEdgeIsNoop(t *testing.T) {
	ctx := t.Context()
	svc := newManage(newFakeStore(), abLogins)
	libs, _ := orderSetup(t, svc, "A", "G:C", "G:D")
	must(t, svc.MoveLibrary(ctx, "a", libs["A"], Up))
	must(t, svc.MoveLibrary(ctx, "a", libs["D"], Down))
	wantNames(t, svc, "A", "C", "D")
}

func TestManage_MoveUnknown(t *testing.T) {
	ctx := t.Context()
	svc := newManage(newFakeStore(), abLogins)
	orderSetup(t, svc, "A")
	other, err := svc.CreateLibrary(ctx, "b", coll("B", ""))
	must(t, err)
	if err := svc.MoveLibrary(ctx, "a", "g:go", Up); !errors.Is(err, ErrNotFound) {
		t.Errorf("generated: %v", err)
	}
	if err := svc.MoveLibrary(ctx, "a", other, Up); !errors.Is(err, ErrNotFound) {
		t.Errorf("foreign: %v", err)
	}
	if err := svc.MoveGroup(ctx, "a", "nope", Up); !errors.Is(err, ErrNotFound) {
		t.Errorf("group: %v", err)
	}
}

func TestManage_MoveIgnoresInvalidStoredState(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	svc := newManage(store, abLogins)
	libs, _ := orderSetup(t, svc, "A", "B")
	stale := coll("Stale", "")
	stale.ID, stale.Sources, stale.Position = "stale", []string{"gone"}, 5
	got, err := store.Libraries(ctx, "a")
	must(t, err)
	must(t, store.PutLibraries(ctx, "a", append(got, stale)))
	must(t, svc.MoveLibrary(ctx, "a", libs["B"], Up))
	wantNames(t, svc, "B", "A", "Stale")
}

func TestManage_Order(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	svc := newManage(store, abLogins)
	d := doc("d1", "Doc", 1, "go")
	d.User = "a"
	addDoc(t, store, d)
	_, err := svc.CreateGroup(ctx, "a", Group{Name: "E"})
	must(t, err)
	g, err := svc.CreateGroup(ctx, "a", Group{Name: "G",
		Repeat: &Repeat{By: RepeatLabel, Template: Library{Status: AllStatuses, Sources: []string{"src"}}}})
	must(t, err)
	_, err = svc.CreateLibrary(ctx, "a", coll("notes", g))
	must(t, err)
	_, err = svc.CreateLibrary(ctx, "a", coll("A", ""))
	must(t, err)

	items, err := svc.Order(ctx, "a")
	must(t, err)
	if len(items) != 3 {
		t.Fatalf("items = %+v", items)
	}
	e, gi, a := items[0], items[1], items[2]
	if e.Group == nil || e.Group.Name != "E" || len(e.Collections) != 0 {
		t.Errorf("E = %+v", e)
	}
	if gi.Group == nil || gi.Group.Name != "G" || len(gi.Collections) != 1 || gi.Collections[0].Name != "notes" ||
		len(gi.Generated) != 1 || gi.Generated[0].ID != LibraryID(g)+":go" {
		t.Errorf("G = %+v", gi)
	}
	if a.Group != nil || a.Library.Name != "A" {
		t.Errorf("A = %+v", a)
	}
}

func TestManage_Suggestions(t *testing.T) {
	store := newFakeStore()
	svc := newManage(store, abLogins)
	for i, labels := range [][]string{{"Rust", "go"}, {"rust", "Émacs"}, {"go"}} {
		d := doc(reading.DocumentID(fmt.Sprint("d", i)), fmt.Sprint("Doc ", i), i, labels...)
		d.User = "a"
		d.Authors = []string{"Leblanc"}
		if i == 1 {
			d.Series, d.Source = "Arsène Lupin", "other"
		}
		addDoc(t, store, d)
	}
	gone := doc("d9", "Gone", 9, "supprimée")
	gone.User, gone.Deleted = "a", true
	addDoc(t, store, gone)
	other := doc("o1", "Other", 1, "autre")
	other.User = "b"
	addDoc(t, store, other)

	got, err := svc.Suggestions(t.Context(), "a")
	must(t, err)
	want := Suggestions{
		Labels:  []Suggestion{{"Émacs", []string{"other"}}, {"go", []string{"src"}}, {"Rust", []string{"src"}}, {"rust", []string{"other"}}},
		Authors: []Suggestion{{"Leblanc", []string{"other", "src"}}},
		Series:  []Suggestion{{"Arsène Lupin", []string{"other"}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Suggestions = %+v, want %+v", got, want)
	}
}
