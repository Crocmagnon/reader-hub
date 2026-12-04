package hub

import (
	"reflect"
	"slices"
	"testing"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// rdoc is a readeck document.
func rdoc(id reading.DocumentID, title string, labels ...string) Document {
	d := doc(id, title, 0, labels...)
	d.Source = "readeck"
	return d
}

// unreadStates gives every document an unread state.
func unreadStates(t *testing.T, docs []Document) map[reading.DocumentID]reading.State {
	t.Helper()
	states := map[reading.DocumentID]reading.State{}
	for _, d := range docs {
		states[d.ID] = statusState(t, reading.Unread)
	}
	return states
}

func repeating(id GroupID, by RepeatKey, f func(*Library)) Group {
	tpl := Library{Sources: []string{"readeck"}, Status: AllStatuses}
	if f != nil {
		f(&tpl)
	}
	return Group{ID: id, Name: "G " + string(id), Repeat: &Repeat{By: by, Template: tpl}}
}

// expand runs Expand and checks that every generated collection has members.
func expand(t *testing.T, libs []Library, groups []Group, docs []Document, states map[reading.DocumentID]reading.State) []Library {
	t.Helper()
	got := Expand(libs, groups, docs, states)
	for _, l := range got {
		if l.ID.Generated() && len(Members(l, docs, states)) == 0 {
			t.Fatalf("generated collection %q has no member", l.ID)
		}
	}
	return got
}

func wantIDs(t *testing.T, libs []Library, want ...LibraryID) {
	t.Helper()
	got := make([]LibraryID, len(libs))
	for i, l := range libs {
		got[i] = l.ID
	}
	if !slices.Equal(got, want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
}

func libByID(t *testing.T, libs []Library, id LibraryID) Library {
	t.Helper()
	i := slices.IndexFunc(libs, func(l Library) bool { return l.ID == id })
	if i < 0 {
		t.Fatalf("no library %q", id)
	}
	return libs[i]
}

func TestExpand_ByLabel(t *testing.T) {
	docs := []Document{rdoc("d1", "D1", "go", "securite"), rdoc("d2", "D2", "go"), rdoc("d3", "D3", "reseau")}
	states := unreadStates(t, docs)
	h := validLib("h", "H")
	got := expand(t, []Library{h}, []Group{repeating("veille", RepeatLabel, nil)}, docs, states)
	wantIDs(t, got, "h", "veille:go", "veille:reseau", "veille:securite")
	for _, l := range got[1:] {
		value := string(l.ID)[len("veille:"):]
		if l.Name != value || l.Group != "veille" || !slices.Equal(l.Labels, []string{value}) {
			t.Fatalf("%q: name %q, group %q, labels %v", l.ID, l.Name, l.Group, l.Labels)
		}
	}
	wantMembers(t, Members(got[1], docs, states), "d1", "d2")
}

func TestExpand_ExcludedLabelNeverGenerated(t *testing.T) {
	docs := []Document{rdoc("d1", "D1", "go", "perso"), rdoc("d2", "D2", "go")}
	states := unreadStates(t, docs)
	g := repeating("veille", RepeatLabel, func(l *Library) { l.ExcludedLabels = []string{"perso"} })
	got := expand(t, nil, []Group{g}, docs, states)
	wantIDs(t, got, "veille:go")
	wantMembers(t, Members(got[0], docs, states), "d2")
}

func TestExpand_ExcludedSeriesNeverGenerated(t *testing.T) {
	docs := []Document{withSeries(rdoc("d1", "D1"), "Arsène Lupin", 1), withSeries(rdoc("d2", "D2"), "Fondation", 1)}
	g := repeating("series", RepeatSeries, func(l *Library) { l.ExcludedSeries = []string{"Fondation"} })
	got := expand(t, nil, []Group{g}, docs, unreadStates(t, docs))
	wantIDs(t, got, "series:Arsène Lupin")
}

func TestExpand_RepeatKeyFilterIsWhitelist(t *testing.T) {
	docs := []Document{rdoc("d1", "D1", "go", "ingenierie"), rdoc("d2", "D2", "reseau")}
	g := repeating("veille", RepeatLabel, func(l *Library) { l.Labels = []string{"go", "securite", "reseau"} })
	got := expand(t, nil, []Group{g}, docs, unreadStates(t, docs))
	wantIDs(t, got, "veille:go", "veille:reseau")
}

func TestExpand_SortAndMaxPerCollection(t *testing.T) {
	docs := []Document{rdoc("d1", "C", "go"), rdoc("d2", "A", "go"), rdoc("d3", "B", "go"), rdoc("d4", "D", "rust")}
	states := unreadStates(t, docs)
	g := repeating("veille", RepeatLabel, func(l *Library) {
		l.Sort = []SortKey{{Field: SortTitle}}
		l.Max = 1
	})
	got := expand(t, nil, []Group{g}, docs, states)
	wantIDs(t, got, "veille:go", "veille:rust")
	for _, l := range got {
		if !slices.Equal(l.Sort, []SortKey{{Field: SortTitle}}) || l.Max != 1 {
			t.Fatalf("%q: sort %v, max %d", l.ID, l.Sort, l.Max)
		}
	}
	wantMembers(t, Members(got[0], docs, states), "d2")
}

func TestExpand_ReadValueNotGenerated(t *testing.T) {
	docs := []Document{rdoc("d1", "D1", "x"), rdoc("d2", "D2", "y")}
	states := unreadStates(t, docs)
	states["d1"] = statusState(t, reading.Read)
	g := repeating("veille", RepeatLabel, func(l *Library) { l.Status = NotRead })
	got := expand(t, nil, []Group{g}, docs, states)
	wantIDs(t, got, "veille:y")
}

func TestExpand_ByAuthor(t *testing.T) {
	d1 := rdoc("d1", "D1")
	d1.Authors = []string{"Leblanc", "Verne"}
	docs := []Document{d1, rdoc("d2", "D2")}
	states := unreadStates(t, docs)
	got := expand(t, nil, []Group{repeating("g", RepeatAuthor, nil)}, docs, states)
	wantIDs(t, got, "g:Leblanc", "g:Verne")
	for _, l := range got {
		wantMembers(t, Members(l, docs, states), "d1")
	}
	if a := libByID(t, got, "g:Verne").Authors; !slices.Equal(a, []string{"Verne"}) {
		t.Fatalf("authors = %v", a)
	}

	g := repeating("g", RepeatAuthor, func(l *Library) { l.Authors = []string{"Verne"} })
	wantIDs(t, expand(t, nil, []Group{g}, docs, states), "g:Verne")
}

func TestExpand_BySeries(t *testing.T) {
	d1, d2, d3 := rdoc("d1", "D1"), rdoc("d2", "D2"), rdoc("d3", "D3")
	d1.Series, d2.Series = "Dune", "Dune"
	docs := []Document{d1, d2, d3}
	states := unreadStates(t, docs)
	got := expand(t, nil, []Group{repeating("g", RepeatSeries, nil)}, docs, states)
	wantIDs(t, got, "g:Dune")
	if !slices.Equal(got[0].Series, []string{"Dune"}) {
		t.Fatalf("series = %v", got[0].Series)
	}
	wantMembers(t, Members(got[0], docs, states), "d1", "d2")
}

func TestExpand_ValuesSortCaseInsensitive(t *testing.T) {
	docs := []Document{
		rdoc("d1", "D1", "b"), rdoc("d2", "D2", "A"), rdoc("d3", "D3", "rust"), rdoc("d4", "D4", "Z"),
		rdoc("d5", "D5", "sécurité"), rdoc("d6", "D6", "réseau"),
	}
	got := expand(t, nil, []Group{repeating("g", RepeatLabel, nil)}, docs, unreadStates(t, docs))
	// Accents fold as on the device: réseau before rust.
	wantIDs(t, got, "g:A", "g:b", "g:réseau", "g:rust", "g:sécurité", "g:Z")
}

func TestExpand_PlainGroupGeneratesNothing(t *testing.T) {
	docs := []Document{rdoc("d1", "D1", "go")}
	h := validLib("h", "H")
	h.Group = "plain"
	libs := []Library{h}
	got := expand(t, libs, []Group{{ID: "plain", Name: "Plain"}}, docs, unreadStates(t, docs))
	if !reflect.DeepEqual(got, []Library{h}) {
		t.Fatalf("got %v, want %v", got, libs)
	}
}

func TestExpand_HandMadeBeforeGenerated(t *testing.T) {
	docs := []Document{rdoc("d1", "D1", "go"), rdoc("d2", "D2", "rust")}
	notes := validLib("notes", "Notes")
	notes.Group = "g"
	a := validLib("a", "A")
	a.Position = 1
	got := expand(t, []Library{a, notes}, []Group{repeating("g", RepeatLabel, nil)}, docs, unreadStates(t, docs))
	wantIDs(t, got, "notes", "g:go", "g:rust", "a")
}
