package hub

import (
	"cmp"
	"math"
	"slices"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// last is the position that puts an item last among its siblings.
const last = math.MaxInt

// arrange sorts groups and libs stably by Position, then renumbers them in
// place: the top level (collections without a group and groups, merged by
// position, a collection first on a tie) gets 0..n, and each group's
// collections get 0..k in their sorted order.
func arrange(groups []Group, libs []Library) {
	slices.SortStableFunc(groups, func(a, b Group) int { return cmp.Compare(a.Position, b.Position) })
	slices.SortStableFunc(libs, func(a, b Library) int { return cmp.Compare(a.Position, b.Position) })
	top, g := 0, 0
	inGroup := map[GroupID]int{}
	for i := range libs {
		if id := libs[i].Group; id != "" {
			libs[i].Position = inGroup[id]
			inGroup[id]++
			continue
		}
		for ; g < len(groups) && groups[g].Position < libs[i].Position; g++ {
			groups[g].Position = top
			top++
		}
		libs[i].Position = top
		top++
	}
	for ; g < len(groups); g++ {
		groups[g].Position = top
		top++
	}
}

// OrderItem is a top-level item of the display order. Group nil means Library
// is a collection without a group; otherwise Collections are the group's
// hand-made collections, in order, and Generated its generated ones.
type OrderItem struct {
	Group                  *Group
	Library                Library
	Collections, Generated []Library
}

// displayTree returns every top-level item in display order, empty groups
// included. It arranges clones: its arguments are never changed.
func displayTree(libs []Library, groups []Group, docs []Document, states map[reading.DocumentID]reading.State) []OrderItem {
	libs, groups = slices.Clone(libs), slices.Clone(groups)
	arrange(groups, libs)
	byID := make(map[reading.DocumentID]Document, len(docs))
	for _, d := range docs {
		byID[d.ID] = d
	}
	// After arrange, the top level is numbered 0..n: index items by it.
	n := len(groups)
	for _, l := range libs {
		if l.Group == "" {
			n++
		}
	}
	items := make([]OrderItem, n)
	at := map[GroupID]*OrderItem{}
	for i, g := range groups {
		items[g.Position] = OrderItem{Group: &groups[i], Generated: generated(g, docs, byID, states)}
		at[g.ID] = &items[g.Position]
	}
	for _, l := range libs {
		if l.Group == "" {
			items[l.Position].Library = l
		} else {
			at[l.Group].Collections = append(at[l.Group].Collections, l)
		}
	}
	return items
}
