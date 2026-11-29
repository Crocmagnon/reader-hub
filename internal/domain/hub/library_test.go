package hub

import (
	"slices"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

var day0 = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

func doc(id reading.DocumentID, title string, addedDay int, labels ...string) Document {
	return Document{ID: id, User: "alice", Source: "readeck", Title: title, Labels: labels,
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

func TestMembers_NotReadIncludesReading(t *testing.T) {
	docs := []Document{doc("a", "A", 0), doc("b", "B", 1), doc("c", "C", 2)}
	states := map[reading.DocumentID]reading.State{
		"a": statusState(t, reading.Unread),
		"b": statusState(t, reading.Reading),
		"c": statusState(t, reading.Read),
	}
	lib := Library{ID: "l", Sources: []string{"readeck"}, Status: NotRead, Sort: []SortKey{{Field: SortAdded}}}
	wantMembers(t, Members(lib, docs, states), "a", "b")

	lib.Status = Any
	wantMembers(t, Members(lib, docs, states), "a", "b", "c")
}

func TestMembers_LabelsAnyOf(t *testing.T) {
	docs := []Document{doc("a", "A", 0, "go"), doc("b", "B", 1, "rust", "tech"), doc("c", "C", 2, "cooking"), doc("d", "D", 3)}
	lib := Library{ID: "l", Sources: []string{"readeck"}, Labels: []string{"go", "tech"}, Sort: []SortKey{{Field: SortAdded}}}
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
	lib := Library{ID: "l", Sources: []string{"readeck"}, Sort: []SortKey{{Field: SortTitle}}}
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
	lib := Library{ID: "l", Sources: []string{"readeck"}, Sort: []SortKey{{Field: SortAdded}}}
	wantMembers(t, Members(lib, docs, nil), "a")
}
