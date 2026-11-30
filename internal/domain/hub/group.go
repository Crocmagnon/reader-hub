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
	ID     GroupID
	Name   string
	Repeat *Repeat // nil: a plain group, filled by hand only
}

// Repeat generates one collection per value of By among the documents
// Template keeps. The template's ID, Name and Group are ignored.
type Repeat struct {
	By       RepeatKey
	Template Library
}

// Generated tells a generated collection's ID (group ID ":" value) from a hand-made one.
func (id LibraryID) Generated() bool { return strings.Contains(string(id), ":") }

// Expand returns libs, then each repeating group's generated collections, in
// group order. A generated collection is never empty: its value comes from a
// document the template keeps, and Members keeps the first one under any maximum.
func Expand(libs []Library, groups []Group, docs []Document, states map[reading.DocumentID]reading.State) []Library {
	out := slices.Clone(libs)
	byID := make(map[reading.DocumentID]Document, len(docs))
	for _, d := range docs {
		byID[d.ID] = d
	}
	for _, g := range groups {
		if g.Repeat == nil {
			continue
		}
		tpl := g.Repeat.Template
		filter := tpl
		filter.Sort, filter.Max = nil, 0
		whitelist := *repeatFilter(g.Repeat.By, &filter)
		seen := map[string]bool{}
		for _, id := range Members(filter, docs, states) {
			for _, v := range repeatValues(g.Repeat.By, byID[id]) {
				// Kept documents carry no excluded label, so none becomes a value.
				if v != "" && (len(whitelist) == 0 || slices.Contains(whitelist, v)) {
					seen[v] = true
				}
			}
		}
		values := slices.SortedFunc(maps.Keys(seen), func(a, b string) int {
			return cmp.Or(strings.Compare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
		})
		for _, v := range values {
			l := tpl
			l.ID, l.Name, l.Group = LibraryID(string(g.ID)+":"+v), v, g.ID
			*repeatFilter(g.Repeat.By, &l) = []string{v}
			out = append(out, l)
		}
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
