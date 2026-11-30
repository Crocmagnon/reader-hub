# Collection groups, and books by author and series Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Collections gain author and series filters and sort keys, documents gain a series (from BookOrbit), and collections can be gathered into groups, some of which generate one collection per label, author or series. The generated collections are computed when they are listed and never stored. The Kobo shows each group as one directory in its top bar, with the group's collections in a second row.

**Architecture:** One pure domain function, `hub.Expand(libs, groups, docs, states) []Library`, turns the stored groups and documents into ordinary collections, called by `buildManifest` (the device manifest and the web home page counts) and by the group preview. Nothing else learns about generated collections. SQLite migration v6 adds the `library_groups` table and a few columns. The protocol only adds fields: `group` on a library, `groups` on the manifest, `series` and `series_index` on a document. reader-kobo nests a grouped collection's virtual directory under its group's directory.

**Tech Stack:** Go 1.27, `modernc.org/sqlite`, `html/template` (no new dependency); Rust (reader-kobo, Plato fork, `serde`, `unicode-normalization` already present); NixOS module in `Crocmagnon/nixos-config`.

**Prerequisite: reader-hub PR #59 (live preview of the collection form) merged into `main`.**

**Spec:** `docs/superpowers/specs/2026-11-30-collection-groups-design.md` (binding). Conventions come from `docs/superpowers/plans/2026-11-30-slice-3-bookorbit.md`. reader-kobo: `~/Projects/github.com/Crocmagnon/reader-kobo`.

## Global Constraints

- **One PR per task, merged into the `main` of its repository before the next task starts.** reader-hub's `main` passes `mise run lint && mise run test` after every task. reader-kobo's `main` passes `cargo test -p plato-core` (and builds) after every task. Tasks 1–9 are in reader-hub, Tasks 10–11 in reader-kobo (PRs `--repo Crocmagnon/reader-kobo`, from a worktree made with `git wt-add`), Task 12 in nixos-config, Task 13 on the Kobo.
- Every Global Constraint of the earlier slices still applies: layout rules (CLAUDE.md), multi-user scoping, no new dependency (`git diff main -- go.mod go.sum` empty).
- **Domain types:** `type GroupID string` (same pattern as `LibraryID`: `^[a-z0-9_-]+$`, not `"new"`, unique per user; new ones from `newID()`). `type RepeatKey string` with `RepeatLabel = "label"`, `RepeatAuthor = "author"`, `RepeatSeries = "series"`. `type Group struct { ID GroupID; Name string; Repeat *Repeat }` and `type Repeat struct { By RepeatKey; Template Library }`. The template's `ID`, `Name` and `Group` are ignored. `Library` gains `Group GroupID`, `Authors []string`, `Series []string`. `SortField` gains `SortAuthor = "author"` and `SortSeries = "series"`. `Document` gains `Series string` and `SeriesIndex float64` (0 = none).
- **Generated collection:** `ID = LibraryID(string(group ID) + ":" + value)`, `Name = value`, `Group = group ID`, the template's other fields, and its filter on the repeat key replaced by `[value]` (`Labels`, `Authors` or `Series`). That is "the template's filter plus has this value": the value always passes the template's own list on that key (rule 2 below). Hand-made IDs never contain `:`. `func (id LibraryID) Generated() bool` tells them apart (`strings.Contains(…, ":")`).
- **Expansion rules** (spec "Expansion"), for each group with a `Repeat`, in stored group order:
  1. kept = `Members(template with Sort = nil and Max = 0, docs, states)`.
  2. Values = the distinct non-empty values of the key among kept documents: every label, every author, the series. Excluded labels are never values. When the template's own list for that key (`Labels`, `Authors` or `Series`) is not empty, only the values in it are kept (a whitelist).
  3. One generated collection per value. Values sort case-insensitively (`strings.ToLower`), ties by byte order.
  4. A generated collection is never empty, by construction: its value comes from a kept document, which passes the template's filter and has the value, and `Members` keeps at least the first document under any maximum. So the spec's step 4 ("drop generated collections with no member") needs no code: `Expand` calls `Members` only in step 1.
  The result is the hand-made collections in stored order, then each group's generated collections.
- **Sorts:** `author` and `series` put documents without the value (no author; no series) **last in both directions**, through one shared comparison helper. Otherwise `author` compares the lowercased first author, and `series` compares the lowercased series name, then `SeriesIndex` ascending. `Desc` applies to the values only. The existing tie-break (`AddedAt`, then ID) is unchanged.
- **Groups sent to devices:** `Manifest.Groups` lists, in stored order, the groups that at least one collection of the expanded list belongs to. A plain group with no collection, or a repeating group whose generated collections are all empty, is not sent.
- **Validation:** `ValidateGroups(groups []Group, sources []string) error` returns a `*GroupError{ID GroupID; Field string; Problem Problem}`. It checks the ID (required, pattern, not `new`, duplicate), the name (same rules as a collection name; group names need not be unique, since the device suffixes clashes), `repeat` (`By` must be one of the three keys, `ProblemInvalid`), and, for a repeating group only, the template's `sources`, `status`, `sort` and `max` with the same rules as a collection. `ValidateLibraries(libs []Library, groups []Group, sources []string) error` gains the check that a collection's `Group` is empty or one of `groups` (field `group`, `ProblemInvalid`). Hand-made collection names stay unique across all the user's collections, grouped or not (unchanged).
- **Schema v6** (appended to `migrations`):
  ```sql
  ALTER TABLE libraries ADD COLUMN group_id TEXT NOT NULL DEFAULT '';
  ALTER TABLE libraries ADD COLUMN authors TEXT NOT NULL DEFAULT '[]';
  ALTER TABLE libraries ADD COLUMN series TEXT NOT NULL DEFAULT '[]';
  ALTER TABLE documents ADD COLUMN series TEXT NOT NULL DEFAULT '';
  ALTER TABLE documents ADD COLUMN series_index REAL NOT NULL DEFAULT 0;
  CREATE TABLE library_groups (
      user_id   TEXT NOT NULL REFERENCES users(id),
      id        TEXT NOT NULL,
      position  INTEGER NOT NULL,
      name      TEXT NOT NULL,
      repeat_by TEXT NOT NULL, -- '' for a plain group
      template  TEXT NOT NULL, -- JSON of the template hub.Library (of Library{} for a plain group)
      PRIMARY KEY (user_id, id)
  );
  ```
  The table is `library_groups`, not `groups`: `GROUPS` is an SQLite keyword (window frames). The template is always `toJSON(hub.Library)` (`Library{}` for a plain group) and always decoded; `Repeat` is nil exactly when `repeat_by` is `''`. Go field names are used, the way `sort` already stores `[]SortKey`. A comment on the migration says that renaming a `Library` field breaks stored templates.
