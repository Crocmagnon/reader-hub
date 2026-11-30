package hub

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

type LibraryID string

// StatusFilter filters documents by reading status. The zero value is Any.
type StatusFilter int

const (
	Any StatusFilter = iota
	// NotRead keeps documents not read yet: unread and being read.
	NotRead
)

type SortField string

const (
	SortAdded SortField = "added"
	SortTitle SortField = "title"
)

type SortKey struct {
	Field SortField
	Desc  bool
}

// Library is a filtered, sorted view over a user's documents.
type Library struct {
	ID      LibraryID
	Name    string
	Sources []string
	Labels  []string // any of; empty = all
	// ExcludedLabels: none of; empty = nothing excluded. Wins over Labels.
	ExcludedLabels []string
	Status         StatusFilter
	Sort           []SortKey
	Max            int // 0 = no maximum; documents being read are kept beyond it
}

// Members returns the IDs of the documents in lib, in order: the index is the rank.
// Deleted documents are never members; a document without a state counts as unread.
func Members(lib Library, docs []Document, states map[reading.DocumentID]reading.State) []reading.DocumentID {
	var in []Document
	for _, d := range docs {
		if d.Deleted || !slices.Contains(lib.Sources, d.Source) {
			continue
		}
		if len(lib.Labels) > 0 && !slices.ContainsFunc(d.Labels, func(l string) bool { return slices.Contains(lib.Labels, l) }) {
			continue
		}
		if slices.ContainsFunc(d.Labels, func(l string) bool { return slices.Contains(lib.ExcludedLabels, l) }) {
			continue
		}
		if lib.Status == NotRead && states[d.ID].Status() == reading.Read {
			continue
		}
		in = append(in, d)
	}
	slices.SortFunc(in, func(a, b Document) int {
		for _, k := range lib.Sort {
			var c int
			switch k.Field {
			case SortAdded:
				c = a.AddedAt.Compare(b.AddedAt)
			case SortTitle:
				c = strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
			}
			if k.Desc {
				c = -c
			}
			if c != 0 {
				return c
			}
		}
		return cmp.Or(a.AddedAt.Compare(b.AddedAt), cmp.Compare(a.ID, b.ID))
	})
	ids := make([]reading.DocumentID, 0, len(in))
	for i, d := range in {
		if lib.Max == 0 || i < lib.Max || states[d.ID].Status() == reading.Reading {
			ids = append(ids, d.ID)
		}
	}
	return ids
}
