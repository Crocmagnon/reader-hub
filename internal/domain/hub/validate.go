package hub

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// Problem is what is wrong with a library field.
type Problem int

const (
	ProblemRequired Problem = iota
	ProblemDuplicate
	ProblemInvalid
	ProblemUnknownSource
	ProblemTooMany
	ProblemNegative
	ProblemNotPrimary
)

func (p Problem) String() string {
	switch p {
	case ProblemRequired:
		return "required"
	case ProblemDuplicate:
		return "duplicate"
	case ProblemInvalid:
		return "invalid"
	case ProblemUnknownSource:
		return "unknown source"
	case ProblemTooMany:
		return "too many"
	case ProblemNegative:
		return "negative"
	case ProblemNotPrimary:
		return "not primary"
	}
	return fmt.Sprintf("problem %d", int(p))
}

// LibraryError is a violated library rule. Field is one of "id", "name",
// "group", "sources", "status", "sort", "max".
type LibraryError struct {
	ID      LibraryID
	Field   string
	Problem Problem
}

func (e *LibraryError) Error() string {
	return fmt.Sprintf("library %q: %s: %s", e.ID, e.Field, e.Problem)
}

// GroupError is a violated group rule. Field is one of "id", "name",
// "repeat", and the template's "sources", "status", "sort", "max".
type GroupError struct {
	ID      GroupID
	Field   string
	Problem Problem
}

func (e *GroupError) Error() string {
	return fmt.Sprintf("group %q: %s: %s", e.ID, e.Field, e.Problem)
}

var libraryIDPattern = regexp.MustCompile(`^[a-z0-9_-]+$`)

// ValidateLibraries checks one user's whole list against groups, the user's
// groups, and sources, the user's configured sources, and returns the first
// violation, in list order, as a *LibraryError. A duplicate is reported on its
// second occurrence.
func ValidateLibraries(libs []Library, groups []Group, sources []string) error {
	ids := map[LibraryID]bool{}
	names := map[string]bool{}
	for _, l := range libs {
		field, problem, ok := checkLibrary(l, groups, sources, ids, names)
		if !ok {
			return &LibraryError{ID: l.ID, Field: field, Problem: problem}
		}
		ids[l.ID], names[l.Name] = true, true
	}
	return nil
}

// ValidateGroups checks one user's groups against sources, the user's
// configured sources, and returns the first violation, in list order, as a
// *GroupError. Group names need not be unique.
func ValidateGroups(groups []Group, sources []string) error {
	ids := map[GroupID]bool{}
	for _, g := range groups {
		field, problem, ok := checkID(string(g.ID), ids[g.ID])
		if ok {
			field, problem, ok = checkName(g.Name, false)
		}
		if ok && g.Repeat != nil {
			if !slices.Contains([]RepeatKey{RepeatLabel, RepeatAuthor, RepeatSeries}, g.Repeat.By) {
				field, problem, ok = "repeat", ProblemInvalid, false
			} else {
				field, problem, ok = checkFilter(g.Repeat.Template, sources)
			}
		}
		if !ok {
			return &GroupError{ID: g.ID, Field: field, Problem: problem}
		}
		ids[g.ID] = true
	}
	return nil
}

func checkLibrary(l Library, groups []Group, sources []string, ids map[LibraryID]bool, names map[string]bool) (string, Problem, bool) {
	if field, problem, ok := checkID(string(l.ID), ids[l.ID]); !ok {
		return field, problem, ok
	}
	if field, problem, ok := checkName(l.Name, names[l.Name]); !ok {
		return field, problem, ok
	}
	if l.Group != "" && !slices.ContainsFunc(groups, func(g Group) bool { return g.ID == l.Group }) {
		return "group", ProblemInvalid, false
	}
	return checkFilter(l, sources)
}

func checkID(id string, duplicate bool) (string, Problem, bool) {
	switch {
	case id == "":
		return "id", ProblemRequired, false
	case !libraryIDPattern.MatchString(id), id == "new": // "new" is the /web/libraries/new and /web/groups/new route
		return "id", ProblemInvalid, false
	case duplicate:
		return "id", ProblemDuplicate, false
	}
	return "", 0, true
}

func checkName(name string, duplicate bool) (string, Problem, bool) {
	switch {
	case name == "":
		return "name", ProblemRequired, false
	case name == "." || name == ".." || strings.Contains(name, "/") || strings.ContainsFunc(name, unicode.IsControl):
		return "name", ProblemInvalid, false
	case duplicate:
		return "name", ProblemDuplicate, false
	}
	return "", 0, true
}

// checkFilter checks what a collection shares with a group's template.
func checkFilter(l Library, sources []string) (string, Problem, bool) {
	switch {
	case len(l.Sources) == 0:
		return "sources", ProblemRequired, false
	case slices.ContainsFunc(l.Sources, func(s string) bool { return !slices.Contains(sources, s) }):
		return "sources", ProblemUnknownSource, false
	case l.Status == 0 || l.Status&^AllStatuses != 0:
		return "status", ProblemInvalid, false
	case len(l.Sort) > 2:
		return "sort", ProblemTooMany, false
	case slices.ContainsFunc(l.Sort, func(k SortKey) bool {
		return k.Field != SortAdded && k.Field != SortTitle && k.Field != SortAuthor && k.Field != SortSeries && k.Field != SortRandom
	}):
		return "sort", ProblemInvalid, false
	case len(l.Sort) > 1 && l.Sort[1].Field == SortRandom:
		return "sort", ProblemNotPrimary, false
	case l.Max < 0:
		return "max", ProblemNegative, false
	}
	return "", 0, true
}

// Seed writes the user's configured libraries once: if they were already
// seeded it writes nothing and returns true. Run it in a transaction.
func Seed(ctx context.Context, tx Users, user reading.UserID, libs []Library, sources []string) (alreadySeeded bool, err error) {
	seeded, err := tx.LibrariesSeeded(ctx, user)
	if err != nil || seeded {
		return seeded, err
	}
	if err := ValidateLibraries(libs, nil, sources); err != nil {
		return false, err
	}
	if err := tx.PutLibraries(ctx, user, libs); err != nil {
		return false, err
	}
	return false, tx.MarkLibrariesSeeded(ctx, user)
}
