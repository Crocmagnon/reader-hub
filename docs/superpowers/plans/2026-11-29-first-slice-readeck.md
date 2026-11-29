# reader-hub first slice (Readeck) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A reader-hub server that mirrors one user's Readeck bookmarks into one library, reconciles reading state with Readeck, and serves an e-reader client through one sync request and file downloads, deployed on srv-1.

**Architecture:** A single Go binary. Pure domain packages hold the rules (reading state reconciliation, Readeck gesture rules, library membership); a poller service mirrors Readeck and pushes state back through a coalesced queue; a sync service applies a device's queued updates and answers with the full manifest. Adapters: SQLite store, file store, Readeck HTTP client, HTTP API. Deployed as a NixOS service behind Caddy.

**Tech Stack:** Go 1.27, `modernc.org/sqlite` (only dependency), `net/http`, Nix flake (`buildGoModule`), NixOS module in `Crocmagnon/nixos-config`.

**Spec:** `docs/superpowers/specs/2026-11-28-reader-hub-design.md` (whole document; this plan implements its "First slice" section).

## Global Constraints

- Go layout rules: `cmd/<name>/` wires adapters; `internal/domain/` never imports an adapter and declares the ports it needs; `internal/adapters/` never import each other; ports take and return domain types or plain values; domain types strongly typed (named types for IDs, unexported fields behind validating constructors).
- SQLite through `modernc.org/sqlite` only (no cgo). No other third-party dependency.
- License AGPL-3.0 (`LICENSE` file, SPDX headers not required).
- Multi-user from the start: top-level records (documents, devices, source cursors) carry a `user_id`; records that belong to a document (reading state, cycle tokens, echoes, outbound queue) or to a device (applied update IDs) carry only that reference, and inherit the user through it. A device token resolves to exactly one user, and every store method takes the user and scopes its query through these links.
- Device clocks are informational only; nothing orders by them.
- Readeck routes (verified in Readeck's source): `GET /api/bookmarks/sync?since=<RFC3339>` → `[{id, time, type: "update"|"delete"}]` (inclusive `since`; no `since` = all bookmarks); `GET /api/bookmarks/{id}` → bookmark JSON (`id, updated, loaded, has_article, is_archived, read_progress, title, site_name, authors, lang, description, labels, created`); `GET /api/bookmarks/{id}/article.epub`; `PATCH /api/bookmarks/{id}` with any of `read_progress`, `is_archived`, `read_anchor`. Auth: `Authorization: Bearer <token>`.
- A bookmark is a document only when `loaded && has_article`.
- Readeck gesture rules (Gabriel's decisions): only archiving means read; unarchiving or `read_progress` 100→0 means unread (new cycle); `read_progress` 1–99→0 is ignored; upstream progress: furthest wins, always.
- Outbound to Readeck: read → `read_progress` 100 + `is_archived` true; reading → `read_progress` = clamp(round(fraction×100), 1, 99) + `is_archived` false; unread → `read_progress` 0 + `is_archived` false. Send only fields that differ from the last confirmed value, plus `read_anchor: ""`.
- Positions for articles: spine index 0, fraction in [0,1], position format version `1`. Positions derived from a Readeck percentage are marked approximate.
- Deferred in this slice (do not build): file versions beyond the first fetch, content signatures, spine correspondence, native locator cache, maximum count, device-side re-sort, carry-over, full comparison, device wall-clock time, BookOrbit, Miniflux, import, cover endpoint (clients read the EPUB's own cover; designer's call).
- Concurrency: the HTTP server and the poller (a separate oneshot process, Task 8) both write SQLite. Every read-modify-write of a document's state, tokens, echo or outbound entry runs in one `WithTx` per document; HTTP calls to Readeck always happen outside transactions. SQLite opened with `_txlock=immediate` and `busy_timeout=5000`.
- Stage B and multi-user precautions (spec): users and libraries from the configuration are upserted into `users` (with a nullable `oidc_subject`) and `libraries` tables at startup, keyed by their configured IDs; the domain reads libraries from the store, not from the config. A write records a generic writer (kind + ID).

## Review Focus

1. **A sync answer lost after the server applied it** (device resends the same queue): nothing applied twice, the device's own continuation is not treated as concurrent. → Task 4 test `TestSync_ResendAfterLostAnswer`.
2. **Readeck down or returning 5xx during a push**: the pending value never turns the old upstream value into a fake upstream change. → Task 3 test `TestReadeckRules_FailedPushKeepsState`, Task 6 test `TestPoller_PushFailureRetries`.
3. **First start on an existing Readeck account with hundreds of archived bookmarks**: nothing is pushed back to Readeck. → Task 6 test `TestPoller_FirstSightPushesNothing`.
4. **A bookmark deleted in Readeck while a device holds unsent progress for it**: the device's update is applied to the kept state and the sync does not fail. → Task 4 test `TestSync_UpdateForDeletedDocument`.
5. **A truncated or malformed sync request body** (Wi-Fi drop mid-upload): rejected with 400 and nothing applied. → Task 7 test `TestAPI_TruncatedBody`.

---

### Task 0: Repository scaffold

**Files:**
- Create: `go.mod`, `flake.nix`, `LICENSE` (AGPL-3.0 text), `CLAUDE.md`, `README.md`, `cmd/reader-hub/main.go`, `.github/workflows/test.yml`

**Interfaces:**
- Produces: module path `github.com/Crocmagnon/reader-hub`; binary `reader-hub` with subcommands `serve` and `device-add` (stubs printing usage until Task 7).

- [ ] **Step 1:** `go mod init github.com/Crocmagnon/reader-hub` with `go 1.27.0`; add `modernc.org/sqlite` (pin the latest release at execution time).
- [ ] **Step 2:** `flake.nix` modelled on readlist-tagger's (nixpkgs `nixos-26.05`, `buildGoModule.override { go = pkgs.go_1_27; }`, `subPackages = [ "cmd/reader-hub" ]`), with a real `vendorHash` (run `nix build` once with `lib.fakeHash` and copy the hash it reports).
- [ ] **Step 3:** `CLAUDE.md`: commands (`go test ./...`, `go vet ./...`, `nix build` with the "git add first" note), the layout rules from Global Constraints, a pointer to the spec and this plan.
- [ ] **Step 4:** GitHub Actions workflow on `main` and pull requests: `go vet ./...` and `go test ./...`.
- [ ] **Step 5:** Run `go vet ./... && nix build` → both succeed.
- [ ] **Step 6:** Commit `chore: scaffold reader-hub`. Ask Gabriel before creating the GitHub repository `Crocmagnon/reader-hub` (public, default branch `main`) and pushing: it is outward-facing.

### Task 1: Domain types

**Files:**
- Create: `internal/domain/reading/types.go`, `internal/domain/reading/types_test.go`

**Interfaces:**
- Produces (package `reading`):
  - `type UserID string`, `type DocumentID string`, `type DeviceID string`, `type UpdateID string`, `type FileVersion string` (hex sha256), `type CycleToken string`
  - `type Status int` with `Unread`, `Reading`, `Read`
  - `type Position struct{ unexported }`; `NewPosition(format int, file FileVersion, spine int, fraction float64, approximate bool) (Position, error)` rejects format ≠ 1, spine < 0, fraction outside [0,1]; getters `Spine() int`, `Fraction() float64`, `File() FileVersion`, `Approximate() bool`, `IsStart() bool` (spine 0, fraction 0); `Further(a, b Position) Position` comparing (spine, fraction), ties → `a`.
  - `func DocumentIDFor(user UserID, source string, upstreamID string) DocumentID` — deterministic (hex of sha256 of the three joined by `\x00`, first 16 bytes).
  - `type WriterKind int` with `Device`, `Source`; `type Writer struct{ Kind WriterKind; ID string }`.
  - `type State struct{ unexported }` built only by `NewState(file FileVersion) State` (cycle 1, unread, start); getters `Cycle() int`, `Status() Status`, `Position() Position`, `PositionRev() int64`, `PositionWriteID() UpdateID`, `PositionWriter() Writer`; mutation only through `Apply` (Task 2) and the store's rehydration constructor `RestoreState(cycle int, status Status, pos Position, rev int64, writeID UpdateID, writer Writer) State`.

- [ ] **Step 1: Write the failing tests** `TestNewPosition_Validation` (format 2, spine -1, fraction 1.01 and -0.1 → error; 0 and 1 accepted), `TestFurther` ((2,0.1) beats (1,0.9); equal → first), `TestDocumentIDFor_Deterministic` (same inputs → same ID; different user → different ID).
- [ ] **Step 2:** Run `go test ./internal/domain/reading/` → FAIL (undefined).
- [ ] **Step 3:** Implement the types above.
- [ ] **Step 4:** Run the tests → PASS.
- [ ] **Step 5:** Commit `feat(reading): domain types`.

### Task 2: Reading-state reconciliation

**Files:**
- Create: `internal/domain/reading/reconcile.go`, `internal/domain/reading/reconcile_test.go`

**Interfaces:**
- Consumes: Task 1 types.
- Produces:
  - `type CycleRef struct{ Number int; Token CycleToken }` (exactly one set).
  - `type Update struct { ID UpdateID; Writer Writer; Cycle CycleRef; Kind UpdateKind /* SetPosition, MarkRead, MarkUnread */; Position Position; NewCycleToken CycleToken /* MarkUnread from a device */; BaseRev int64; PrevWriteID UpdateID }`
  - `type Tokens map[CycleToken]int` (per document, persisted by the caller).
  - `func Apply(s State, tokens Tokens, u Update) (State, Tokens, Outcome)` where `Outcome` is `Applied`, `IgnoredStaleCycle`, `IgnoredNotFurther`.

Rules to implement (spec "Reading state and reconciliation"), each pinned by a test:
- `MarkUnread`: if `u.Cycle` resolves to the current cycle → cycle+1, status Unread, position start, PositionRev+1, PositionWriteID = u.ID, PositionWriter = u.Writer, and `u.NewCycleToken` (when non-empty) mapped to the new cycle; if it resolves to an older cycle (another device already opened a newer one) → absorbed: token mapped to the current cycle, state unchanged. Source `MarkUnread` carries no token and maps nothing.
- An update whose cycle resolves to an older cycle than current is `IgnoredStaleCycle` (except the absorbed `MarkUnread`). An unknown token is a stale cycle.
- `MarkRead` (same cycle): status Read; latest arrival wins.
- `SetPosition` (same cycle): current if `BaseRev == s.PositionRev` or (`PrevWriteID != ""` and `PrevWriteID == s.PositionWriteID`) → replace (forward or backward); otherwise furthest wins (`Further`). On replace or win: PositionRev+1, PositionWriteID = u.ID, PositionWriter = u.Writer. Status Unread → Reading when the new position is not start. Source writers always use furthest wins.

- [ ] **Step 1: Write the failing tests**:
  - `TestApply_CurrentPositionMovesBackward` (base = rev, 0.8 → 0.3 applied)
  - `TestApply_ConcurrentFurthestWins` (base older: 0.3 vs stored 0.8 → ignored; 0.9 → applied)
  - `TestApply_ContinuationNotConcurrent` (base older but PrevWriteID = stored write ID → 0.3 applied)
  - `TestApply_RestoredDeviceCitesOldWrite` (stored 0.8 written by this device; update 0.3 with an older base and a PrevWriteID ≠ stored → ignored)
  - `TestApply_UnreadOpensCycle` (cycle 1 read at 0.9 → unread: cycle 2, start, Unread)
  - `TestApply_StaleCycleIgnored` (update cycle 1 after cycle 2 → `IgnoredStaleCycle`)
  - `TestApply_TokenResolvesAfterLostAnswer` (MarkUnread token T applied, then SetPosition with Cycle{Token:T} → applied in cycle 2)
  - `TestApply_ConcurrentUnreadsAbsorbed` (two MarkUnread from cycle 1 with tokens A then B → one cycle 2, both tokens map to 2)
  - `TestApply_FirstPositionSetsReading`
  - `TestApply_SourceProgressFurthestOnly` (source 0.03 vs stored 0.45 → ignored even with current base)
  - `TestApply_UnreadThenReadSameQueue` (MarkUnread then MarkRead, both from the device, in order → cycle 2, Read)
  - `TestApply_SourceUnreadMapsNoToken`
- [ ] **Step 2:** Run `go test ./internal/domain/reading/` → FAIL.
- [ ] **Step 3:** Implement `Apply`.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(reading): reconciliation rules`.

### Task 2b: Tooling (mise, prek, golangci-lint, CI)

Inserted at Gabriel's request after Task 2; every later task runs `mise run lint` and `mise run test`.

**Files:**
- Create: `mise.toml`, `.pre-commit-config.yaml`, `.golangci.yml`
- Modify: `.github/workflows/test.yml`, `CLAUDE.md`, `README.md` (developer setup), existing Go files only to satisfy the linters (separate commit)

**Interfaces:**
- Produces: `mise run build`, `mise run test`, `mise run lint`; pre-commit hooks run through prek that call those mise tasks; CI runs the same hooks.

- [ ] **Step 1: mise.** `mise.toml` installs `go`, `prek` and `golangci-lint` (pinned versions; `golangci-lint` v2). **Go stays in sync with `go.mod`**: use mise's support for reading the Go version from `go.mod` if the current mise release offers it (check mise's docs for the Go backend's idiomatic version files); otherwise derive the version from `go.mod` with a mise template, so that `go.mod` remains the single source of truth. Tasks: `build` = `go build ./...` (and `nix build` is not part of it: Nix stays the deployment build), `test` = `go test ./...`, `lint` = `golangci-lint run`.
- [ ] **Step 2: golangci-lint.** `.golangci.yml` in v2 format with a basic configuration: the default linters plus `gofmt`/`goimports` as formatters, no exotic linters. Run `mise run lint`; fix what it reports in existing code in a separate commit (`style: satisfy golangci-lint`).
- [ ] **Step 3: prek.** `.pre-commit-config.yaml` with local hooks (`language: system`) running `mise run lint` and `mise run test`, both on Go files, `pass_filenames: false`. Document `mise install && prek install` in `README.md` and `CLAUDE.md`.
- [ ] **Step 4: CI.** Replace the `go vet` / `go test` steps of `.github/workflows/test.yml` with `jdx/mise-action` (installs the tools from `mise.toml`) followed by `prek run --all-files`.
- [ ] **Step 5: CLAUDE.md** commands become `mise run build`, `mise run test`, `mise run lint`; mention that `go.mod` drives the Go version.
- [ ] **Step 6:** Run `mise install && mise run lint && mise run test && prek run --all-files` → all succeed. Push and check that the CI run on the PR is green.
- [ ] **Step 7:** Commit `chore: mise, prek and golangci-lint`.

### Task 3: Readeck rules

**Files:**
- Create: `internal/domain/upstream/readeck.go`, `internal/domain/upstream/readeck_test.go`

**Interfaces:**
- Consumes: `reading.State`, `reading.Update`, `reading.Position`.
- Produces (package `upstream`):
  - `type ReadeckRaw struct{ Archived bool; Progress int }` (0–100)
  - `type Echo struct{ Confirmed ReadeckRaw; Pending *ReadeckRaw }`
  - `func FirstSight(raw ReadeckRaw, file reading.FileVersion) (reading.State, Echo)` — state derived without any push: archived → Read; else progress > 0 → Reading at approximate position (spine 0, progress/100); else Unread.
  - `func Inbound(e Echo, raw ReadeckRaw, s reading.State, file reading.FileVersion) (Echo, []reading.Update)` — returns the updates to apply (writer `Source`, current cycle, base = `s.PositionRev`):
    - `raw == *e.Pending` → promote to confirmed, no update; `raw == e.Confirmed` → no update;
    - at most one status update per inbound record: archived false→true → `MarkRead`; else archived true→false, or progress 100→0 while not archived → one `MarkUnread`; progress 1–99→0 → nothing; progress increase → `SetPosition` (approximate, fraction = progress/100);
    - new `Confirmed = raw`, `Pending` unchanged unless promoted.
  - `func Outbound(e Echo, s reading.State) (patch ReadeckPatch, e2 Echo, needed bool)` — target raw from the mapping in Global Constraints; `needed` false if target equals `Confirmed`; otherwise `Pending = &target`, patch holds only differing fields plus `ReadAnchor: ""`.
  - `type ReadeckPatch struct{ Progress *int; Archived *bool; ReadAnchor *string }`
  - `func Acknowledge(e Echo) Echo` — pending becomes confirmed after a successful push.

- [ ] **Step 1: Write the failing tests**:
  - `TestFirstSight` (archived 0 → Read; {false,45} → Reading approx 0.45; {false,0} → Unread)
  - `TestInbound_ArchiveMeansRead`, `TestInbound_UnarchiveMeansUnread`, `TestInbound_MarkAsUnreadButton` ({false,100}→{false,0} → MarkUnread), `TestInbound_UnarchiveAndResetGivesOneUnread` ({true,100}→{false,0} → exactly one MarkUnread)
  - `TestInbound_ScrollBackToTopIgnored` ({false,45}→{false,0} → no update)
  - `TestInbound_Reaching100IsOnlyProgress` ({false,60}→{false,100} → SetPosition 1.0, no MarkRead)
  - `TestInbound_EchoOfPendingPromoted` (pending {true,100}, raw {true,100} → no update, confirmed updated, pending nil)
  - `TestReadeckRules_FailedPushKeepsState` (pending {false,0}, confirmed {true,100}, raw {true,100} → no update)
  - `TestOutbound_Clamp` (fraction 0.996 reading → 99; 0.001 → 1)
  - `TestOutbound_OnlyChangedFields` (confirmed {false,40}, state reading 0.5 → patch has Progress 50 only + ReadAnchor "")
  - `TestOutbound_NoopWhenConfirmedMatches`
- [ ] **Step 2:** Run `go test ./internal/domain/upstream/` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(upstream): Readeck gesture and echo rules`.

### Task 4: Catalog, libraries and the sync service

**Files:**
- Create: `internal/domain/hub/catalog.go`, `internal/domain/hub/library.go`, `internal/domain/hub/ports.go`, `internal/domain/hub/sync.go`, `internal/domain/hub/sync_test.go`, `internal/domain/hub/library_test.go`, `internal/domain/hub/fake_store_test.go`

**Interfaces:**
- Consumes: `reading`, `upstream`.
- Produces (package `hub`):
  - `type Document struct { ID reading.DocumentID; User reading.UserID; Source string; UpstreamID string; Title, Site, Lang, Description string; Authors, Labels []string; AddedAt time.Time; File reading.FileVersion; FileSize int64; Deleted bool }`
  - `type LibraryID string`; `type Library struct { ID LibraryID; Name string; Sources []string; Labels []string /* any of; empty = all */; Status StatusFilter /* Any, NotRead */; Sort []SortKey }`; `SortKey{Field: "added"|"title"; Desc bool}`
  - `func Members(lib Library, docs []Document, states map[reading.DocumentID]reading.State) []reading.DocumentID` — excludes `Deleted`; `NotRead` keeps Unread and Reading; ordered by `Sort` (title compared case-insensitively with `strings.ToLower`; ties by `AddedAt` then ID); the slice index is the rank.
  - `type Store interface` (in `ports.go`); user-scoped methods take `reading.UserID` and filter through `documents`/`devices`; `WithTx(ctx, func(Store) error) error`; methods: `Libraries(user)`, `PutLibraries(user, []Library)`, `PutUser(user, oidcSubject string)`, `Documents`, `Document(user, id) (Document, bool, error)`, `PutDocument`, `State`, `PutState`, `Tokens`, `PutTokens`, `UpdateApplied(device, id) (bool, error)`, `MarkUpdateApplied(device, id)`, `Echo`, `PutEcho`, `QueueOutbound(user, doc)`, `PendingOutbound(user) ([]OutboundEntry, error)` (`OutboundEntry{Doc reading.DocumentID; Seq int64}`; reading does not remove entries), `DoneOutbound(user, entry OutboundEntry)` (removes the entry only if its `Seq` is unchanged, so a re-queue during a push survives), `DropOutbound(user, doc)`, `DeviceUser(tokenHash string) (reading.UserID, reading.DeviceID, error)`, `PutDevice(user, device, name, clientType, tokenHash)`, `Cursor(user, source) (time.Time, error)`, `PutCursor`.
  - `type SyncRequest struct { Updates []DeviceUpdate; Held map[reading.DocumentID]reading.FileVersion }`, `DeviceUpdate` = wire-independent mirror of `reading.Update` plus `DocumentID`.
  - `type Manifest struct { Libraries []Library; Documents []ManifestDoc; Tokens map[reading.CycleToken]int; Count int; Complete bool }`; `ManifestDoc{ Doc Document; State reading.State; Ranks map[LibraryID]int }` — only documents member of at least one library; `Tokens` only for the tokens cited in the request.
  - `type SyncService struct{ store Store; files Files }`; `func (s *SyncService) Sync(ctx context.Context, user reading.UserID, device reading.DeviceID, req SyncRequest) (Manifest, error)` — for each update in order, in a transaction per document: skip if already applied for this device; an update for a document unknown to this user is marked applied and ignored; otherwise apply with `reading.Apply` (deleted documents included), store, mark applied, and queue outbound unless the document is `Deleted`; then build the manifest from `Libraries(user)`.
  - `func (s *SyncService) File(ctx context.Context, user reading.UserID, v reading.FileVersion) (io.ReadSeekCloser, error)` — returns `ErrNotFound` unless `v` is the current file of a non-deleted document of that user; uses the `Files` port (declared in this task's `ports.go`: `Put(io.Reader) (reading.FileVersion, int64, error)`, `Open(reading.FileVersion) (io.ReadSeekCloser, error)`).

- [ ] **Step 1: Write the failing tests** (with an in-memory fake `Store`):
  - `TestMembers_NotReadIncludesReading`, `TestMembers_LabelsAnyOf`, `TestMembers_SortByTitleThenAdded`, `TestMembers_ExcludesDeleted`
  - `TestSync_AppliesInOrderAndBuildsManifest` (position then MarkRead → state Read; manifest `Complete`, `Count` = len(Documents))
  - `TestSync_ResendAfterLostAnswer` (same request twice → second applies nothing, state identical, continuation via PrevWriteID accepted on a third update with an old base)
  - `TestSync_UpdateForDeletedDocument` (document `Deleted`, update applied to its state, no error, document absent from manifest)
  - `TestSync_QueuesOutbound` (an applied update queues the document once; none for a deleted document)
  - `TestSync_OtherUsersDocumentIgnored` (update for user A's document sent by user B's device → ignored, marked applied, A's state unchanged)
  - `TestSync_FileOnlyForOwner` (user B asking for user A's file version → `ErrNotFound`)
  - `TestSync_TokensReturned` (MarkUnread with token T → manifest `Tokens[T] == 2`)
- [ ] **Step 2:** Run `go test ./internal/domain/hub/` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(hub): libraries and sync service`.

### Task 5: SQLite store and file store

**Files:**
- Create: `internal/adapters/sqlite/store.go`, `internal/adapters/sqlite/schema.sql` (embedded), `internal/adapters/sqlite/store_test.go`, `internal/adapters/files/store.go`, `internal/adapters/files/store_test.go`

**Interfaces:**
- Consumes: `hub.Store`, domain types.
- Produces: `sqlite.Open(path string) (*Store, error)` implementing `hub.Store` (WAL mode, `foreign_keys=on`, `_txlock=immediate`, `busy_timeout=5000`, schema applied idempotently with `CREATE TABLE IF NOT EXISTS`, a `schema_version` table set to 1); `files.New(dir string) *Store` with `Put(r io.Reader) (reading.FileVersion, int64, error)` (writes to a temp file, sha256 while copying, renames to `<dir>/<sha256>`), `Open(v reading.FileVersion) (io.ReadSeekCloser, error)`.
- Device tokens stored as sha256 hex only.

- [ ] **Step 1: Write the failing tests**: `TestStore_RoundTrip` (document, state with position, tokens, echo with pending, cursor), `TestStore_UserIsolation` (user B cannot read user A's document or state), `TestStore_TxRollback` (error inside `WithTx` leaves nothing written), `TestStore_OutboundCoalesced` (queue doc twice → `PendingOutbound` lists it once), `TestStore_OutboundDoneKeepsRequeue` (pending entry, re-queued, then `DoneOutbound` with the old `Seq` → still pending), `TestFiles_PutIsContentAddressed` (same bytes twice → same version, one file).
- [ ] **Step 2:** Run `go test ./internal/adapters/...` → FAIL.
- [ ] **Step 3:** Implement; schema columns follow the domain types one to one. Only `users`, `libraries`, `documents`, `devices` and `cursors` have a `user_id` column; `states`, `cycle_tokens`, `echoes` and `outbound` reference `documents(id)`, `applied_updates` references `devices(id)`, all with foreign keys. Queries for a user join through `documents` or `devices`. `states` stores the position writer as `writer_kind` and `writer_id`.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(store): SQLite and file stores`.

### Task 5b: Source-neutral domain

Inserted at Gabriel's request: the domain must not know Readeck's vocabulary. The generic mechanics (echo with confirmed and pending values, first sight without push, furthest-wins source progress, at most one status change per record, clearing a stale pending) stay in the domain; Readeck's translation (archived means read, 100→0 means unread, 1–99→0 ignored, outbound mapping with clamp, only changed fields plus empty `read_anchor`) moves to the Readeck adapter. `Document.Source` stays a plain data field used for routing.

**Files:**
- Modify: `internal/domain/upstream/readeck.go` → rename to `internal/domain/upstream/upstream.go` (neutral), its tests to `upstream_test.go`
- Create: `internal/adapters/readeck/translate.go`, `internal/adapters/readeck/translate_test.go` (the Readeck rules and their tests, moved)
- Modify: `internal/adapters/sqlite/store.go`, `schema.sql`, `store_test.go` (echo as text columns); any `hub` file referring to `ReadeckRaw`

**Interfaces:**
- Produces (package `upstream`, no Readeck name anywhere):
  - `type Raw string` — canonical encoding of a source record's reading-relevant values, produced by the source adapter, compared by equality only; `""` means "never seen".
  - `type Echo struct{ Confirmed Raw; Pending *Raw }`
  - `type GestureKind int` (`Read`, `Unread`, `Progress`; zero invalid); `type Gesture struct{ Kind GestureKind; Fraction float64 }`
  - `type Translator interface { Gestures(prev, cur Raw) []Gesture; Target(status reading.Status, fraction float64) Raw }` — `Gestures` returns at most one status gesture (Read or Unread) and at most one Progress; `prev == ""` is first sight.
  - `func FirstSight(raw Raw, file reading.FileVersion, tr Translator) (reading.State, Echo)`
  - `func Inbound(e Echo, raw Raw, s reading.State, file reading.FileVersion, tr Translator) (Echo, []reading.Update)` — same echo rules as Task 3 (raw equal to pending → promote; equal to confirmed → nothing; differing from both → clears pending), gestures from `tr.Gestures(e.Confirmed, raw)` turned into source updates exactly as Task 3 built them (writer `Source` with ID = the source name passed by the caller through `Document.Source`, see below).
  - `func Outbound(e Echo, s reading.State, tr Translator) (target Raw, e2 Echo, needed bool)` — no-op clears a stale pending (Task 3 fix).
  - `func Acknowledge(e Echo) Echo`
  - The writer ID for source updates becomes a parameter: `Inbound(..., source string)` and `FirstSight(..., source string)`.
- Produces (package `readeck`, adapter): `type Translator struct{}` implementing `upstream.Translator` with the Task 3 rules; `func EncodeRaw(archived bool, progress int) upstream.Raw` / `func decodeRaw(upstream.Raw) (archived bool, progress int, ok bool)` with a stable format (e.g. `a=1;p=100`); `func Patch(confirmed, target upstream.Raw) Patch` where `Patch{Progress *int; Archived *bool; ReadAnchor *string}` holds only the fields that differ plus `ReadAnchor: ""`.

- [ ] **Step 1:** Move the Readeck-specific tests to `internal/adapters/readeck/translate_test.go` against `Translator.Gestures`, `Translator.Target` and `Patch` (same scenarios and names: archive means read, unarchive means unread, mark-as-unread button, scroll back to top ignored, reaching 100 is only progress, unarchive-and-reset gives one unread, clamp, only changed fields). Rewrite the domain tests in `upstream_test.go` against a small fake `Translator` (first sight pushes nothing, echo promotion, failed push keeps state, different raw clears pending, no-op clears stale pending, at most one status update). Run `mise run test` → FAIL.
- [ ] **Step 2:** Implement the neutral domain and the Readeck translator; switch the SQLite store's echo to `echo_confirmed TEXT NOT NULL`, `echo_pending TEXT NULL` (schema version stays 1: nothing is deployed yet).
- [ ] **Step 3:** `grep -ri readeck internal/domain` returns nothing (comments included, except none). `mise run lint && mise run test` → PASS.
- [ ] **Step 4:** Commit `refactor: source-neutral upstream domain, Readeck rules in the adapter`.

### Task 5c: Role-based ports

Inserted at Gabriel's request: the single `Store` interface is too large; each consumer declares only what it uses, so tests fake only that.

**Files:**
- Modify: `internal/domain/hub/ports.go`, `internal/domain/hub/sync.go`, `internal/domain/hub/fake_store_test.go`, `internal/domain/hub/sync_test.go`, `internal/adapters/sqlite/store.go`, `internal/adapters/sqlite/store_test.go`

**Interfaces:**
- Produces (package `hub`, `ports.go`), same method signatures as today, regrouped:
  - `Documents` (`Document`, `Documents`, `PutDocument`), `States` (`State`, `PutState`, `Tokens`, `PutTokens`), `Echoes` (`Echo`, `PutEcho`), `Outbox` (`QueueOutbound`, `PendingOutbound`, `DoneOutbound`, `DropOutbound`), `Devices` (`DeviceUser`, `PutDevice`, `UpdateApplied`, `MarkUpdateApplied`), `Cursors` (`Cursor`, `PutCursor`), `Users` (`PutUser`, `PutLibraries`, `Libraries`); `Files` unchanged.
  - Consumer compositions, declared next to their consumer: `SyncStore interface{ Documents; States; Devices; Outbox; Users }` in `sync.go`, with `type SyncTx func(ctx context.Context, fn func(SyncStore) error) error`; `NewSyncService(tx SyncTx, files Files)`. Reads outside a transaction (the manifest) also go through `tx`, so the manifest sees one consistent snapshot.
  - The old `Store` interface and its `WithTx` disappear from the domain.
- Produces (package `sqlite`): `func (s *Store) WithTx(ctx context.Context, fn func(*Store) error) error` (concrete type); `*sqlite.Store` satisfies every role interface (compile-time assertions `var _ hub.Documents = (*Store)(nil)` etc.).
- Wiring (for Task 7): `cmd/reader-hub` builds `hub.SyncTx` in one line: `func(ctx context.Context, fn func(hub.SyncStore) error) error { return db.WithTx(ctx, func(s *sqlite.Store) error { return fn(s) }) }`.

- [ ] **Step 1:** Rewrite the fake as one in-memory type satisfying the role interfaces, with a `tx()` helper returning a `hub.SyncTx` that clones and commits on success (same rollback semantics as today). Adjust the `hub` tests to `NewSyncService(fake.tx(), files)`; run `mise run test` → FAIL until the domain compiles.
- [ ] **Step 2:** Split the ports, switch `SyncService` to `SyncTx`, change the SQLite `WithTx` to the concrete signature, add the compile-time assertions.
- [ ] **Step 3:** `mise run lint && mise run test` → PASS; behaviour unchanged (same tests, no test deleted).
- [ ] **Step 4:** Commit `refactor(hub): role-based ports`.

### Task 6: Readeck client and poller

**Files:**
- Create: `internal/adapters/readeck/client.go`, `internal/adapters/readeck/client_test.go`, `internal/domain/hub/poller.go`, `internal/domain/hub/poller_test.go`
- Modify: `internal/domain/hub/ports.go` (add the `Source` port)

**Interfaces:**
- Produces:
  - Port `hub.Source` (source-neutral, Task 5b): `Name() string` (stored as `Document.Source`), `Changes(ctx, since time.Time) ([]Change, error)` (`Change{ID string; Time time.Time; Deleted bool}`; zero `since` = all), `Item(ctx, id string) (Item, error)` (`Item{ID, Title, Site, Lang, Description string; Authors, Labels []string; Created time.Time; Readable bool; Raw upstream.Raw}`), `File(ctx, id string) (io.ReadCloser, error)`, `Push(ctx, id string, confirmed, target upstream.Raw) error`, and it embeds `upstream.Translator`.
  - `readeck.New(baseURL, token string, hc *http.Client) *Client` implementing `hub.Source`: `Name()` = `"readeck"`; `Readable` = `loaded && has_article`; `Raw` = `EncodeRaw(is_archived, read_progress)`; `Push` builds `Patch(confirmed, target)` and sends it; `File` downloads `article.epub`.
  - Poller store: `PollerStore interface{ Documents; States; Echoes; Outbox; Cursors }` with `type PollerTx func(ctx context.Context, fn func(PollerStore) error) error`; `NewPoller(tx PollerTx, files Files)`.
  - `type Poller struct{...}`; `func (p *Poller) Cycle(ctx context.Context, user reading.UserID, src Source) error` (source-neutral; documents are looked up with `reading.DocumentIDFor(user, src.Name(), item.ID)`):
    1. changes since cursor minus 5 s;
    2. deletes: mark the document `Deleted` and `DropOutbound` it; updates: fetch the item (HTTP, outside any transaction), skip unless `Readable`; new document → download the file once, then in one transaction `FirstSight` and store (nothing queued); known document → in one transaction update metadata, `Inbound`, apply the returned updates with `reading.Apply`, and queue outbound if any was `Applied` (normalisation push: after an unarchive, Readeck must drop its 100 %);
    3. retry set and cursor: retry by ID (`Item(id)`) every upstream ID of the stored retry set that was not in the window, a not-found counting as a delete; then store the cursor at the max `Change.Time` seen (never backwards), even when some changes failed, together with the IDs that failed in this cycle (`Cursors`: `Cursor(ctx, user, source) (time.Time, []string, error)`, `PutCursor(ctx, user, source, t, retry []string)`). A record that keeps failing is retried by ID each cycle, without holding the window back; the document of a failed ID is not pushed in that cycle; `Source.Item` returns `ErrNotFound` for a missing record (Readeck: 404);
    4. push: `PendingOutbound`; for each entry, in a transaction compute `Outbound` and store the echo's pending value, then `Push(confirmed, target)` outside the transaction, then in a transaction `Acknowledge` and `DoneOutbound`; on error keep the entry and the pending value; skip and `DropOutbound` entries whose document is `Deleted`;
    5. return the first error after finishing.

- [ ] **Step 1: Write the failing tests**:
  - client, against `httptest`: `TestClient_ChangesSendsSince` (RFC3339 `since` query, bearer header), `TestClient_PushSendsOnlyChangedFields` (confirmed {false,40}, target {false,50} → JSON body has `read_progress` and `read_anchor` only), `TestClient_Non2xxIsError`.
  - poller, with fakes: `TestPoller_FirstSightPushesNothing` (300 archived bookmarks → 300 documents Read, zero `Patch` calls), `TestPoller_SkipsNotLoadedOrNoArticle`, `TestPoller_DeleteMarksDeleted`, `TestPoller_ArchiveInReadeckMarksRead`, `TestPoller_PollsBeforePush` (Readeck shows archived, device queued reading 0.5 → state Read, nothing pushed), `TestPoller_PushFailureRetries` (Patch fails → entry kept, pending kept; next cycle succeeds → acknowledged, entry done), `TestPoller_CursorUsesReadeckTime`, `TestPoller_FailedItemRetriedByID` (one `Bookmark` call fails → error returned, cursor advances, the ID is stored; the next cycles retry it by ID and clear it on success), `TestPoller_RetryNotFoundMeansDeleted` (a stored ID whose bookmark is gone → document marked deleted, entry dropped, ID cleared), `TestPoller_DeletedDocumentNotPushed` (queued then deleted in Readeck → no Patch, entry dropped, no error), `TestPoller_UnarchiveNormalises` (Readeck {true,100}→{false,100} → state Unread, one Patch setting `read_progress` 0), `TestPoller_EchoStable` (after a successful Patch, the next poll returns the bookmark with a newer `updated` and the pushed values → no update, no Patch).
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `go test ./...` → PASS.
- [ ] **Step 5:** Commit `feat: Readeck client and poller`.

### Task 7: HTTP API, configuration and commands

**Files:**
- Create: `internal/adapters/httpapi/server.go`, `internal/adapters/httpapi/wire.go`, `internal/adapters/httpapi/server_test.go`, `internal/adapters/config/config.go`, `internal/adapters/config/config_test.go`
- Modify: `cmd/reader-hub/main.go`

**Interfaces:**
- Consumes: `hub.SyncService` (including `File`), `hub.Devices` (device tokens), `hub.Poller`, `hub.Users` (startup upsert). The HTTP adapter imports no other adapter; `cmd/reader-hub` builds the stores, the `hub.SyncTx` and `hub.PollerTx` closures over `sqlite.Store.WithTx`, and hands them to the domain services.
- Produces:
  - `POST /api/v1/sync` (Bearer device token) — JSON request `{"updates":[...], "held":{...}}`, response `{"libraries":[...], "documents":[...], "tokens":{...}, "count":N, "complete":true}`; field names snake_case; positions as `{"format":1,"file":"<sha>","spine":0,"fraction":0.42,"approximate":false}`. Bodies over 1 MiB → 413; invalid JSON → 400, nothing applied.
  - `GET /api/v1/files/{version}` (Bearer) — `SyncService.File`; `ErrNotFound` → 404; otherwise `http.ServeContent` (Range, ETag = version).
  - `GET /healthz` → 200.
  - Config file (JSON, path from `READER_HUB_CONFIG`): `{"listen":"127.0.0.1:8020","state_dir":"/var/lib/reader-hub","users":[{"id":"gaugendre","readeck":{"url":"http://localhost:8006","token_file":"readeck-gaugendre"},"libraries":[{"id":"readeck","name":"Readeck","sources":["readeck"],"status":"not_read","sort":[{"field":"added","desc":true}]}]}]}`; `config.Load(path) (Config, error)` validates unique user and library IDs; a relative `token_file` resolves against `$CREDENTIALS_DIRECTORY` (systemd `LoadCredential`), and token files are read only by the command that needs them (`poll`).
  - `reader-hub serve`: opens stores, upserts users and libraries, serves HTTP; graceful shutdown on SIGTERM.
  - `reader-hub poll`: opens stores, upserts users and libraries, runs one `Poller.Cycle` per user, exits non-zero if any failed (run by a systemd timer, Task 8).
  - `reader-hub device-add --user <id> --name <name> --client <kobo|crosspoint>`: creates a device, prints its token once (32 random bytes, base64url); reads no secret.

- [ ] **Step 1: Write the failing tests**: `TestAPI_SyncRequiresToken` (401 without or with a wrong token), `TestAPI_SyncRoundTrip` (update in, manifest out with the expected JSON field names, `complete` written last so that a truncated reply cannot contain it), `TestAPI_TruncatedBody` (half a JSON body → 400, store unchanged), `TestAPI_FileRange` (Range request → 206), `TestConfig_DuplicateLibraryID`.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Implement and wire `main.go`.
- [ ] **Step 4:** Run `go vet ./... && go test ./... && nix build` → all succeed.
- [ ] **Step 5:** Manual check: run `reader-hub device-add`, `poll`, then `serve` against a local config pointing at a Readeck test token; `curl -H "Authorization: Bearer …" -d '{"updates":[],"held":{}}' localhost:8020/api/v1/sync` returns `complete: true` with the bookmarks.
- [ ] **Step 6:** Commit `feat: HTTP API, configuration and commands`.

### Task 7b: End-to-end integration tests

Inserted at Gabriel's request: every earlier test uses fakes or one adapter alone; these tests run the real wiring end to end, in both directions (device → API → SQLite → poller → Readeck, and back).

**Files:**
- Modify: `cmd/reader-hub/` — extract the wiring that `serve` and `poll` share into a function the tests call (e.g. `newApp(cfg config.Config, hc *http.Client) (*app, error)` exposing the HTTP handler and a `pollOnce(ctx)`), so the tests exercise the same code as production
- Create: `cmd/reader-hub/e2e_test.go` (package `main`), `cmd/reader-hub/fakereadeck_test.go`

**Interfaces:**
- Consumes: everything from Tasks 1–7.
- Test harness: a temp state directory (real SQLite and file store); a **fake Readeck** in `httptest` keeping bookmarks in memory (`/api/bookmarks/sync`, `/api/bookmarks/{id}`, `/api/bookmarks/{id}/article.epub`, `PATCH /api/bookmarks/{id}`), recording every PATCH body, able to fail a route on demand, and with a controllable clock for `time`/`updated`; the real HTTP handler in `httptest`; two device tokens from `device-add`'s code path (a Kobo and an X4) on one user and one "not read" library.

- [ ] **Step 1: Write the scenarios** (one test function each, real JSON over HTTP, helpers for "device syncs with queue" and "poll once"):
  1. `TestE2E_ReadeckToDevice`: a bookmark appears → poll → the device's manifest lists it, `complete: true` last; downloading the file returns exactly the fake's EPUB bytes.
  2. `TestE2E_DeviceToReadeck`: the device sends reading 0.5 → poll → the fake received `{"read_progress":50,"is_archived":false,"read_anchor":""}`-equivalent fields (only the changed ones) → next poll: the echo is recognised, no new PATCH.
  3. `TestE2E_ReadOnDevice`: the device marks read → poll → the fake is archived at 100 → the document leaves the device's manifest.
  4. `TestE2E_ArchiveAndUnarchiveInReadeck`: archive in the fake → poll → gone from the manifest; unarchive → poll → back as unread, and the fake got a PATCH setting `read_progress` 0.
  5. `TestE2E_Failures`: the fake answers 500 to a PATCH → the next poll pushes it successfully; an EPUB answering 500 puts that bookmark in the retry set while another bookmark still reaches the manifest; once the EPUB works, the bookmark arrives.
  6. `TestE2E_DeletedWhileDeviceOffline`: the device holds unsent progress, the bookmark is deleted in Readeck → poll → the device's sync succeeds and the document is not in the manifest.
  7. `TestE2E_LostAnswerResend`: the device sends the same queue twice (same update IDs) → applied once; the fake gets one PATCH.
  8. `TestE2E_TwoOfflineDevicesRace`: both devices sync (same manifest), go offline; the Kobo reads to 0.6, the X4 to 0.4; the X4 syncs first, then the Kobo → furthest wins (0.6) on both manifests and in Readeck (60); then the X4, now synced, moves back to 0.2 with a current base → applied (backward move by a device that saw the current state).
  9. `TestE2E_OfflineDeviceVsReadeckWeb`: the device syncs at 0.3 and goes offline; on the web the user reads to 70 % (fake `read_progress` 70) → poll; the device comes back with 0.35 based on the old revision → 0.7 stays; then the web scrolls back to the top (`read_progress` 3, then 0) → poll → ignored, the device still gets 0.7; finally the user archives on the web while the device is offline with a queued position → poll, then device sync → the document stays read and leaves the manifest.
- [ ] **Step 2:** Run `mise run test` → the scenarios fail until the wiring extraction exists, then fix any real bug they reveal in a separate commit per bug (`fix: …`), never by weakening a scenario.
- [ ] **Step 3:** `mise run lint && mise run test` → PASS; the e2e tests run in CI with the rest (keep each under a second: no sleeps, controllable clock).
- [ ] **Step 4:** Commit `test: end-to-end scenarios over real SQLite and a fake Readeck`.

### Task 8: Deployment on srv-1 (repository `Crocmagnon/nixos-config`)

**Files** (in nixos-config, new branch, worktree via `git wt-add`):
- Modify: `flake.nix` (input `reader-hub = { url = "github:Crocmagnon/reader-hub"; inputs.nixpkgs.follows = "nixpkgs"; }`), `overlays/` (new `reader-hub.nix` exposing `pkgs.reader-hub`, like `overlays/readlist-tagger.nix`)
- Create: `hosts/srv-1/services/reader-hub.nix`; Modify: `hosts/srv-1/services/default.nix`, `hosts/srv-1/services/restic.nix`, `hosts/srv-1/age/agenix-rules.nix` (`reader-hub-readeck-gaugendre.age`, created by Gabriel: Claude Code cannot run `agenix`)

**Interfaces:**
- Consumes: the binary and config format from Task 7.

- [ ] **Step 1:** `reader-hub.nix`: `systemd.services.reader-hub` running `serve` (`DynamicUser`, `StateDirectory = "reader-hub"`, `Restart = "on-failure"`), and `systemd.services.reader-hub-poll` running `poll` as a oneshot on a minutely timer, with the same state directory, `LoadCredential = "readeck-gaugendre:<agenix path>"`, `after = [ "readeck.service" ]`, and the repository's healthchecks convention (`wants`/`onSuccess`/`onFailure` on `healthchecks@reader-hub:start|success|failure.service`, like readeck-tagger). Config written with `pkgs.writeText` from a Nix attrset (`builtins.toJSON`); it holds no secret. Listen `127.0.0.1:8020`. Both units must share the same dynamic user for the state directory (e.g. `User = "reader-hub"` with `DynamicUser = true` on both).
- [ ] **Step 2:** Caddy: `reader-hub.srv-1-pub.augendre.info` (covered by the existing `*.srv-1-pub` wildcard, no DNS change), public, only `/api/v1/*` and `/healthz` proxied, everything else 404, `import common_headers`.
- [ ] **Step 3:** restic: `/var/lib/private` is already backed up; add `reader-hub` and `reader-hub-poll` to the services stopped during the backup, like crosspoint-sync.
- [ ] **Step 4:** Comment header in `reader-hub.nix` (French, like the other modules): what it is, how to add a device (`sudo systemd-run … reader-hub device-add` or the exact command that works with DynamicUser), where the state lives.
- [ ] **Step 5:** `nix flake check` and build srv-1 (`mise run` dry build task used by the repo) → succeed.
- [ ] **Step 6:** Draft PR in nixos-config; after Gabriel creates the secret and merges, deploy with `mise run srv-1`.
- [ ] **Step 7:** Verify on srv-1: service active; `curl https://reader-hub.srv-1-pub.augendre.info/healthz` → 200; `/` → 404; sync with a device token returns the Readeck library; archive an article in Readeck → after one poll, it leaves the manifest; a sync with a "reading 0.5" update → Readeck shows 50 % and the article unarchived.
