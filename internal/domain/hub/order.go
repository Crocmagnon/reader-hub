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
// collections get 0..k in their sorted order. A collection whose group is not
// in groups counts as one without a group.
func arrange(groups []Group, libs []Library) {
	slices.SortStableFunc(groups, func(a, b Group) int { return cmp.Compare(a.Position, b.Position) })
	slices.SortStableFunc(libs, func(a, b Library) int { return cmp.Compare(a.Position, b.Position) })
	top, g := 0, 0
	inGroup := make(map[GroupID]int, len(groups))
	for _, gr := range groups {
		inGroup[gr.ID] = 0
	}
	for i := range libs {
		if k, ok := inGroup[libs[i].Group]; ok {
			libs[i].Position = k
			inGroup[libs[i].Group]++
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
	items := make([]OrderItem, len(groups)+len(libs))
	top := len(groups)
	at := map[GroupID]*OrderItem{}
	for i, g := range groups {
		items[g.Position] = OrderItem{Group: &groups[i], Generated: generated(g, docs, byID, states)}
		at[g.ID] = &items[g.Position]
	}
	for _, l := range libs {
		if it := at[l.Group]; it != nil {
			it.Collections = append(it.Collections, l)
		} else {
			items[l.Position].Library = l
			top++
		}
	}
	return items[:top]
}
