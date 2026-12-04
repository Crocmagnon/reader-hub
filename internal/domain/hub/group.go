package hub

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// GroupID identifies a group, with the same rules as a LibraryID.
type GroupID string

// RepeatKey is the document field a repeating group generates one collection per value of.
type RepeatKey string

const (
	RepeatLabel  RepeatKey = "label"
	RepeatAuthor RepeatKey = "author"
	RepeatSeries RepeatKey = "series"
)

// Group gathers collections: the hand-made ones whose Group is its ID and,
// when Repeat is set, one generated collection per value of a key.
type Group struct {
	ID       GroupID
	Name     string
	Repeat   *Repeat // nil: a plain group, filled by hand only
	Position int     // display order, see arrange
}

// Repeat generates one collection per value of By among the documents
// Template keeps. The template's ID, Name and Group are ignored.
type Repeat struct {
	By       RepeatKey
	Template Library
}

// Generated tells a generated collection's ID (group ID ":" value) from a hand-made one.
func (id LibraryID) Generated() bool { return strings.Contains(string(id), ":") }

// Expand returns libs and each repeating group's generated collections, in
// display order: per top-level item, the lone collection, or the group's
// hand-made collections then its generated ones. A generated collection is
// never empty: its value comes from a document the template keeps, and
// Members keeps the first one under any maximum.
func Expand(libs []Library, groups []Group, docs []Document, states map[reading.DocumentID]reading.State) []Library {
	var out []Library
	for _, it := range displayTree(libs, groups, docs, states) {
		if it.Group == nil {
			out = append(out, it.Library)
			continue
		}
		out = append(out, it.Collections...)
		out = append(out, it.Generated...)
	}
	return out
}

// generated returns the collections g generates, in alphabetical order; none for a plain group.
func generated(g Group, docs []Document, byID map[reading.DocumentID]Document, states map[reading.DocumentID]reading.State) []Library {
	if g.Repeat == nil {
		return nil
	}
	tpl := g.Repeat.Template
	filter := tpl
	filter.Sort, filter.Max = nil, 0
	whitelist := *repeatFilter(g.Repeat.By, &filter)
	seen := map[string]bool{}
	for _, id := range Members(filter, docs, states) {
		for _, v := range repeatValues(g.Repeat.By, byID[id]) {
			// Kept documents carry no excluded label nor excluded series, so none becomes a value.
			if v != "" && (len(whitelist) == 0 || slices.Contains(whitelist, v)) {
				seen[v] = true
			}
		}
	}
	values := slices.SortedFunc(maps.Keys(seen), func(a, b string) int {
		return cmp.Or(strings.Compare(Fold(a), Fold(b)), strings.Compare(a, b))
	})
	out := make([]Library, 0, len(values))
	for _, v := range values {
		l := tpl
		l.ID, l.Name, l.Group = LibraryID(string(g.ID)+":"+v), v, g.ID
		*repeatFilter(g.Repeat.By, &l) = []string{v}
		out = append(out, l)
	}
	return out
}

func repeatValues(by RepeatKey, d Document) []string {
	switch by {
	case RepeatLabel:
		return d.Labels
	case RepeatAuthor:
		return d.Authors
	case RepeatSeries:
		return []string{d.Series}
	}
	return nil
}

// repeatFilter returns l's filter on the key by.
func repeatFilter(by RepeatKey, l *Library) *[]string {
	switch by {
	case RepeatAuthor:
		return &l.Authors
	case RepeatSeries:
		return &l.Series
	}
	return &l.Labels
}
