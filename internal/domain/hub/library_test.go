package hub

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

var day0 = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

func doc(id reading.DocumentID, title string, addedDay int, labels ...string) Document {
	return Document{ID: id, User: "alice", Source: "src", Title: title, Labels: labels,
		AddedAt: day0.AddDate(0, 0, addedDay), File: reading.FileVersion("f-" + id)}
}

func statusState(t *testing.T, st reading.Status) reading.State {
	t.Helper()
	s, err := reading.RestoreState(1, st, reading.Position{}, 0, "", reading.Writer{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func wantMembers(t *testing.T, got []reading.DocumentID, want ...reading.DocumentID) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("members = %v, want %v", got, want)
	}
}

func TestMembers_StatusSet(t *testing.T) {
	docs := []Document{doc("a", "A", 0), doc("b", "B", 1), doc("c", "C", 2)}
	states := map[reading.DocumentID]reading.State{
		"a": statusState(t, reading.Unread),
		"b": statusState(t, reading.Reading),
		"c": statusState(t, reading.Read),
	}
	docs = append(docs, doc("d", "D", 3)) // no state: unread
	lib := Library{ID: "l", Sources: []string{"src"}, Status: NotRead, Sort: []SortKey{{Field: SortAdded}}}
	wantMembers(t, Members(lib, docs, states), "a", "b", "d")

	lib.Status = AllStatuses
	wantMembers(t, Members(lib, docs, states), "a", "b", "c", "d")

	lib.Status = Reading
	wantMembers(t, Members(lib, docs, states), "b")

	lib.Status = Unread | Read
	wantMembers(t, Members(lib, docs, states), "a", "c", "d")
}

func TestMembers_LabelsAnyOf(t *testing.T) {
	docs := []Document{doc("a", "A", 0, "go"), doc("b", "B", 1, "rust", "tech"), doc("c", "C", 2, "cooking"), doc("d", "D", 3)}
	lib := Library{Status: AllStatuses, ID: "l", Sources: []string{"src"}, Labels: []string{"go", "tech"}, Sort: []SortKey{{Field: SortAdded}}}
	wantMembers(t, Members(lib, docs, nil), "a", "b")

	lib.Labels = nil
	wantMembers(t, Members(lib, docs, nil), "a", "b", "c", "d")

	lib.Sources = []string{"miniflux"}
	wantMembers(t, Members(lib, docs, nil))
}

func TestMembers_SortByTitleThenAdded(t *testing.T) {
	docs := []Document{
		doc("z", "beta", 5),
		doc("y", "Alpha", 3),
		doc("x", "alpha", 1),
		doc("w", "Gamma", 0),
		doc("v", "alpha", 1), // same title and date as x: ID breaks the tie
	}
	lib := Library{Status: AllStatuses, ID: "l", Sources: []string{"src"}, Sort: []SortKey{{Field: SortTitle}}}
	wantMembers(t, Members(lib, docs, nil), "v", "x", "y", "z", "w")

	lib.Sort = []SortKey{{Field: SortTitle, Desc: true}}
	wantMembers(t, Members(lib, docs, nil), "w", "z", "v", "x", "y")

	lib.Sort = []SortKey{{Field: SortAdded, Desc: true}}
	wantMembers(t, Members(lib, docs, nil), "z", "y", "v", "x", "w")
}

func TestMembers_ExcludesDeleted(t *testing.T) {
	gone := doc("b", "B", 1)
	gone.Deleted = true
	docs := []Document{doc("a", "A", 0), gone}
	lib := Library{Status: AllStatuses, ID: "l", Sources: []string{"src"}, Sort: []SortKey{{Field: SortAdded}}}
	wantMembers(t, Members(lib, docs, nil), "a")
}

func maxFixture(t *testing.T, day1 reading.Status, max int) []reading.DocumentID {
	t.Helper()
	docs := []Document{doc("d1", "1", 1), doc("d2", "2", 2), doc("d3", "3", 3), doc("d4", "4", 4), doc("d5", "5", 5)}
	states := map[reading.DocumentID]reading.State{"d1": statusState(t, day1)}
	lib := Library{ID: "l", Sources: []string{"src"}, Status: NotRead, Max: max,
		Sort: []SortKey{{Field: SortAdded, Desc: true}}}
	return Members(lib, docs, states)
}

func TestMembers_MaxCount(t *testing.T) {
	wantMembers(t, maxFixture(t, reading.Unread, 3), "d5", "d4", "d3")
}

func TestMembers_MaxKeepsReading(t *testing.T) {
	wantMembers(t, maxFixture(t, reading.Reading, 3), "d5", "d4", "d3", "d1")
	wantMembers(t, maxFixture(t, reading.Read, 3), "d5", "d4", "d3")
}

func TestMembers_MaxZeroIsUnlimited(t *testing.T) {
	wantMembers(t, maxFixture(t, reading.Unread, 0), "d5", "d4", "d3", "d2", "d1")
}

func TestMembers_ExcludedLabels(t *testing.T) {
	docs := []Document{doc("a", "A", 0, "go"), doc("b", "B", 1, "go", "hors-liseuse"), doc("c", "C", 2)}
	lib := Library{Status: AllStatuses, ID: "l", Sources: []string{"src"}, ExcludedLabels: []string{"hors-liseuse"}, Sort: []SortKey{{Field: SortAdded}}}
	wantMembers(t, Members(lib, docs, nil), "a", "c")

	lib.Labels = []string{"go"}
	wantMembers(t, Members(lib, docs, nil), "a")
}

func TestMembers_ExcludedSeries(t *testing.T) {
	docs := []Document{withSeries(doc("a", "A", 0), "Arsène Lupin", 1), withSeries(doc("b", "B", 1), "Fondation", 1), doc("c", "C", 2)}
	lib := Library{Status: AllStatuses, ID: "l", Sources: []string{"src"}, ExcludedSeries: []string{"Fondation"}, Sort: []SortKey{{Field: SortAdded}}}
	wantMembers(t, Members(lib, docs, nil), "a", "c")

	lib.Series = []string{"Fondation", "Arsène Lupin"}
	wantMembers(t, Members(lib, docs, nil), "a")
}

func withAuthors(d Document, authors ...string) Document { d.Authors = authors; return d }

func withSeries(d Document, series string, index float64) Document {
	d.Series, d.SeriesIndex = series, index
	return d
}

func TestMembers_AuthorsFilter(t *testing.T) {
	docs := []Document{
		withAuthors(doc("a", "A", 0), "Leblanc"),
		withAuthors(doc("b", "B", 1), "Verne", "Leblanc"),
		withAuthors(doc("c", "C", 2), "Hugo"),
	}
	lib := Library{Status: AllStatuses, ID: "l", Sources: []string{"src"}, Authors: []string{"Leblanc"}, Sort: []SortKey{{Field: SortAdded}}}
	wantMembers(t, Members(lib, docs, nil), "a", "b")
}

func TestMembers_SeriesFilter(t *testing.T) {
	docs := []Document{
		withSeries(doc("a", "A", 0), "Arsène Lupin", 1),
		withSeries(doc("b", "B", 1), "Fantômas", 1),
		doc("c", "C", 2),
	}
	lib := Library{Status: AllStatuses, ID: "l", Sources: []string{"src"}, Series: []string{"Arsène Lupin"}, Sort: []SortKey{{Field: SortAdded}}}
	wantMembers(t, Members(lib, docs, nil), "a")
}

func TestMembers_SortAuthor(t *testing.T) {
	docs := []Document{
		withAuthors(doc("z", "Z", 0), "zola"),
		withAuthors(doc("b", "B", 1), "Balzac"),
		doc("n", "N", 2),
		withAuthors(doc("e", "E", 3), "Émile"),
	}
	lib := Library{Status: AllStatuses, ID: "l", Sources: []string{"src"}, Sort: []SortKey{{Field: SortAuthor}}}
	wantMembers(t, Members(lib, docs, nil), "b", "e", "z", "n")
	lib.Sort[0].Desc = true
	wantMembers(t, Members(lib, docs, nil), "z", "e", "b", "n")
}

func TestMembers_SortSeries(t *testing.T) {
	docs := []Document{
		withSeries(doc("l25", "A", 0), "Arsène Lupin", 2.5),
		withSeries(doc("l1", "B", 1), "Arsène Lupin", 1),
		doc("n", "C", 2),
		withSeries(doc("f1", "D", 3), "Fantômas", 1),
		withSeries(doc("e1", "E", 4), "Écume", 1),
	}
	lib := Library{Status: AllStatuses, ID: "l", Sources: []string{"src"}, Sort: []SortKey{{Field: SortSeries}}}
	wantMembers(t, Members(lib, docs, nil), "l1", "l25", "e1", "f1", "n")
	lib.Sort[0].Desc = true
	wantMembers(t, Members(lib, docs, nil), "f1", "e1", "l25", "l1", "n")
}

func randomLib(max int) (Library, []Document, map[reading.DocumentID]reading.State) {
	var docs []Document
	for i := range 20 {
		docs = append(docs, doc(reading.DocumentID(fmt.Sprintf("d%02d", i)), "t", i))
	}
	lib := Library{ID: "l", Sources: []string{"src"}, Status: AllStatuses, Max: max, Sort: []SortKey{{Field: SortRandom}, {Field: SortTitle}}}
	return lib, docs, nil
}

func TestMembers_RandomIsAPermutation(t *testing.T) {
	lib, docs, states := randomLib(0)
	got := Members(lib, docs, states)
	if len(got) != 20 {
		t.Fatalf("len = %d, want 20", len(got))
	}
	want := make([]reading.DocumentID, len(docs))
	for i, d := range docs {
		want[i] = d.ID
	}
	slices.Sort(got)
	wantMembers(t, got, want...)
}

func TestMembers_RandomDrawsAgain(t *testing.T) {
	lib, docs, states := randomLib(0)
	first := Members(lib, docs, states)
	for range 5 {
		if !slices.Equal(first, Members(lib, docs, states)) {
			return
		}
	}
	t.Fatal("six builds gave the same order")
}

func TestMembers_RandomKeepsMaxAndReading(t *testing.T) {
	lib, docs, _ := randomLib(5)
	states := map[reading.DocumentID]reading.State{"d00": statusState(t, reading.Reading), "d19": statusState(t, reading.Reading)}
	for range 20 {
		got := Members(lib, docs, states)
		if !slices.Contains(got, "d00") || !slices.Contains(got, "d19") {
			t.Fatalf("a document being read was dropped: %v", got)
		}
		if len(got) < 5 || len(got) > 7 {
			t.Fatalf("len = %d, want 5 to 7", len(got))
		}
	}
}
