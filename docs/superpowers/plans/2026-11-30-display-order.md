# Display order of collections and groups Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Gabriel sets the order of the top level (groups and collections without a group) and of each group's hand-made collections; generated collections follow them, alphabetically. The manifest's `libraries` array carries that order, and the Kobo's top bar follows it in virtual-directory mode.

**Architecture:** `Library` and `Group` gain a `Position` stored in the existing `position` columns. One domain function, `arrange`, sorts and renumbers them (top level shares one numbering, a group's collections have their own) and runs before every whole-list write; `displayTree` builds the display tree from it and `Expand` flattens that tree, so the manifest, the home page counts and the group preview all follow the display order. A new page `/web/order` moves items with ↑ ↓ (POST, htmx swap, plain redirect without JS). reader-kobo ranks each directory by its first appearance in `VirtualDirs.order`.

**Tech Stack:** Go (`modernc.org/sqlite`, `html/template`, htmx 4.0.2 already embedded); Rust (reader-kobo, Plato fork). No new dependency.

**Spec:** `docs/superpowers/specs/2026-11-30-display-order-design.md`

## Global Constraints

- **Order of work (Gabriel): reader-kobo first.** Task 1 is reader-kobo, Tasks 2–4 reader-hub, Task 5 deployment. The protocol does not change shape, so Task 1 needs nothing from the server: its tests build manifests by hand.
- **One draft PR per task**, opened by the implementer, marked ready once review fixes are applied (separate commits, never squashed into the implementation). **Each PR is merged before the next task starts, and each task branches from its repository's up-to-date `main`** (no stacked PRs). reader-hub: `mise run lint && mise run test` pass after each task. reader-kobo (worktree with `git wt-add ../reader-kobo-order -b display-order origin/main` from `~/Projects/github.com/Crocmagnon/reader-kobo-t7`, PR `--repo Crocmagnon/reader-kobo` on `main`): `cargo test -p plato-core` passes and the crate builds.
- CLAUDE.md layout rules; no new dependency (`git diff origin/main -- go.mod go.sum Cargo.toml Cargo.lock` empty).
- **No migration.** The `position` columns of `libraries` and `library_groups` exist (schema v1 and v6) and are rowid tables, so `ORDER BY position, rowid` gives ties in insertion order. The schema stays at v7.
- **Protocol unchanged:** no new field in `internal/adapters/httpapi/wire.go` (`Position` is never sent); only the order of `libraries` changes. An old Kobo keeps sorting alphabetically.
- **Display order** (spec): top level = groups and ungrouped collections, one numbering; in a group, its hand-made collections in their order, then the generated ones alphabetically (as `Expand` already orders them). A group's place in `libraries` is that of its first library.
- **Last:** a new collection or group, a collection whose group changes (into another group or out of one), and the collections of a deleted group go last among their new siblings. Editing a collection or a group without changing its group keeps its place.
- **Legacy data** (overlapping 0..n numberings of groups and collections): read deterministically, ties → collections before groups, then stored order; the first write renumbers without changing what is shown.
- Web: `/web/order` titled « Ordre d'affichage », linked from the home page, whose layout does not otherwise change. Moves are POSTs behind the existing `http.CrossOriginProtection`; CSP `default-src 'self'` (no inline script or style).

## Review Focus

1. **Legacy positions** (production database today): the first write of any kind must not reshuffle what the Kobo shows. Pinned by `TestManage_LegacyOrderSurvivesFirstWrite` (Task 2).
2. **Editing from a form** sends a `Library`/`Group` with `Position` 0: the item must not jump to the front. Pinned by `TestManage_UpdateKeepsPlace` (Task 2).
3. **Regrouping and deleting a group**: the moved collections go last in their new place, in their former relative order. Pinned by `TestManage_RegroupGoesLast` and `TestManage_DeleteGroupFreesCollectionsLast` (Task 2).
4. **Stale page or edge click**: ↑ on the first item, ↓ on the last, a generated or foreign ID. Edge = no-op without error; generated, foreign or unknown = 404 (with htmx: 200 and the up-to-date list). Pinned by `TestManage_MoveAtEdgeIsNoop`, `TestManage_MoveUnknown` (Task 3) and `TestWeb_MoveErrors` (Task 4).
5. **A stored collection made invalid by a removed source** must not block reordering (moves validate nothing, they only swap positions). Pinned by `TestManage_MoveIgnoresInvalidStoredState` (Task 3).

---

### Task 1 (reader-kobo): The top bar follows the server's order in virtual-directory mode

**Files:**
- Modify: `crates/core/src/library.rs` (new method + test), `crates/core/src/view/home/directories_bar.rs`, `crates/core/src/view/home/navigation_bar.rs`, `crates/core/src/reader_hub/adapters/plato.rs` (name reservation + tests)

**Interfaces:**
- Produces:
  - `Library::dir_rank(&self, dir: &Path) -> Option<usize>`: `None` without virtual directories; otherwise the index of the first entry of `VirtualDirs.order` whose relative directory `starts_with` `dir` relative to `self.home` (component-wise, so `Auteurs` does not match `AuteursX`), `None` if none does.
  - `pub fn display_order(dirs: &BTreeSet<PathBuf>, rank: impl Fn(&Path) -> Option<usize>) -> Vec<PathBuf>` in `directories_bar.rs`: sort key `(rank(p).unwrap_or(usize::MAX), asciify(file name).to_lowercase(), path)`. Without virtual dirs every rank is `None`, so the alphabetical order is unchanged.
  - `DirectoriesBar::update_content(&mut self, directories: &[PathBuf], current_directory: &Path, fonts: &mut Fonts)`: takes the already ordered list (no sorting inside); `make_page`/`make_children` take `&[PathBuf]`. `DirectoriesBar::dirs(&self) -> Vec<PathBuf>` returns the directories in shown order, so `resize_child` re-lays them out unchanged without a library.
  - `navigation_bar.rs` `set_path`: both `update_content` calls first compute `display_order(dirs, |d| context.library.dir_rank(d))` into a local `Vec` (then borrow `context.fonts`). `guess_bar_size` and `dirs_from_path` keep their `BTreeSet`.
- `plato.rs::virtual_dirs` already builds `VirtualDirs.order` in manifest order. But it hands out unique names (`unique`, « (2) » suffixes) in that order too, and a group may bear a lone collection's name: once the order is chosen, moving group « Veille » above collection « Veille » would swap their directory names (and `select_directory` would keep the user on the path that now shows the other one). Fix: a first pass over `manifest.libraries` reserves in `top` the names of the libraries without a known group, in order; group names are then assigned in order from what is left. A lone collection keeps its name whatever the order; only two groups of the same name still depend on it.

- [ ] **Step 1: Write the failing tests**
  - `library.rs` `dir_rank_is_first_appearance`: virtual dirs `[("Zeta", [a]), ("Auteurs/B", [b]), ("Alpha", [c]), ("Auteurs/A", [a])]` → `dir_rank(home/Zeta) == Some(0)`, `home/Auteurs` → `Some(1)`, `home/Alpha` → `Some(2)`, `home/Auteurs/B` → `Some(1)`, `home/Auteurs/A` → `Some(3)`, `home/Nope` → `None`; after `set_virtual_dirs(None)`, `home/Zeta` → `None`.
  - `directories_bar.rs` `display_order_follows_rank`: dirs `/lib/zola`, `/lib/Adam`, `/lib/Émile` with ranks zola 0, Émile 1, Adam 2 → `zola`, `Émile`, `Adam`. The existing `display_order_folds_case_and_accents` passes `|_| None` and keeps its expectation.
  - `plato.rs` `virtual_dirs_keep_manifest_order` (pins the protocol contract; passes on current code): groups `[("g", "Auteurs")]`, libraries `[("z","Zeta",""), ("g:B","B","g"), ("a","Alpha",""), ("g:A","A","g")]` → `dir_paths == ["Zeta", "Auteurs/B", "Alpha", "Auteurs/A"]`.
  - `plato.rs` `virtual_dirs_lone_collection_keeps_its_name`: groups `[("v", "Veille")]`, libraries `[("v:go","go","v"), ("veille","Veille","")]` (group first) → `dir_paths == ["Veille (2)/go", "Veille"]`. The existing `virtual_dirs_names_are_safe_and_unique` keeps its expectations.
- [ ] **Step 2:** `cargo test -p plato-core -- dir_rank display_order virtual_dirs` → FAIL (compile errors on the new signatures count).
- [ ] **Step 3:** Implement the interfaces above.
- [ ] **Step 4:** `cargo test -p plato-core` → PASS; the crate builds (`cargo build -p plato-core`).
- [ ] **Step 5:** Commit `feat(home): directories follow the server's order with virtual directories`; draft PR on `Crocmagnon/reader-kobo`.

### Task 2 (reader-hub): Stored positions and display order

**Files:**
- Modify: `internal/domain/hub/library.go`, `internal/domain/hub/group.go`, `internal/domain/hub/manage.go`, `internal/adapters/sqlite/store.go`, `internal/domain/hub/group_test.go`, `internal/domain/hub/manage_test.go`, `internal/adapters/sqlite/store_test.go`
- Create: `internal/domain/hub/order.go`, `internal/domain/hub/order_test.go`

**Interfaces:**
- Produces:
  - `Library.Position int` and `Group.Position int` (comment: display order, see `arrange`). They also appear in a group template's JSON; harmless, ignored.
  - Store: `Libraries`/`Groups` scan `position` into `Position` and order by `position, rowid`; `PutLibraries`/`PutGroups` write `l.Position`/`g.Position` instead of the slice index. `Seed` is unchanged (all 0 → ties → config order).
  - `order.go`:
    - `const last = math.MaxInt`: the position that puts an item last among its siblings.
    - `func arrange(groups []Group, libs []Library)`: sorts both slices stably by `Position`, then renumbers in place: top level (ungrouped collections and groups, merged by position, a collection first on a tie) gets 0..n; each group's collections get 0..k in their sorted order.
    - `type OrderItem struct { Group *Group; Library Library; Collections, Generated []Library }`: a top-level item; `Group` nil means `Library` is a collection without a group; otherwise `Collections` are its hand-made collections in order and `Generated` its generated ones.
    - `func displayTree(libs []Library, groups []Group, docs []Document, states map[reading.DocumentID]reading.State) []OrderItem` (unexported: only `Expand` and `Order` call it): arranges clones (never mutates its arguments) and returns every top-level item in order, empty groups included. Every collection's group is in `groups` (validation guarantees it in storage; `PreviewGroup` ensures it, below), so there is no "missing group" case to define or test.
  - `group.go`: the per-group body of `Expand` becomes `func generated(g Group, docs []Document, byID map[reading.DocumentID]Document, states map[reading.DocumentID]reading.State) []Library` (unchanged logic, alphabetical). `Expand` keeps its signature and flattens `displayTree`: per item, the lone collection, or the group's `Collections` then `Generated`. Its doc comment says "in display order".
  - `manage.go`:
    - `appendLibrary`/`appendGroup` set `Position = last`.
    - `replaceLibrary` keeps `libs[i].Position`, or sets `last` when `lib.Group != libs[i].Group`; `replaceGroup` keeps `groups[i].Position`.
    - `DeleteGroup` sets `Position = last` on the collections it frees.
    - `func write(ctx context.Context, tx ManageStore, user reading.UserID, groups []Group, libs []Library) error` (a plain function: it uses nothing of `ManageService`): `arrange`, `PutGroups`, `PutLibraries`. Used by `changeGroups` and `changeLibraries`.
    - `changed` returns `([]Group, []Library, error)` (the groups it already reads); `changeLibraries` writes both through `write`, because renumbering collections alone would break the shared top-level numbering. It still validates only the collections, as today.
  - `buildManifest` needs no change: `Expand` brings the order. `PreviewGroup` passes `Expand` only the collections of `g` (`l.Group == g.ID`) with `[]Group{g}`, and drops its now useless `lib.Group != g.ID` filter; its preview lists hand-made collections first.

- [ ] **Step 1: Write the failing tests**
  - `order_test.go` `TestDisplayTree_TopLevelSharesOneNumbering`: groups `g(1)`; libs `a(0)`, `b(2)`, `c(0, g)`, `d(1, g)` → items `a`, `g{c, d}`, `b`; `Expand` IDs `a, c, d, b`.
  - `TestDisplayTree_TiesPutCollectionsFirst`: groups `g0(0)`, `g1(1)`; libs `x(0)`, `y(1)`, `z(0, g0)` → items `x`, `g0{z}`, `y`, `g1`; the arguments' positions are unchanged after the call.
  - `group_test.go` `TestExpand_HandMadeBeforeGenerated`: a repeating group `g` by label (documents labelled `go`, `rust`) holding hand-made `notes`, plus a lone `a` positioned after `g` → `g`'s hand-made then generated, then `a`: IDs `notes, g:go, g:rust, a`. Existing Expand tests that assumed "hand-made collections first, then all generated ones" get their expected order updated, nothing else.
  - `manage_test.go` (order observed through `svc.Libraries` IDs, groups given at least one collection):
    - `TestManage_NewItemsGoLast`: create lib `A`, group `G` with lib `C` in it, lib `B`, then lib `D` in `G` → `A, C, D, B`. Every position stored in the fake store is below its number of siblings (top level < 3, in `G` < 2): it fails if a write path skips `arrange` and `last` (`MaxInt`) reaches the store.
    - `TestManage_UpdateKeepsPlace`: from `A, G{C}, B`, `UpdateLibrary` of `A` (renamed, `Position` 0 as from a form) and `UpdateGroup` of `G` (renamed) → order unchanged.
    - `TestManage_RegroupGoesLast`: `A, G{C, D}, H{E}, B`: `UpdateLibrary(C with Group H)` → `A, G{D}, H{E, C}, B`; then `UpdateLibrary(E with Group "")` → `A, G{D}, H{C}, B, E`.
    - `TestManage_DeleteGroupFreesCollectionsLast`: `A, G{C, D}, H{E}` → `DeleteGroup(G)` → `A, H{E}, C, D`.
    - `TestManage_LegacyOrderSurvivesFirstWrite`: fake store holding data as production has it (groups numbered 0..m, every collection numbered 0..n together, grouped ones included): groups `g0(0)`, `g1(1)`, libs `x(0)`, `z(1, g0)`, `y(2)`, `w(3, g1)`, written directly. Top level reads `x(0), g0(0), g1(1), y(2)`, so `svc.Libraries` IDs = `x, z, w, y`; after `UpdateLibrary(y renamed)` the IDs are the same and the stored positions are `x 0, g0 1, g1 2, y 3`, `z 0`, `w 0`.
  - `store_test.go` `TestStore_PositionsRoundTrip`: `PutLibraries` `[p(5), q(2), r(2)]` → read `q, r, p` with those positions; `PutGroups` `[g(1), h(0)]` → `h, g`; all-zero positions read back in slice order.
- [ ] **Step 2:** `mise run test` → FAIL.
- [ ] **Step 3:** Implement the interfaces above.
- [ ] **Step 4:** `mise run lint && mise run test` → PASS Existing tests that break only because of the new order or of `Position` may have their expectations updated, and nothing else: web tests reading the home page order, and store tests that insert rows at `position` > 0 then `reflect.DeepEqual` them, at least `TestStore_MigratesV6` (collections at 0 and 1, groups at 0, 1, 2: add `Position` to the expected values); check `TestStore_MigratesV1` and `TestStore_MigratesV5` too.
- [ ] **Step 5:** Commit `feat(hub): display order of groups and collections, stored in position`; draft PR.

### Task 3 (reader-hub): Moving items, and the order tree

**Files:**
- Modify: `internal/domain/hub/order.go`, `internal/domain/hub/manage.go`, `internal/domain/hub/manage_test.go`

**Interfaces:**
- Consumes: `arrange`, `displayTree`, `OrderItem`, `write` (Task 2).
- Produces:
  - `type Direction int` with `Up Direction = -1` and `Down Direction = 1`.
  - `func (s *ManageService) MoveLibrary(ctx context.Context, user reading.UserID, id LibraryID, d Direction) error` and `func (s *ManageService) MoveGroup(ctx context.Context, user reading.UserID, id GroupID, d Direction) error`: in one transaction, read groups and collections, `arrange`, swap the item's position with its sibling's at `position + d` (siblings: the same group's collections for a grouped collection; ungrouped collections and groups for a top-level item); no sibling there → no-op, nil error; then `write`. No validation. `ErrNotFound` (wrapped like `libraryIndex`/`groupIndex` do) for an unknown, foreign or generated ID.
  - `func (s *ManageService) Order(ctx context.Context, user reading.UserID) ([]OrderItem, error)`: `displayTree` over the stored collections, groups and live documents.

- [ ] **Step 1: Write the failing tests** (`manage_test.go`)
  - `TestManage_MoveTopLevel`: `A, G{C}, B`: `MoveGroup(G, Up)` → `C, A, B`; `MoveLibrary(B, Up)` → `C, B, A`.
  - `TestManage_MoveInGroup`: `A, G{C, D}`: `MoveLibrary(D, Up)` → `A, D, C`; `MoveLibrary(D, Down)` → `A, C, D`.
  - `TestManage_MoveAtEdgeIsNoop`: `MoveLibrary(A, Up)` with `A` first and `MoveLibrary(D, Down)` with `D` last in `G` → nil, order unchanged.
  - `TestManage_MoveUnknown`: `MoveLibrary("g:go")` (generated), `MoveLibrary` of user b's collection, `MoveGroup("nope")` → `errors.Is(err, ErrNotFound)`.
  - `TestManage_MoveIgnoresInvalidStoredState`: a stored collection whose source left the configuration; `MoveLibrary` of another collection succeeds.
  - `TestManage_Order`: an empty plain group `E`, a repeating group `G` with hand-made `notes` and generated `g:go`, a lone `A` → items in order with `E.Collections` empty, `G.Collections = [notes]`, `G.Generated = [g:go]`, `A` with nil `Group`.
- [ ] **Step 2:** `mise run test` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `mise run lint && mise run test` → PASS.
- [ ] **Step 5:** Commit `feat(hub): move groups and collections up and down`; draft PR.

### Task 4 (reader-hub): The « Ordre d'affichage » page

**Files:**
- Create: `internal/adapters/web/order.go`, `internal/adapters/web/templates/order.html`
- Modify: `internal/adapters/web/web.go` (page name, routes), `internal/adapters/web/templates/home.html` (one link), `internal/adapters/web/static/style.css`, `internal/adapters/web/pages_test.go`, `CLAUDE.md`

**Interfaces:**
- Consumes: `Order`, `MoveLibrary`, `MoveGroup`, `Up`, `Down`, `OrderItem` (Task 3).
- Produces:
  - Routes: `GET /web/order` (`handleOrder`); `POST /web/libraries/{id}/move` and `POST /web/groups/{id}/move` (`handleMove`), form field `dir` = `up` | `down` (anything else → 400). Success: with header `HX-Request: true`, 200 and the template part `tree` of page `order` rendered from the new order; without, 303 to `/web/order`. `ErrNotFound` without `HX-Request` → `s.notFound`; **with `HX-Request: true`, 200 and the up-to-date `tree`** (the embedded htmx swaps 4xx/5xx responses, so a full error page would land inside `#order`; a stale list fixing itself is what the user wants). A bad `dir` can only come from a forged client: `http.Error` 400.
  - The handler builds a view (`orderRow{Kind, ID, Name string; Up, Down bool; Collections []orderRow; Generated []hub.Library}`, `Kind` = `libraries` or `groups` for the URL) so the template needs no index arithmetic: `Up` false on the first sibling, `Down` false on the last.
  - `order.html`: `content` = `<h1>Ordre d'affichage</h1>`, one sentence (« Les liseuses affichent les groupes et les collections dans cet ordre. Dans un groupe, les collections générées suivent, par ordre alphabétique. »), `{{template "tree" .}}`, link back to `/web/`; `head` loads `{{htmxURL}}` as `library_form.html` does. `tree` = `<ol id="order">` of items; a group's `<li>` holds its name and a nested `<ol>` with its collections then its generated ones as `<li class="generated">` without buttons. Each orderable item has one `<form method="post" action="/web/{{Kind}}/{{ID}}/move" hx-post="…same…" hx-target="#order" hx-swap="outerHTML">` holding `<button name="dir" value="up" id="up-{{Kind}}-{{ID}}" aria-label="Monter « {{Name}} »">↑</button>` and the ↓ one likewise (« Descendre »), each only when allowed; the submitter's `dir` is sent without JS and by htmx 4. htmx 4 does not inherit attributes: they sit on each form. Stable button IDs let htmx restore the focus after the swap; when the item reaches an edge its button disappears and the focus falls back to the page (accepted, noted in the PR).
  - `home.html`: in the Groupes section's last paragraph, after « Créer un groupe », `<a class="button" href="/web/order">Ordre d'affichage</a>`. Nothing else changes.
  - `style.css`: `.generated { color: var(--muted); }` and whatever keeps the buttons compact; no inline style (CSP).
  - `CLAUDE.md` « Design »: append the spec `docs/superpowers/specs/2026-11-30-display-order-design.md` (display order spec) and this plan `docs/superpowers/plans/2026-11-30-display-order.md` (plan of the display order).

- [ ] **Step 1: Write the failing tests** (`pages_test.go`)
  - `TestWeb_OrderPage` (positions explicit, as `h.putLibraries`/`h.putGroups` write the store directly: `A` 0, `G` 1, `B` 2, `notes` 0): alice has lone `A`, group `G` (repeating by label, documents labelled `go`) with hand-made `notes`, lone `B` → `GET /web/order` 200; `wantOrder` `A`, `G`, `notes`, `go`, `B`; no `up-libraries-A` and no `down-libraries-B` button, `up-groups-G` and `down-groups-G` present; the `go` row has `class="generated"` and no form; the page references `htmxURL`. `GET /web/` contains `href="/web/order"`.
  - `TestWeb_RoutesWithoutSession` gains `GET /web/order` (303 to `/web/login`, HEAD too) and `POST /web/libraries/l1/move`, `POST /web/groups/g1/move` (401).
  - `TestWeb_MoveWithoutJS`: `POST /web/groups/G/move` `dir=up` → 303, `Location: /web/order`; `h.libraries("alice")` and `h.groups("alice")` positions now put `G` first.
  - `TestWeb_MoveWithHtmx`: same POST with header `HX-Request: true` → 200, body starts with `<ol id="order"` and has no `<html`.
  - `TestWeb_MoveErrors`: `dir=sideways` → 400; `POST /web/libraries/G%3Ago/move` → 404; bob's collection → 404; a cross-site POST (`Sec-Fetch-Site: cross-site`) → 403; with `HX-Request: true`, an unknown collection → 200, body starts with `<ol id="order"`, no `<html`.
- [ ] **Step 2:** `mise run test` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `mise run lint && mise run test` → PASS. In a browser on the local stack (`dev/stack/README.md`): moves swap in place with JS, and work with JS disabled; screenshot in the PR.
- [ ] **Step 5:** Commit `feat(web): « Ordre d'affichage » page to move groups and collections`; draft PR.

### Task 5: Deployment (Gabriel)

Gabriel does it himself, after Tasks 1–4 are merged:
- On srv-1, `.backup` the database to `reader-hub.db.before-order` (units stopped as for the earlier slices). No schema change: the schema stays at v7.
- nixos-config PR bumping the `reader-hub` input, then `mise run srv-1`. Check: the home page and `/web/order` load, a Kobo sync lists the same collections, in the same order as before until a first move.
- Kobo, when plugged in: build reader-kobo's `main` (`tools/kobo-build.sh`), keep `plato.prev`, install `plato`, sync, move an item on `/web/order`, sync again: the top bar follows.
- Rollback: revert the nixos-config commit and deploy. The previous binary reads the renumbered positions per table, so its order may differ, without other effect. Kobo: put `plato.prev` back.
