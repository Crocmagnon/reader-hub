# Excluded series Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** a collection (or repeating group template) can exclude series, by rule.

**Architecture:** `hub.Library.ExcludedSeries` filtered in `Members`; stored in a new
`libraries.excluded_series` column (migration v8) and in the group template JSON; a "Sauf les
séries" field in the shared filter card of the web forms.

**Tech Stack:** Go, SQLite (modernc), server-rendered HTML templates.

**Spec:** `docs/superpowers/specs/2026-12-04-excluded-series-design.md`

## Global Constraints

- Migrations are append-only: v8 is a new entry after v7.
- Every page works without JS.

## Review Focus

- A book without a series in a collection excluding a series: kept (Task 1 test).
- Excluded series combined with a series filter on the same value: excluded wins (Task 1 test).
- A group repeated by series excluding one series: no generated collection for it (Task 1 test).
- An existing database migrating to v8: existing collections read back with no excluded series
  (Task 2, covered by the migration tests already reading v7 data).
- A group template saved before this change (JSON without the field): reads back with nothing
  excluded (`json.Unmarshal` leaves nil).

---

### Task 1: domain filter

**Files:** Modify `internal/domain/hub/library.go`; Test `internal/domain/hub/library_test.go`,
`internal/domain/hub/group_test.go`.

**Interfaces:** Produces `Library.ExcludedSeries []string` (none of; empty = nothing excluded;
wins over `Series`).

- [ ] Test `TestMembers_ExcludedSeries`: docs `a` (series "Arsène Lupin"), `b` (series "Fondation"),
  `c` (no series); `ExcludedSeries: ["Fondation"]` keeps `a`, `c`; adding `Series: ["Fondation",
  "Arsène Lupin"]` keeps `a`.
- [ ] Test `TestExpand_ExcludedSeriesNeverBecomesACollection`: group repeated by series with
  `ExcludedSeries: ["Fondation"]` generates only "Arsène Lupin".
- [ ] Run `go test ./internal/domain/hub/`: fails (unknown field).
- [ ] Add the field and the check in `Members`, next to the series filter.
- [ ] Run: passes. Commit.

### Task 2: SQLite storage

**Files:** Modify `internal/adapters/sqlite/store.go`; Test `internal/adapters/sqlite/store_test.go`.

- [ ] Extend `TestStore_LibraryMaxRoundTrip` with `ExcludedSeries: ["Fondation"]`; update the
  expected `[]hub.Library` literals that list every slice field (`ExcludedSeries: []string{}`) and
  the `plain` template JSON (`"ExcludedSeries":null`).
- [ ] Run `go test ./internal/adapters/sqlite/`: fails.
- [ ] Migration v8: `ALTER TABLE libraries ADD COLUMN excluded_series TEXT NOT NULL DEFAULT '[]';`;
  read and write it in `Libraries` / `PutLibraries` like `excluded_labels`.
- [ ] Run: passes. Commit.

### Task 3: web form

**Files:** Modify `internal/adapters/web/libraries.go`, `internal/adapters/web/templates/layout.html`;
Test `internal/adapters/web/pages_test.go`.

- [ ] In the create-collection test, post `excluded_series=" Fondation , "` and expect
  `ExcludedSeries == ["Fondation"]`; the edit page shows `value="Fondation"` in `excluded_series`.
- [ ] Run `go test ./internal/adapters/web/`: fails.
- [ ] `filterForm.ExcludedSeries`, read in `parseFilters` (`excluded_series`), written in
  `filtersFromLibrary`; field "Sauf les séries" under "Séries" in `layout.html` (`list="series-list"`,
  hint "Séparées par des virgules ; vide = aucune.").
- [ ] Run `mise run test` and `mise run lint`: pass. Commit.
