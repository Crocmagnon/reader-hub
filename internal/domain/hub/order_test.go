package hub

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func placed(id LibraryID, pos int, group GroupID) Library {
	l := validLib(id, strings.ToUpper(string(id)))
	l.Position, l.Group = pos, group
	return l
}

// treeString renders items as "a g{c,d} b".
func treeString(items []OrderItem) string {
	var parts []string
	for _, it := range items {
		if it.Group == nil {
			parts = append(parts, string(it.Library.ID))
			continue
		}
		var ids []string
		for _, l := range slices.Concat(it.Collections, it.Generated) {
			ids = append(ids, string(l.ID))
		}
		parts = append(parts, fmt.Sprintf("%s{%s}", it.Group.ID, strings.Join(ids, ",")))
	}
	return strings.Join(parts, " ")
}

func TestDisplayTree_TopLevelSharesOneNumbering(t *testing.T) {
	groups := []Group{{ID: "g", Name: "G", Position: 1}}
	libs := []Library{placed("a", 0, ""), placed("b", 2, ""), placed("c", 0, "g"), placed("d", 1, "g")}
	if got := treeString(displayTree(libs, groups, nil, nil)); got != "a g{c,d} b" {
		t.Fatalf("tree = %q", got)
	}
	wantIDs(t, Expand(libs, groups, nil, nil), "a", "c", "d", "b")
}

func TestDisplayTree_TiesPutCollectionsFirst(t *testing.T) {
	groups := []Group{{ID: "g0", Name: "G0"}, {ID: "g1", Name: "G1", Position: 1}}
	libs := []Library{placed("x", 0, ""), placed("y", 1, ""), placed("z", 0, "g0")}
	gBefore, lBefore := slices.Clone(groups), slices.Clone(libs)
	if got := treeString(displayTree(libs, groups, nil, nil)); got != "x g0{z} y g1{}" {
		t.Fatalf("tree = %q", got)
	}
	if !reflect.DeepEqual(groups, gBefore) || !reflect.DeepEqual(libs, lBefore) {
		t.Fatalf("arguments changed: %+v %+v", groups, libs)
	}
}

func TestExpand_UnknownGroupIsTopLevel(t *testing.T) {
	groups := []Group{{ID: "g", Name: "G"}}
	libs := []Library{placed("a", 0, "gone"), placed("b", 1, ""), placed("c", 0, "g")}
	wantIDs(t, Expand(libs, groups, nil, nil), "a", "c", "b")
}
