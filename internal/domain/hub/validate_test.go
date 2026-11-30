package hub

import (
	"errors"
	"testing"
)

func validLib(id LibraryID, name string) Library {
	return Library{ID: id, Name: name, Sources: []string{"readeck"}, Status: Reading,
		Sort: []SortKey{{Field: SortAdded, Desc: true}, {Field: SortTitle}}}
}

func TestValidateLibraries(t *testing.T) {
	with := func(f func(*Library)) []Library {
		l := validLib("x", "X")
		f(&l)
		return []Library{validLib("ok", "OK"), l}
	}
	valid := []Library{validLib("readeck", "A"), validLib("flux", "B"), validLib("0123456789abcdef", "C"), validLib("a_b-c", "D")}
	if err := ValidateLibraries(valid, nil, []string{"readeck"}); err != nil {
		t.Fatalf("valid list: %v", err)
	}
	for _, f := range []SortField{SortAuthor, SortSeries, SortRandom} {
		l := validLib("s", "S")
		l.Sort = []SortKey{{Field: f}}
		if err := ValidateLibraries([]Library{l}, nil, []string{"readeck"}); err != nil {
			t.Fatalf("sort %q: %v", f, err)
		}
	}
	if err := ValidateLibraries(nil, nil, nil); err != nil {
		t.Fatalf("empty list: %v", err)
	}
	grouped := validLib("g", "G")
	grouped.Group = "veille"
	if err := ValidateLibraries([]Library{grouped}, []Group{{ID: "veille", Name: "Veille"}}, []string{"readeck"}); err != nil {
		t.Fatalf("collection in an existing group: %v", err)
	}

	tests := []struct {
		name    string
		libs    []Library
		id      LibraryID
		field   string
		problem Problem
	}{
		{"uppercase id", with(func(l *Library) { l.ID = "Read" }), "Read", "id", ProblemInvalid},
		{"reserved id", with(func(l *Library) { l.ID = "new" }), "new", "id", ProblemInvalid},
		{"slash id", with(func(l *Library) { l.ID = "a/b" }), "a/b", "id", ProblemInvalid},
		{"empty id", with(func(l *Library) { l.ID = "" }), "", "id", ProblemRequired},
		{"duplicate id", []Library{validLib("a", "A"), validLib("b", "B"), validLib("a", "C")}, "a", "id", ProblemDuplicate},
		{"empty name", with(func(l *Library) { l.Name = "" }), "x", "name", ProblemRequired},
		{"slash name", with(func(l *Library) { l.Name = "a/b" }), "x", "name", ProblemInvalid},
		{"dot name", with(func(l *Library) { l.Name = "." }), "x", "name", ProblemInvalid},
		{"dotdot name", with(func(l *Library) { l.Name = ".." }), "x", "name", ProblemInvalid},
		{"control name", with(func(l *Library) { l.Name = "a\tb" }), "x", "name", ProblemInvalid},
		{"duplicate name", []Library{validLib("a", "Same"), validLib("b", "Same")}, "b", "name", ProblemDuplicate},
		{"no source", with(func(l *Library) { l.Sources = nil }), "x", "sources", ProblemRequired},
		{"unknown source", with(func(l *Library) { l.Sources = []string{"readeck", "miniflux"} }), "x", "sources", ProblemUnknownSource},
		{"bad status", with(func(l *Library) { l.Status = StatusFilter(-1) }), "x", "status", ProblemInvalid},
		{"no status", with(func(l *Library) { l.Status = 0 }), "x", "status", ProblemInvalid},
		{"status beyond the set", with(func(l *Library) { l.Status = AllStatuses + 1 }), "x", "status", ProblemInvalid},
		{"three sort keys", with(func(l *Library) { l.Sort = append(l.Sort, SortKey{Field: SortAdded}) }), "x", "sort", ProblemTooMany},
		{"bad sort field", with(func(l *Library) { l.Sort = []SortKey{{Field: "size"}} }), "x", "sort", ProblemInvalid},
		{"random second", with(func(l *Library) { l.Sort = []SortKey{{Field: SortAdded}, {Field: SortRandom}} }), "x", "sort", ProblemNotPrimary},
		{"negative max", with(func(l *Library) { l.Max = -1 }), "x", "max", ProblemNegative},
		{"unknown group", with(func(l *Library) { l.Group = "nope" }), "x", "group", ProblemInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateLibraries(tt.libs, []Group{{ID: "veille", Name: "Veille"}}, []string{"readeck"})
			var le *LibraryError
			if !errors.As(err, &le) {
				t.Fatalf("err = %v, want *LibraryError", err)
			}
			if le.ID != tt.id || le.Field != tt.field || le.Problem != tt.problem {
				t.Fatalf("got {%q %q %v}, want {%q %q %v}", le.ID, le.Field, le.Problem, tt.id, tt.field, tt.problem)
			}
			if le.Error() == "" {
				t.Fatal("empty message")
			}
		})
	}
}

