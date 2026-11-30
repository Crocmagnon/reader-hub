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
	}
	return fmt.Sprintf("problem %d", int(p))
}

// LibraryError is a violated library rule. Field is one of "id", "name",
// "sources", "status", "sort", "max".
type LibraryError struct {
	ID      LibraryID
	Field   string
	Problem Problem
}

func (e *LibraryError) Error() string {
	return fmt.Sprintf("library %q: %s: %s", e.ID, e.Field, e.Problem)
}

var libraryIDPattern = regexp.MustCompile(`^[a-z0-9_-]+$`)

// ValidateLibraries checks one user's whole list against sources, the user's
// configured sources, and returns the first violation, in list order, as a
// *LibraryError. A duplicate is reported on its second occurrence.
func ValidateLibraries(libs []Library, sources []string) error {
	ids := map[LibraryID]bool{}
	names := map[string]bool{}
	for _, l := range libs {
		field, problem, ok := checkLibrary(l, sources, ids, names)
		if !ok {
			return &LibraryError{ID: l.ID, Field: field, Problem: problem}
		}
		ids[l.ID], names[l.Name] = true, true
	}
	return nil
}

func checkLibrary(l Library, sources []string, ids map[LibraryID]bool, names map[string]bool) (string, Problem, bool) {
	switch {
	case l.ID == "":
		return "id", ProblemRequired, false
	case !libraryIDPattern.MatchString(string(l.ID)), l.ID == "new": // "new" is the /web/libraries/new route
		return "id", ProblemInvalid, false
	case ids[l.ID]:
		return "id", ProblemDuplicate, false
	case l.Name == "":
		return "name", ProblemRequired, false
	case l.Name == "." || l.Name == ".." || strings.Contains(l.Name, "/") || strings.ContainsFunc(l.Name, unicode.IsControl):
		return "name", ProblemInvalid, false
	case names[l.Name]:
		return "name", ProblemDuplicate, false
	case len(l.Sources) == 0:
		return "sources", ProblemRequired, false
	case slices.ContainsFunc(l.Sources, func(s string) bool { return !slices.Contains(sources, s) }):
		return "sources", ProblemUnknownSource, false
	case l.Status != Any && l.Status != NotRead:
		return "status", ProblemInvalid, false
	case len(l.Sort) > 2:
		return "sort", ProblemTooMany, false
	case slices.ContainsFunc(l.Sort, func(k SortKey) bool {
		return k.Field != SortAdded && k.Field != SortTitle && k.Field != SortAuthor && k.Field != SortSeries
	}):
		return "sort", ProblemInvalid, false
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
	if err := ValidateLibraries(libs, sources); err != nil {
		return false, err
	}
	if err := tx.PutLibraries(ctx, user, libs); err != nil {
		return false, err
	}
	return false, tx.MarkLibrariesSeeded(ctx, user)
}