- **Wire (additive only):** `library` gains `"group": "<group id>"` (`""` for none). `manifest` gains `"groups": [{"id", "name"}]` right after `libraries` (always a list, never null). `document` gains `"series": ""` and `"series_index": 0`. No field is removed or changes type. The new library filters (`authors`, `series`) are not sent: devices do not use filters.
- **BookOrbit card:** `seriesName` (string or null) and `seriesIndex` (number or null) → `Item.Series` (`""` for null) and `Item.SeriesIndex` (0 for null). The poller copies them into the document like the title: a change of series alone rewrites the document and downloads nothing.
- **Kobo:** a collection with a group known in `groups` is the virtual directory `<group name>/<collection name>`; any other collection is `<collection name>`. Names are made safe by replacing `/` with `∕` (U+2215), and a name exactly `.` or `..` with `․` (U+2024) or `‥` (U+2025): virtual paths never touch the disk, but `Path` would fold `Groupe/.` into `Groupe` and make `Groupe/..` a parent component. Name clashes get `" (2)"`, `" (3)"`… appended. `libraries` is walked in manifest order: a lone collection reserves its name at the top level, and a group reserves its name there the first time one of its collections appears (one entry per group, however many collections it has). Inside a group, its collections share a second namespace. `Info.series` = `series`; `Info.number` = `""` when `series_index` is 0, otherwise `format!("{}", series_index)` (`2.0` → `"2"`, `2.5` → `"2.5"`). Every new field is `#[serde(default)]`, so an older server's manifest and the state file saved by the previous client (`ClientState.manifest`) still load.
- **Compatibility with devices not updated yet:** the old Kobo client ignores unknown JSON fields (serde without `deny_unknown_fields`) and shows every collection, generated ones included, flat in its top bar. That is the expected behaviour (spec "Device protocol"), proven by Task 6 `TestE2E_ManifestAdditiveOnly` (server side) and by Task 11 Step 1 (the current client's tests pass on a manifest carrying the new fields, before any client change).
- **Web UI:** French, server-rendered, works without JS, current CSS (`static/style.css`). Group routes mirror the collection routes: `GET|POST /web/groups/new`, `GET|POST /web/groups/{id}`, `GET|POST /web/groups/{id}/delete`, `GET /web/groups/{id}/preview` (Task 9).
- **Deferred (do not build):** nested groups; per-generated-collection settings; a minimum count; series for articles; config-file seeding of groups or of the new filters (`config.go` stays as it is); `authors`/`series` filters on the wire.

## Review Focus

1. **A label shared by an excluded label's document.** Group "by label", excluded `perso`. A document labelled `go, perso` adds no `go` member and no `perso` collection; another document labelled `go` still makes `go`. → Task 2 `TestExpand_ExcludedLabelNeverGenerated`.
2. **Reading the last unread document of a generated collection under "not read yet".** The collection disappears from the next manifest, and so does its group when it was the group's last one. The device then shows neither, with no stale empty directory. → Task 4 `TestSync_EmptyGroupNotSent`, Task 11 `virtual_dirs_drop_group_without_collections`.
3. **A value with `/`, equal to `.` or `..`, or equal to a lone collection's name, on the Kobo.** A label `ci/cd` or `..`, and a lone collection `Veille` next to a group `Veille`. No crash, no nested path or parent component: `ci∕cd`, `‥` and `Veille (2)`. → Task 11 `virtual_dirs_names_are_safe_and_unique`.
4. **A collection already in the device's state file from the previous client** (manifest saved without `groups`/`group`/`series`). It loads and syncs. → Task 11 `old_state_file_loads`.
5. **An existing book gaining a series in BookOrbit.** Its Plato metadata updates on the next sync, not only for new books: `apply` compares series and number too. → Task 5 `TestPoller_SeriesChangeRewritesDocument`, Task 11 `apply_updates_series_of_existing_entry`.

---

### Task 1: Author and series filters and sorts

**Files:**
- Modify: `internal/domain/hub/library.go`, `internal/domain/hub/catalog.go`, `internal/domain/hub/library_test.go`, `internal/domain/hub/validate.go` (sort keys), `internal/domain/hub/validate_test.go`

**Interfaces:**
- Produces: `Library.Authors`, `Library.Series`, `SortAuthor`, `SortSeries`, `Document.Series`, `Document.SeriesIndex` (Global Constraints). `Members` applies them. `checkLibrary` accepts the two new sort fields.

- [ ] **Step 1: Write the failing tests** in `library_test.go`:
  - `TestMembers_AuthorsFilter`: a `["Leblanc"]`, b `["Verne", "Leblanc"]`, c `["Hugo"]`; `Authors: ["Leblanc"]` → a, b.
  - `TestMembers_SeriesFilter`: `Series: ["Arsène Lupin"]` keeps only the documents of that series; a document without a series is never kept by a non-empty list.
  - `TestMembers_SortAuthor`: first authors `zola`, `Balzac`, none → Balzac, zola, none; with `Desc` → zola, Balzac, none.
  - `TestMembers_SortSeries`: (`Arsène Lupin`, 2.5), (`Arsène Lupin`, 1), (none), (`Fantômas`, 1) → Lupin 1, Lupin 2.5, Fantômas 1, none; with `Desc` → Fantômas 1, Lupin 2.5, Lupin 1, none.
  - `validate_test.go`: sort fields `author` and `series` are valid.
- [ ] **Step 2:** `go test ./internal/domain/hub/` → FAIL (undefined).
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `mise run lint && mise run test` → PASS.
- [ ] **Step 5:** Commit `feat(hub): filter and sort collections by author and series`.

### Task 2: Groups and their expansion

**Files:**
- Create: `internal/domain/hub/group.go`, `internal/domain/hub/group_test.go`
- Modify: `internal/domain/hub/validate.go`, `internal/domain/hub/validate_test.go`, `internal/domain/hub/manage.go` (the one `ValidateLibraries` call, in `changed` since PR #59, passes `nil` groups in this task; Task 4 gives it the stored ones)

**Interfaces:**
- Consumes: Task 1.
- Produces:
  - `GroupID`, `RepeatKey` and its constants, `Group`, `Repeat`, `LibraryID.Generated()` (Global Constraints).
  - `func Expand(libs []Library, groups []Group, docs []Document, states map[reading.DocumentID]reading.State) []Library` (rules in Global Constraints).
  - `func ValidateGroups(groups []Group, sources []string) error`, `type GroupError` (with `Error()` like `LibraryError`'s), and `ValidateLibraries(libs []Library, groups []Group, sources []string) error`. The checks a template shares with a collection (sources, status, sort, max) move out of `checkLibrary` into one function that both call. `Seed` passes `nil` groups.

- [ ] **Step 1: Write the failing tests** in `group_test.go` (readeck documents, every one with a state; group `veille`, template `Sources: ["readeck"]`):
  - `TestExpand_ByLabel`: d1 `[go, securite]`, d2 `[go]`, d3 `[reseau]`; one hand-made collection `h` → `h`, then `veille:go` (Members d1, d2), `veille:reseau`, `veille:securite`, each with `Name` = the value, `Group` = `veille`, `Labels` = `[value]`.
  - `TestExpand_ExcludedLabelNeverGenerated`: template `ExcludedLabels: [perso]`; d1 `[go, perso]`, d2 `[go]` → only `veille:go`, members d2.
  - `TestExpand_RepeatKeyFilterIsWhitelist`: template `Labels: [go, securite, reseau]`; d1 `[go, ingenierie]`, d2 `[reseau]` → `veille:go`, `veille:reseau`, no `ingenierie`, no `securite` (no document).
  - `TestExpand_SortAndMaxPerCollection`: template `Sort: [{title}]`, `Max: 1`; three `go` documents and one `rust` → `veille:go` and `veille:rust` both keep `Sort` and `Max: 1`; `Members(veille:go)` has the first title only.
  - `TestExpand_ReadValueNotGenerated`: template `Status: NotRead`; the only document labelled `x` is read → no `veille:x`; and for every generated collection of every test in this file, `Members` is non-empty (a helper asserts it).
  - `TestExpand_ByAuthor`: d1 `["Leblanc", "Verne"]`, d2 no author → `g:Leblanc`, `g:Verne` (d1 in both), d2 in none; with template `Authors: ["Verne"]` → `g:Verne` only.
  - `TestExpand_BySeries`: a document without a series is in no generated collection; `Series` replaced by `[value]`.
  - `TestExpand_ValuesSortCaseInsensitive`: labels `b`, `A`, `c` → `A`, `b`, `c`.
  - `TestExpand_PlainGroupGeneratesNothing`: a group without `Repeat` and a hand-made collection in it → the input libraries, unchanged.
  - `validate_test.go`, `TestValidateGroups` (table, one `*GroupError` each): empty ID; ID `new`; ID `A B`; duplicate ID; empty name; name `..`; name with `/`; `Repeat.By` `"tag"`; repeating template without sources; template source not configured; template sort `"size"`; template max −1. Valid: a plain group with a zero template; two groups with the same name.
  - `TestValidateLibraries`: a collection whose `Group` is not among the groups → field `group`, `ProblemInvalid`; one whose `Group` exists → valid.
- [ ] **Step 2:** `go test ./internal/domain/hub/` → FAIL.
- [ ] **Step 3:** Implement. `Expand` gets values from the kept documents through a `map[reading.DocumentID]Document` built once per call.
- [ ] **Step 4:** `mise run lint && mise run test` → PASS.
- [ ] **Step 5:** Commit `feat(hub): groups, and collections generated per label, author or series`.

### Task 3: Schema v6 and groups in the store

**Files:**
- Modify: `internal/domain/hub/ports.go` (`Users`), `internal/domain/hub/fake_store_test.go`, `internal/adapters/sqlite/store.go`, `internal/adapters/sqlite/store_test.go`

**Interfaces:**
- Consumes: Tasks 1–2.
- Produces:
  - `Users` gains `Groups(ctx context.Context, user reading.UserID) ([]Group, error)` (in stored order) and `PutGroups(ctx context.Context, user reading.UserID, groups []Group) error` (replaces the user's groups, like `PutLibraries`).
  - sqlite: migration v6 (Global Constraints). `Libraries`/`PutLibraries` read and write `group_id`, `authors`, `series`. `documentColumns` gains `series, series_index`, and so do `PutDocument`'s `VALUES` and its hand-written `ON CONFLICT (id) DO UPDATE SET` list (`series = excluded.series, series_index = excluded.series_index`): without the latter, an existing document never gets its series, and the 81 books on srv-1 all exist already. `Groups`/`PutGroups` on `library_groups`.
  - `fakeStore`: groups kept per user.

- [ ] **Step 1: Write the failing tests:**
  - `TestStore_MigratesV5`: a v5 database (baseline plus `migrations[0..3]` applied by hand, as `TestStore_MigratesV4` does) holding a collection and a document → `Open` → version 6. The collection reads back with `Group == ""` and no authors or series, the document with `Series == ""` and `SeriesIndex == 0`, and `Groups` is empty. A second `Open` changes nothing. Update the existing `v != 5` assertions (lines 86, 433, 538 and the like) to 6.
  - `TestStore_GroupsRoundTrip`: a plain group and a repeating one whose template sets every filter field (sources, labels, excluded labels, authors, series, status, sort, max) → read back equal, in order. `PutGroups` with one group → one left. Another user's groups are not listed.
  - `TestStore_LibraryGroupAndFiltersRoundTrip`. `TestStore_DocumentSeriesRoundTrip`: write a document without a series, write it again with `"Arsène Lupin"`, 2.5, read it back → both values (this is the upsert path the poller takes).
- [ ] **Step 2:** `go test ./internal/adapters/sqlite/` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `mise run lint && mise run test` → PASS.
- [ ] **Step 5:** Commit `feat(store): schema v6 with groups, collection author and series filters, document series`.

### Task 4: Generated collections in the manifest, and managing groups

**Files:**
- Modify: `internal/domain/hub/sync.go` (`Manifest`, `buildManifest`), `internal/domain/hub/manage.go`, `internal/domain/hub/sync_test.go`, `internal/domain/hub/manage_test.go`

**Interfaces:**
- Consumes: Tasks 1–3.
- Produces:
  - `Manifest.Groups []Group` (the groups sent: Global Constraints). `buildManifest` reads the groups and, right after `liveDocuments`, sets `libs = Expand(libs, groups, docs, states)`, then ranks as today. `ManageService.Libraries` therefore counts generated collections with no change of its own.
  - `ManageService` methods: `Groups(ctx, user) ([]Group, error)`, `Group(ctx, user, id GroupID) (Group, error)` (`ErrNotFound` for a missing or another user's group), `CreateGroup(ctx, user, g Group) (GroupID, error)` (new ID from `newID()`), `UpdateGroup(ctx, user, g Group) error`, and `DeleteGroup(ctx, user, id GroupID) error`, which sets `Group = ""` on its collections in the same transaction.
  - `changed` (PR #59's helper behind `changeLibraries` and `CheckLibrary`) reads the stored groups and validates with them. Its twin `changedGroups(ctx, tx, user, change func([]Group, []Library) ([]Group, []Library, error)) ([]Group, []Library, error)` reads both lists, applies `change` and validates both (`ValidateGroups`, then `ValidateLibraries(libs, groups, sources)`). `changeGroups` is `changedGroups` plus writing both lists, in one transaction; Task 9's `CheckGroup` is `changedGroups` without writing.

- [ ] **Step 1: Write the failing tests:**
  - `TestSync_ManifestExpandsGroups`: a repeating group by label and two labelled documents → `Manifest.Libraries` holds the generated collections after the hand-made ones, each document's `Ranks` carries them, and `Manifest.Groups` lists the group.
  - `TestSync_EmptyGroupNotSent`: a plain group with no collection and a repeating group whose only value's document is read under `NotRead` → `Manifest.Groups` is empty. A plain group with one hand-made collection, even an empty one → listed.
  - `TestManage_GroupLifecycle`: create → listed and returned by `Group`; update renames it; a collection assigned to it; delete → the group is gone and the collection is still there with `Group == ""`. An invalid group → `*GroupError`, nothing written. Another user's ID → `ErrNotFound` for `Group`, `UpdateGroup`, `DeleteGroup`.
  - `TestManage_LibraryInUnknownGroup`: `CreateLibrary` with a `Group` that does not exist → `*LibraryError` field `group`.
  - `TestManage_LibraryCountsGenerated`: `Libraries` returns the generated collections with their counts.
- [ ] **Step 2:** `go test ./internal/domain/hub/` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `mise run lint && mise run test` → PASS.
- [ ] **Step 5:** Commit `feat(hub): generated collections in the manifest; create, edit and delete groups`.

### Task 5: Series from BookOrbit

**Files:**
- Modify: `internal/domain/hub/ports.go` (`Item`), `internal/domain/hub/poller.go`, `internal/domain/hub/poller_test.go`, `internal/adapters/bookorbit/translate.go` (`card`), `internal/adapters/bookorbit/client.go` (`Item`), `internal/adapters/bookorbit/client_test.go`, `cmd/reader-hub/fakebookorbit_test.go`, `cmd/reader-hub/e2e_test.go`

**Interfaces:**
- Consumes: Tasks 1, 3.
- Produces: `Item.Series string`, `Item.SeriesIndex float64`. `card` gains `SeriesName *string \`json:"seriesName"\`` and `SeriesIndex *float64 \`json:"seriesIndex"\``. `reconcile` sets `d.Series, d.SeriesIndex` next to `d.Authors, d.Labels`. `fakeBook` gains `series string` and `seriesIndex float64` (served as null when empty or 0) and a helper `setSeries(id, name, index)` built on `change`.

- [ ] **Step 1: Write the failing tests:**
  - `client_test.go`: `TestClient_ListsWholeCatalogue` gains a card with `"seriesName":"Arsène Lupin","seriesIndex":2.5` → `Series`, `SeriesIndex`; a card with both null → `""`, 0.
  - `TestPoller_SeriesChangeRewritesDocument`: a known document whose source item gains a series (same `FileTag`) → after a cycle the stored document has it, and nothing was downloaded.
  - `e2e_test.go`, `TestE2E_BookGainsSeries`: a book polled once without a series, then `setSeries` in the fake → one more poll → a collection sorted by series ranks it as such (the real sqlite upsert, end to end).
  - `e2e_test.go`, `TestE2E_BookSeriesSort`: three EPUB books, two in `Arsène Lupin` (2, 1) and one without a series; a collection created with `e.app.manage.CreateLibrary` (source `bookorbit`, sort `series`) → after a poll, its ranks are Lupin 1, Lupin 2, then the book without a series.
- [ ] **Step 2:** `mise run test` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `mise run lint && mise run test` → PASS.
- [ ] **Step 5:** Commit `feat(bookorbit): books carry their series and number in the series`.

### Task 6: Groups and series on the device protocol

**Files:**
- Modify: `internal/adapters/httpapi/wire.go`, `internal/adapters/httpapi/server_test.go`, `cmd/reader-hub/e2e_test.go` (wire types `wireManifest`, `wireDoc`, plus a `wireLibrary`), `docs/superpowers/specs/2026-11-28-reader-hub-design.md` ("Device protocol": the new fields, one sentence each), `CLAUDE.md` ("Design" lists this plan and the groups spec)

**Interfaces:**
- Consumes: Tasks 4–5.
- Produces: the wire fields of Global Constraints (`library.Group`, `manifest.Groups []group{ID, Name}`, `document.Series`, `document.SeriesIndex`).

- [ ] **Step 1: Write the failing tests:**
  - `server_test.go`, `TestAPI_SyncRoundTrip` (or a new `TestAPI_GroupsAndSeries`): a manifest with a group, a grouped collection and a document with series 2.5 → JSON `"groups":[{"id":"g","name":"Auteurs"}]`, the library's `"group":"g"`, the document's `"series"` and `"series_index":2.5`. Without groups → `"groups":[]`.
  - `TestE2E_RepeatingGroupByLabel`: Readeck bookmarks labelled `go` and `rust`; `e.app.manage.CreateGroup` with a repeating group by label (source readeck) → poll, sync → `libraries` holds `<gid>:go` and `<gid>:rust`, both with `group` = the group ID, `groups` lists the group, and each bookmark is ranked in its collection. A new bookmark labelled `zig` → one poll and one sync → `<gid>:zig` appears.
  - `TestE2E_ManifestAdditiveOnly` (compatibility with devices not updated yet): with the group above, decode the sync reply into `map[string]any` and check that the top-level keys are exactly the old ones plus `groups`, each library's keys are exactly the old ones (`id`, `name`, `sources`, `labels`, `status`, `sort`) plus `group`, and each document's keys are exactly the old ones plus `series` and `series_index`. Every generated collection is a full library entry, so a client that ignores the new keys lists it flat.
- [ ] **Step 2:** `mise run test` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `mise run lint && mise run test` → PASS.
- [ ] **Step 5:** Commit `feat(api): groups, collection group and document series in the manifest`.

### Task 7: Author and series filters in the collection form

**Files:**
- Modify: `internal/adapters/web/libraries.go`, `internal/adapters/web/templates/layout.html`, `internal/adapters/web/templates/library_form.html`, `internal/adapters/web/templates/library_preview.html`, `internal/adapters/web/pages_test.go`

**Interfaces:**
- Consumes: Task 1.
- Produces (reused by Task 8's group form):
  - `{{define "filters"}}` in `layout.html`, next to `labels`, `status` and `sort`, since each page is parsed with `layout.html` and its own file only. `{{define "sortfield"}}` (the sort `<option>`s, today at the top of `library_form.html`) moves there too, since `filters` calls it. It holds sources, labels, excluded labels, **« Auteurs »** and **« Séries »** (comma-separated, read with `splitLabels`, « vide = tous » / « vide = toutes »), status, the sort keys (options gain `author` « Auteur » and `series` « Série ») and the maximum. `library_form.html` uses it.
  - Go side: `type filterForm struct` (those fields and their errors), `filtersFromLibrary(lib hub.Library, configured []string) filterForm`, and `parseFilters(r *http.Request, configured []string) (hub.Library, filterForm, bool)`. `libraryForm` embeds `filterForm`. One parser and one template for both forms.
  - `{{define "sort"}}` names every field: `title` Titre, `added` Date d'ajout, `author` Auteur, `series` Série. Today everything that is not `title` shows as « Date d'ajout ». The preview summary (`library_preview.html`) gains « Auteurs » and « Séries » lines (`tous` / `toutes` when empty).

- [ ] **Step 1: Write the failing tests:**
  - `TestWeb_LibraryFormAuthorsSeries`: a collection posted with `authors=" Leblanc, Verne "`, `series="Arsène Lupin"`, `sort1_field=series`, `sort2_field=author`, `sort2_desc=on` → stored with `Authors: [Leblanc, Verne]`, `Series: [Arsène Lupin]` and those sort keys. The edit form shows them filled in and selected. The home page shows « Série ↑, Auteur ↓ », and the preview page shows « Auteurs » Leblanc, Verne and « Séries » Arsène Lupin.
  - `TestWeb_LibraryLifecycle` and the other existing form tests pass unchanged.
- [ ] **Step 2:** `go test ./internal/adapters/web/` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `mise run lint && mise run test` → PASS.
- [ ] **Step 5:** Commit `feat(web): author and series filters and sorts on collections`.

### Task 8: Groups in the web UI

**Files:**
- Create: `internal/adapters/web/groups.go`, `internal/adapters/web/templates/group_form.html`, `internal/adapters/web/templates/group_delete.html`
- Modify: `internal/adapters/web/libraries.go` (group select, error messages), `internal/adapters/web/web.go` (routes, page list, home data), `internal/adapters/web/templates/library_form.html`, `internal/adapters/web/templates/home.html`, `internal/adapters/web/static/style.css` (only if the group tables need a rule), `internal/adapters/web/pages_test.go`, `cmd/reader-hub/webui_e2e_test.go`

**Interfaces:**
- Consumes: Task 4's `ManageService` group methods, `GroupError`, `LibraryID.Generated()`, Task 7's `filters`, `filterForm` and `parseFilters`.
- Produces:
  - Collection form: a « Groupe » `<select name="group">` (« aucun » plus the user's groups, by name).
  - Group form: « Nom », then « Répéter par », a radio `repeat` = `none` | `label` | `author` | `series` (« aucun », « étiquette », « auteur », « série »), then `{{template "filters"}}`, always shown, with the help text « Le tri et le maximum s'appliquent à chaque collection générée ; les autres champs filtrent les documents du groupe. Ignorés sans répétition. » `none` → `Repeat = nil` (the template is dropped).
  - Errors: `problemMessage` takes `(field string, problem hub.Problem)`, so that `*LibraryError` and `*GroupError` share one message table. The table gains `{"group", ProblemInvalid}` « Ce groupe n'existe plus. » and `{"repeat", ProblemInvalid}` « Le critère de répétition est inconnu. ». A `*GroupError` about the group being saved shows next to its field. One about another group shows as « Le groupe « X » est invalide : … » with a link to edit it, the way `otherInvalid` does for collections.
  - Delete page: « Ses collections faites à la main restent, sans groupe. Les collections générées disparaissent des liseuses à leur prochaine synchronisation. »
  - Home: the « Collections » table lists the collections without a group. A « Groupes » section follows it. For each group it shows a heading with the name, « répété par étiquette/auteur/série — N collections » for a repeating group, links « Modifier » and « Supprimer », and a table of its collections (name, document count). Hand-made rows keep their actions. Generated rows have none. The handler builds `[]groupView{Group hub.Group; Libraries []hub.LibraryInfo}` from `manage.Groups` and `manage.Libraries`. A « Créer un groupe » button.

- [ ] **Step 1: Write the failing tests:**
  - `pages_test.go`, `TestWeb_GroupLifecycle`: `GET /web/groups/new` 200. Posting a plain group → 303 to `/web/`, stored. Posting a repeating group (`repeat=label`, a source, sort title, max 3) → stored with that template. Editing the first one and posting `repeat=none` → `Repeat == nil`. `POST /web/groups/{id}/delete` → gone, and its collection kept without a group.
  - `TestWeb_LibraryFormGroup`: a collection posted with `group` → stored with it, and the edit form shows it selected.
  - `TestWeb_GroupErrors`: empty name → 422 with « Le nom est obligatoire. ». Repeating without a source → 422 with the sources message. `repeat=tag` → 422.
  - `TestWeb_HomeShowsGroups`: a repeating group with two generated collections and a plain group with one hand-made collection → the home page shows both groups and their collections with counts. No link points to `/web/libraries/<gid>:`, and the lone collections table lists no grouped collection.
  - `TestWeb_ForeignIDs404` gains the group routes. `TestWeb_Accessibility` covers the new pages, as for the existing ones.
  - `webui_e2e_test.go`, `TestE2E_GroupFromTheWebReachesDevice`: through the browser, create a repeating group by label → a device sync lists the generated collections with `group` set.
- [ ] **Step 2:** `mise run test` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `mise run lint && mise run test` → PASS.
- [ ] **Step 5:** Commit `feat(web): create, edit and delete groups; assign a collection to a group`.

### Task 9: Group preview and live preview

The collection preview (PR #57) and its live preview (PR #59) are on `main`. `ManageService.Preview(ctx, user, lib) (LibraryPreview, error)` computes one collection's `[]PreviewDoc` (document, state, progress through the spine) and `Matching`. `CheckLibrary` validates without writing, through `changed`. `library_preview.html` defines `count`, `documents` and `live`. `handleLivePreview` answers `POST /web/libraries/{id|new}/preview` with the `live` part through `renderPart`. The form loads htmx 4.0.2 through `{{define "head"}}` and posts itself to that route. This task gives groups the same two things through the same code.

**Files:**
- Modify: `internal/domain/hub/manage.go`, `internal/domain/hub/manage_test.go`, `internal/adapters/web/groups.go`, `internal/adapters/web/web.go`, `internal/adapters/web/templates/layout.html`, `internal/adapters/web/templates/library_preview.html`, `internal/adapters/web/templates/group_form.html`, `internal/adapters/web/templates/home.html`, `internal/adapters/web/pages_test.go`
- Create: `internal/adapters/web/templates/group_preview.html`

**Interfaces:**
- Consumes: Task 2's `Expand`, Task 4's group methods and `changedGroups`, `liveDocuments`, `LibraryPreview`, `PreviewDoc`, `CheckLibrary`, `renderPart`, `handleLivePreview`.
- Produces:
  - `func preview(ctx context.Context, tx SyncStore, lib Library, docs []Document, states map[reading.DocumentID]reading.State) (LibraryPreview, error)`: the body of today's `Preview` (its `Matching`, `Members` and spine progress), extracted. `Preview` becomes `liveDocuments` + `preview` in its transaction.
  - `type CollectionPreview struct { Library Library; LibraryPreview }`. `func groupPreview(ctx context.Context, tx ManageStore, user reading.UserID, g Group) ([]CollectionPreview, error)` reads the libraries and calls `liveDocuments`, then `Expand(libs, []Group{g}, docs, states)`, the same function as the manifest. It then calls `preview` for each collection with `Group == g.ID`, in that order. Two callers:
    - `GroupPreview(ctx, user, id GroupID) (Group, []CollectionPreview, error)` for a stored group (`ErrNotFound` for a missing or another user's);
    - `PreviewGroup(ctx, user, g Group) ([]CollectionPreview, error)` for a posted, unsaved one, analogous to `Preview`.
  - `func (s *ManageService) CheckGroup(ctx context.Context, user reading.UserID, g Group) error`, analogous to `CheckLibrary`. It returns the error `UpdateGroup` would (or `CreateGroup`'s when `g.ID` is empty) through `changedGroups`, and writes nothing.
  - Templates: `count` and `documents` move from `library_preview.html` to `layout.html`, unchanged: each page is parsed with `layout.html` and its own file only, and there must be no second list template. `live`'s error block becomes `{{define "form_errors"}}` in `layout.html`, used by `live` and by the group's live part.
    - `group_preview.html` shows the group's name and its repeat key and filters for a repeating group. Then, per collection, it shows an `<h2>` with the name, `{{template "count" .}}` and `{{template "documents" .}}`. With no collection, it shows « Ce groupe n'apparaît pas sur les liseuses : il n'a aucune collection à montrer. »
    - `{{define "group_live"}}` in the same file holds `form_errors`, or the same per-collection list.
  - Routes: `GET /web/groups/{id}/preview`, and `POST /web/groups/new/preview` and `POST /web/groups/{id}/preview` → `handleGroupLivePreview`, the twin of `handleLivePreview`. It parses the group form, calls `CheckGroup` (errors explained as on save), then `PreviewGroup`, and renders `group_live` with `renderPart`.
  - `group_form.html`: `{{define "head"}}` loads htmx like `library_form.html`. The form gets `id="group-form"`, and a `<section class="live-preview" aria-live="polite">` uses the same `hx-post`/`hx-include`/`hx-sync`/`hx-trigger` attributes, pointed at `/web/groups/{{or .ID "new"}}/preview` and `#group-form`.
  - Home: an « Aperçu » link per group. Each generated collection's name links to its group's preview: generated collections have no form, so that is where they are previewed.

- [ ] **Step 1: Write the failing tests:**
  - `TestManage_GroupPreview`: a repeating group by label (one value's only document is read under `NotRead`, so no collection for it) plus one hand-made collection assigned to it. The preview lists the hand-made collection, then the generated ones, in the same order as `Manifest.Libraries` filtered on the group. Each collection's documents equal `Preview(ctx, user, thatLibrary)`'s, progress included. Another user's group → `ErrNotFound`.
  - `TestManage_CheckGroup`: an invalid group → the same `*GroupError` as `CreateGroup`, and nothing stored, valid or not.
  - The existing collection preview and live preview tests pass unchanged (moving templates changes no output).
  - `TestWeb_GroupPreview`: the page lists each collection and its documents' titles in device order. A group without collections shows the message. The home page links each group and each generated collection to `/web/groups/{id}/preview`. Foreign ID → 404.
  - `TestWeb_GroupLivePreview`: `POST /web/groups/new/preview` with a repeating form → 200, the fragment lists the generated collections, and nothing is stored. With an empty name → 422 with the name message. The group form page references `htmxURL` and posts to its preview route.
- [ ] **Step 2:** `mise run test` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `mise run lint && mise run test` → PASS.
- [ ] **Step 5:** Commit `feat(web): preview a group's collections as devices receive them, live in its form`.

### Task 10 (reader-kobo): Directories sorted case-insensitively

**Files:**
- Modify: `crates/core/src/view/home/directories_bar.rs`

**Interfaces:**
- Produces: `fn display_order(dirs: &BTreeSet<PathBuf>) -> Vec<&PathBuf>`: sorted by `crate::document::asciify(file name).to_lowercase()` (Plato's own accent fold), ties by path. `update_content` computes it once and hands the Vec to `make_page` and `make_children` instead of the set. Their parameter becomes `&[&PathBuf]`. `dirs()` and the callers keep their `BTreeSet`.

- [ ] **Step 1: Write the failing test** `display_order_folds_case_and_accents`: `ARTICLE 19`, `Adam`, `zola`, `Émile` → `Adam`, `ARTICLE 19`, `Émile`, `zola`.
- [ ] **Step 2:** `cargo test -p plato-core display_order` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `cargo test -p plato-core` → PASS. In the emulator (`tools/emu-start.sh` against `dev/stack`), the top bar's directories are in folded order; screenshot in the PR.
- [ ] **Step 5:** Commit `feat(home): sort the navigation bar's directories case- and accent-insensitively`; PR on `Crocmagnon/reader-kobo`.

### Task 11 (reader-kobo): Groups as directories, series in Plato's metadata

**Prerequisite:** reader-hub Task 6 merged (the local stack must serve groups).

**Files:**
- Modify: `crates/core/tests/fixtures/reader_hub/manifest.json`, `crates/core/src/reader_hub/adapters/wire.rs`, `crates/core/src/reader_hub/domain/types.rs`, `crates/core/src/reader_hub/adapters/plato.rs`, `crates/core/src/library.rs`

**Interfaces:**
- Produces:
  - wire and domain: `GroupDef { id: String, name: String }`. `Manifest`/`Reply` gain `groups: Vec<GroupDef>`, `LibraryDef` gains `group: String`, `Document`/`ServerDoc` gain `series: String` and `series_index: f64`, all `#[serde(default)]`.
  - `VirtualDirs.order: Vec<(PathBuf, Vec<PathBuf>)>`, keyed by relative directory path (`Readeck` or `Auteurs/Leblanc`). `list_virtual` generalises: at `relat`, `dirs` are the distinct next components of the entries strictly under `relat`, and `files` are the union (first entry, then rank) of the entries equal to or under `relat`. `home` is still every document once, and `home/<group>` is the union of its collections. Sorting by `sort_method` is unchanged.
  - `virtual_dirs(manifest)` builds those paths (naming rules in Global Constraints, with one helper `fn unique(name: String, taken: &mut HashSet<String>) -> String` for both levels). `info_from_manifest_document` fills `series` and `number`. In `apply`, the metadata compared and copied for an existing entry gains `series` and `number`.

- [ ] **Step 1: Compatibility of the client in service.** On the unchanged code, add the new fields to `manifest.json`: `"groups":[{"id":"g","name":"Auteurs"}]` after `libraries`, a second library `{"id":"g:A", …, "group":"g"}` ranking d1, `"group":""` on the first library, `"series":"Arsène Lupin","series_index":2.5` on d1 and `"series":"","series_index":0` on d2. Run `cargo test -p plato-core reader_hub`. **Parsing must succeed everywhere** (no `Incomplete`, no serde error): that is the proof that the Kobos not updated yet parse the new manifest. Only assertions on counts that the second library changes (`r.libraries.len()`) may fail. Fix those and nothing else, then commit alone: `test(reader-hub): the manifest fixture carries groups and series`.
- [ ] **Step 2: Write the failing tests:**
  - `wire.rs`: `wire_round_trips_through_domain` asserts `groups[0]`, `libraries[1].group == "g"`, `documents[0].series` and `series_index`. `old_manifest_without_new_fields_parses`: the fixture with the new keys removed → `groups` empty, `group` and `series` empty, `series_index` 0.
  - `types.rs` (or next to the state store's tests), `old_state_file_loads`: a `ClientState` JSON whose `manifest` lacks the new keys deserialises.
  - `plato.rs`: `info_from_manifest_document` asserts `series == "Arsène Lupin"`, `number == "2.5"` for d1, and empty strings for d2. `virtual_dirs_nest_grouped_collections`: library `Readeck` lone, `g:A` and `g:B` in group `Auteurs` → paths `Readeck`, `Auteurs/A`, `Auteurs/B`. `virtual_dirs_names_are_safe_and_unique`: a lone `Veille`, then a group `Veille` holding `ci/cd` twice, `.` and `..` → `Veille`, `Veille (2)/ci∕cd`, `Veille (2)/ci∕cd (2)`, `Veille (2)/․`, `Veille (2)/‥`. `virtual_dirs_drop_group_without_collections`: a `groups` entry with no library → no directory. A library whose `group` is unknown → lone. `apply_updates_series_of_existing_entry`: an entry already in the library gains series and number after `apply`.
  - `library.rs` (with `vd` taking paths): `grouped_dirs_at_home_and_in_group`: entries `Readeck`, `Auteurs/A`, `Auteurs/B` → home dirs `Readeck`, `Auteurs`; `home/Auteurs` dirs `Auteurs/A`, `Auteurs/B`, files the union of A then B with each document once; `home/Auteurs/A` files A's in rank order, no dirs. The existing `virtual_dir*` tests pass unchanged apart from `vd`'s types.
- [ ] **Step 3:** `cargo test -p plato-core` → FAIL.
- [ ] **Step 4:** Implement.
- [ ] **Step 5:** `cargo test -p plato-core` → PASS.
- [ ] **Step 6: Emulator check** (record in the PR, with screenshots). Run reader-hub's `dev/stack/up.sh` from a reader-hub `main` that has Task 6, then add a repeating group « Auteurs » by author over the BookOrbit books ("Reader Hub", "Tomas Ferrand"). The dev stack has no web UI, so insert it, with `READER_HUB_DIR` the reader-hub clone (`~/Projects/github.com/Crocmagnon/reader-hub` by default, as in `tools/e2e/run.py`):
  ```sh
  READER_HUB_DIR=${READER_HUB_DIR:-$HOME/Projects/github.com/Crocmagnon/reader-hub}
  python3 -c 'import sqlite3,sys; c=sqlite3.connect(sys.argv[1]); c.execute("INSERT INTO library_groups VALUES (?,?,?,?,?,?)", ("dev","auteurs",0,"Auteurs","author","{\"Sources\":[\"bookorbit\"]}")); c.commit()' "$READER_HUB_DIR/dev/stack/run/hub-state/reader-hub.db"
  ```
  Start the emulator against the stack and sync. The top bar shows `Auteurs` next to the lone collections, in folded order (Task 10). Tapping it opens a second row `Reader Hub`, `Tomas Ferrand` and lists both books. Tapping `Tomas Ferrand` lists *The Orchard*. Sorting by series in Plato works (no crash, books without a series together). `tools/e2e/run.py` still passes.
- [ ] **Step 7:** Commit `feat(reader-hub): collection groups as directories; series and number from the manifest`; PR on `Crocmagnon/reader-kobo`.

### Task 12: Deployment on srv-1 (repository `Crocmagnon/nixos-config`)

**Files** (nixos-config, new branch, worktree via `git wt-add`):
- Modify: `flake.lock` (bump the `reader-hub` input to reader-hub's `main` with Tasks 1–9), `hosts/srv-1/services/reader-hub.nix` (header comment only)

- [ ] **Step 1: Before deploying, on srv-1:** `sqlite3 /var/lib/private/reader-hub/reader-hub.db 'SELECT version FROM schema_version'` → `5` (no `sqlite3` on srv-1: `nix build --no-link --print-out-paths 'nixpkgs#sqlite^bin'`). Stop `reader-hub-poll.timer`, wait until `reader-hub-poll.service` is no longer active, stop `reader-hub.service`, take `.backup /var/lib/private/reader-hub/reader-hub.db.before-groups`, start both again.
- [ ] **Step 2: `reader-hub.nix` header comment** (French, on the model of the existing one): collections can be grouped from the web UI and some groups generate their collections. The rollback paragraph becomes the one to v5:
  1. stop the timer, wait for the poll, stop `reader-hub.service`;
  2. `UPDATE schema_version SET version = 5`. Migration v6 only adds columns and a table, and the v5 binary reads and writes with explicit column lists. Groups are then ignored. Collections lose their author and series filters, so they widen, and the v5 binary's next collection save (`PutLibraries` deletes and reinserts) clears every collection's group and those filters for good;
  3. revert the nixos-config commit as a whole (new PR), deploy, start the units again;
  4. **to come back later, first set `version = 6`**: replaying migration v6 on a database that has its columns fails;
  5. last resort: put back `reader-hub.db.before-groups`, deleting `-wal` and `-shm`, units stopped. It loses the devices' progress synced since the backup.
- [ ] **Step 3:** `nix flake check` and the repository's srv-1 dry build → succeed.
- [ ] **Step 4:** Draft PR in nixos-config. **The controller merges it** once the checks pass, then deploys with `mise run srv-1` from an up-to-date `main`.
- [ ] **Step 5: Verify on srv-1:** `schema_version` = 6. Polls succeed (journal, healthchecks green). `SELECT count(*) FROM documents WHERE series != ''` is non-zero and matches BookOrbit's books in a series (7 series on 30/11, "Arsène Lupin" has 24 books). The web home page loads, with every collection still listed under « Collections ». A sync from Gabriel's Kobo, still on the old client, shows the same collections as before (no group exists yet). Report the numbers to Gabriel, and tell him he can now create his groups in the web UI (e.g. "Étiquettes", repeated by label over Readeck and Miniflux; "Auteurs", repeated by author over BookOrbit). With the old client, each generated collection shows flat until Task 13.

### Task 13: Install on the Kobo

**Prerequisites:** Tasks 10 and 11 merged into reader-kobo's `main`; Task 12 deployed.

- [ ] **Step 1:** Check that the Kobo is mounted: `test -d /run/media/gaugendre/KOBOeReader/.adds/reader-kobo`. **If it is not, the task stops here** and says so to Gabriel (plug it in and choose "Connect"), without building anything else.
- [ ] **Step 2:** In a reader-kobo worktree on an up-to-date `main`: `tools/kobo-build.sh` → `dist ready: …`.
- [ ] **Step 3:** Keep the previous binary, then install: `cp /run/media/gaugendre/KOBOeReader/.adds/reader-kobo/plato /run/media/gaugendre/KOBOeReader/.adds/reader-kobo/plato.prev` and `cp dist/plato /run/media/gaugendre/KOBOeReader/.adds/reader-kobo/plato`, then `sync`. Compare checksums (`sha256sum`) of `dist/plato` and the copy. Gabriel ejects the Kobo.
- [ ] **Step 4:** Gabriel starts reader-kobo and syncs. Groups he created show as one directory each. Opening one shows its collections in a second row. Plato's sort by series puts a series' books in order. Rollback: put `plato.prev` back in place of `plato`.