func TestValidateGroups(t *testing.T) {
	plain := func(id GroupID, name string) Group { return Group{ID: id, Name: name} }
	rep := func(f func(*Library)) []Group {
		g := repeating("x", RepeatLabel, f)
		return []Group{plain("ok", "OK"), g}
	}
	with := func(f func(*Group)) []Group {
		g := plain("x", "X")
		f(&g)
		return []Group{plain("ok", "OK"), g}
	}
	valid := []Group{plain("a", "Same"), plain("b", "Same"), repeating("c", RepeatSeries, nil)}
	if err := ValidateGroups(valid, []string{"readeck"}); err != nil {
		t.Fatalf("valid list: %v", err)
	}

	tests := []struct {
		name    string
		groups  []Group
		id      GroupID
		field   string
		problem Problem
	}{
		{"empty id", with(func(g *Group) { g.ID = "" }), "", "id", ProblemRequired},
		{"reserved id", with(func(g *Group) { g.ID = "new" }), "new", "id", ProblemInvalid},
		{"space id", with(func(g *Group) { g.ID = "A B" }), "A B", "id", ProblemInvalid},
		{"duplicate id", []Group{plain("a", "A"), plain("b", "B"), plain("a", "C")}, "a", "id", ProblemDuplicate},
		{"empty name", with(func(g *Group) { g.Name = "" }), "x", "name", ProblemRequired},
		{"dotdot name", with(func(g *Group) { g.Name = ".." }), "x", "name", ProblemInvalid},
		{"slash name", with(func(g *Group) { g.Name = "a/b" }), "x", "name", ProblemInvalid},
		{"bad repeat key", with(func(g *Group) {
			g.Repeat = &Repeat{By: "tag", Template: Library{Status: AllStatuses, Sources: []string{"readeck"}}}
		}), "x", "repeat", ProblemInvalid},
		{"template without source", rep(func(l *Library) { l.Sources = nil }), "x", "sources", ProblemRequired},
		{"template unknown source", rep(func(l *Library) { l.Sources = []string{"miniflux"} }), "x", "sources", ProblemUnknownSource},
		{"template without status", rep(func(l *Library) { l.Status = 0 }), "x", "status", ProblemInvalid},
		{"template bad sort", rep(func(l *Library) { l.Sort = []SortKey{{Field: "size"}} }), "x", "sort", ProblemInvalid},
		{"template negative max", rep(func(l *Library) { l.Max = -1 }), "x", "max", ProblemNegative},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateGroups(tt.groups, []string{"readeck"})
			var ge *GroupError
			if !errors.As(err, &ge) {
				t.Fatalf("err = %v, want *GroupError", err)
			}
			if ge.ID != tt.id || ge.Field != tt.field || ge.Problem != tt.problem {
				t.Fatalf("got {%q %q %v}, want {%q %q %v}", ge.ID, ge.Field, ge.Problem, tt.id, tt.field, tt.problem)
			}
			if ge.Error() == "" {
				t.Fatal("empty message")
			}
		})
	}
}

func TestSeed(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	libs := []Library{validLib("a", "A")}
	already, err := Seed(ctx, store, "alice", libs, []string{"readeck"})
	must(t, err)
	if already {
		t.Fatal("first seed reported already seeded")
	}
	got, _ := store.Libraries(ctx, "alice")
	if len(got) != 1 || got[0].ID != "a" || !store.data.seeded["alice"] {
		t.Fatalf("after seed: libs %v, seeded %v", got, store.data.seeded["alice"])
	}

	already, err = Seed(ctx, store, "alice", []Library{validLib("b", "B")}, []string{"readeck"})
	must(t, err)
	got, _ = store.Libraries(ctx, "alice")
	if !already || len(got) != 1 || got[0].ID != "a" {
		t.Fatalf("second seed: already %v, libs %v", already, got)
	}

	if _, err := Seed(ctx, store, "bob", []Library{validLib("Bad", "B")}, []string{"readeck"}); err == nil {
		t.Fatal("invalid seed accepted")
	}
	got, _ = store.Libraries(ctx, "bob")
	if len(got) != 0 || store.data.seeded["bob"] {
		t.Fatalf("invalid seed wrote: libs %v, seeded %v", got, store.data.seeded["bob"])
	}
}
