package hub

import (
	"cmp"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

type LibraryID string

// StatusFilter is the set of reading statuses a collection keeps. The empty
// set is invalid. The stored values (sqlite) are these bits: never renumber them.
type StatusFilter int

const (
	Unread StatusFilter = 1 << iota
	Reading
	Read

	AllStatuses = Unread | Reading | Read
	// NotRead keeps documents not read yet: unread and being read.
	NotRead = Unread | Reading
)

// Has reports whether f keeps documents of status s.
func (f StatusFilter) Has(s reading.Status) bool { return f&(1<<s) != 0 }

type SortField string

const (
	SortAdded SortField = "added"
	SortTitle SortField = "title"
	// SortAuthor and SortSeries put documents without the value last in both directions.
	SortAuthor SortField = "author"
	SortSeries SortField = "series"
	// SortRandom shuffles at every build; it is only valid as the first key.
	SortRandom SortField = "random"
)

type SortKey struct {
	Field SortField
	Desc  bool
}

// Library is a filtered, sorted view over a user's documents.
type Library struct {
	ID      LibraryID
	Name    string
	Group   GroupID // empty: no group
	Sources []string
	Labels  []string // any of; empty = all
	Authors []string // any of; empty = all
	Series  []string // any of; empty = all
	// ExcludedLabels: none of; empty = nothing excluded. Wins over Labels.
	ExcludedLabels []string
	// ExcludedSeries: none of; empty = nothing excluded. Wins over Series; a
	// document without a series is never excluded.
	ExcludedSeries []string
	Status         StatusFilter
	Sort           []SortKey
	Max            int // 0 = no maximum; documents being read are kept beyond it
	Position       int // display order, see arrange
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
		if len(lib.Authors) > 0 && !slices.ContainsFunc(d.Authors, func(a string) bool { return slices.Contains(lib.Authors, a) }) {
			continue
		}
		if len(lib.Series) > 0 && !slices.Contains(lib.Series, d.Series) {
			continue
		}
		if d.Series != "" && slices.Contains(lib.ExcludedSeries, d.Series) {
			continue
		}
		if !lib.Status.Has(states[d.ID].Status()) {
			continue
		}
		in = append(in, d)
	}
	if len(lib.Sort) > 0 && lib.Sort[0].Field == SortRandom {
		rand.Shuffle(len(in), func(i, j int) { in[i], in[j] = in[j], in[i] })
	} else {
		sortDocuments(in, lib.Sort)
	}
	ids := make([]reading.DocumentID, 0, len(in))
	for i, d := range in {
		if lib.Max == 0 || i < lib.Max || states[d.ID].Status() == reading.Reading {
			ids = append(ids, d.ID)
		}
	}
	return ids
}

func sortDocuments(in []Document, keys []SortKey) {
	slices.SortFunc(in, func(a, b Document) int {
		for _, k := range keys {
			var c int
			missing := false
			switch k.Field {
			case SortAdded:
				c = a.AddedAt.Compare(b.AddedAt)
			case SortTitle:
				c = strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
			case SortAuthor:
				c, missing = compareValues(firstAuthor(a), firstAuthor(b))
			case SortSeries:
				c, missing = compareValues(Fold(a.Series), Fold(b.Series))
				if c == 0 && !missing {
					c = cmp.Compare(a.SeriesIndex, b.SeriesIndex)
				}
			}
			if k.Desc && !missing {
				c = -c
			}
			if c != 0 {
				return c
			}
		}
		return cmp.Or(a.AddedAt.Compare(b.AddedAt), cmp.Compare(a.ID, b.ID))
	})
}

func firstAuthor(d Document) string {
	if len(d.Authors) == 0 {
		return ""
	}
	return Fold(d.Authors[0])
}

// ponytail: folds the Latin accents French uses only; a full collation needs golang.org/x/text, not worth a dependency.
var accents = strings.NewReplacer("à", "a", "â", "a", "ä", "a", "á", "a", "ç", "c", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"î", "i", "ï", "i", "í", "i", "ô", "o", "ö", "o", "ó", "o", "ù", "u", "û", "u", "ü", "u", "ú", "u", "ÿ", "y", "ñ", "n", "œ", "oe", "æ", "ae")

// Fold lowercases s and strips its accents, to sort names as the devices do.
func Fold(s string) string { return accents.Replace(strings.ToLower(s)) }

// compareValues compares two folded sort values; an empty one sorts last.
// missing reports that exactly one is empty, so the caller must not reverse it for Desc.
func compareValues(a, b string) (c int, missing bool) {
	switch {
	case a == b:
		return 0, false
	case a == "":
		return 1, true
	case b == "":
		return -1, true
	}
	return strings.Compare(a, b), false
}
