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
- Multi-user from the start: every stored row carries a `user_id`; a device token resolves to exactly one user.
- Device clocks are informational only; nothing orders by them.
- Readeck routes (verified in Readeck's source): `GET /api/bookmarks/sync?since=<RFC3339>` → `[{id, time, type: "update"|"delete"}]` (inclusive `since`; no `since` = all bookmarks); `GET /api/bookmarks/{id}` → bookmark JSON (`id, updated, loaded, has_article, is_archived, read_progress, title, site_name, authors, lang, description, labels, created`); `GET /api/bookmarks/{id}/article.epub`; `PATCH /api/bookmarks/{id}` with any of `read_progress`, `is_archived`, `read_anchor`. Auth: `Authorization: Bearer <token>`.
- A bookmark is a document only when `loaded && has_article`.
- Readeck gesture rules (Gabriel's decisions): only archiving means read; unarchiving or `read_progress` 100→0 means unread (new cycle); `read_progress` 1–99→0 is ignored; upstream progress: furthest wins, always.
- Outbound to Readeck: read → `read_progress` 100 + `is_archived` true; reading → `read_progress` = clamp(round(fraction×100), 1, 99) + `is_archived` false; unread → `read_progress` 0 + `is_archived` false. Send only fields that differ from the last confirmed value, plus `read_anchor: ""`.
- Positions for articles: spine index 0, fraction in [0,1], position format version `1`. Positions derived from a Readeck percentage are marked approximate.
- Deferred in this slice (do not build): file versions beyond the first fetch, content signatures, spine correspondence, native locator cache, maximum count, device-side re-sort, carry-over, full comparison, BookOrbit, Miniflux, import, covers (clients read the EPUB's own cover).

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
  - `type State struct { Cycle int; Status Status; Position Position; PositionRev int64; PositionWriteID UpdateID }` (zero value = cycle 1, unread, start; constructor `NewState(file FileVersion) State`).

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
  - `type Writer struct{ Kind WriterKind; ID string }` with `WriterKind` `Device`, `Source`.
  - `type CycleRef struct{ Number int; Token CycleToken }` (exactly one set).
  - `type Update struct { ID UpdateID; Writer Writer; Cycle CycleRef; Kind UpdateKind /* SetPosition, MarkRead, MarkUnread */; Position Position; NewCycleToken CycleToken /* MarkUnread from a device */; BaseRev int64; PrevWriteID UpdateID }`
  - `type Tokens map[CycleToken]int` (per document, persisted by the caller).
  - `func Apply(s State, tokens Tokens, u Update) (State, Tokens, Outcome)` where `Outcome` is `Applied`, `IgnoredStaleCycle`, `IgnoredNotFurther`.

Rules to implement (spec "Reading state and reconciliation"), each pinned by a test:
- `MarkUnread`: if `u.Cycle` resolves to the current cycle → cycle+1, status Unread, position start, PositionRev+1, token mapped to the new cycle; if it resolves to an older cycle (another device already opened a newer one) → absorbed: token mapped to the current cycle, state unchanged.
- An update whose cycle resolves to an older cycle than current is `IgnoredStaleCycle` (except the absorbed `MarkUnread`). An unknown token → treated as current cycle only if it is the token of this same update's `NewCycleToken`; otherwise stale.
- `MarkRead` (same cycle): status Read; latest arrival wins.
- `SetPosition` (same cycle): current if `BaseRev == s.PositionRev` or (`PrevWriteID != ""` and `PrevWriteID == s.PositionWriteID`) → replace (forward or backward); otherwise furthest wins (`Further`). On replace or win: PositionRev+1, PositionWriteID = u.ID. Status Unread → Reading when the new position is not start. Source writers always use furthest wins.

- [ ] **Step 1: Write the failing tests**:
  - `TestApply_CurrentPositionMovesBackward` (base = rev, 0.8 → 0.3 applied)
  - `TestApply_ConcurrentFurthestWins` (base older: 0.3 vs stored 0.8 → ignored; 0.9 → applied)
  - `TestApply_ContinuationNotConcurrent` (base older but PrevWriteID = stored write ID → 0.3 applied)
  - `TestApply_RestoredDeviceCitesOldWrite` (PrevWriteID ≠ stored, base older → furthest wins)
  - `TestApply_UnreadOpensCycle` (cycle 1 read at 0.9 → unread: cycle 2, start, Unread)
  - `TestApply_StaleCycleIgnored` (update cycle 1 after cycle 2 → `IgnoredStaleCycle`)
  - `TestApply_TokenResolvesAfterLostAnswer` (MarkUnread token T applied, then SetPosition with Cycle{Token:T} → applied in cycle 2)
  - `TestApply_ConcurrentUnreadsAbsorbed` (two MarkUnread from cycle 1 with tokens A then B → one cycle 2, both tokens map to 2)
  - `TestApply_FirstPositionSetsReading`
  - `TestApply_SourceProgressFurthestOnly` (source 0.03 vs stored 0.45 → ignored even with current base)
- [ ] **Step 2:** Run `go test ./internal/domain/reading/` → FAIL.
- [ ] **Step 3:** Implement `Apply`.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(reading): reconciliation rules`.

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
    - archived false→true → `MarkRead`; archived true→false → `MarkUnread`; progress 100→0 (not archived) → `MarkUnread`; progress 1–99→0 → nothing; progress increase → `SetPosition` (approximate, fraction = progress/100);
    - new `Confirmed = raw`, `Pending` unchanged unless promoted.
  - `func Outbound(e Echo, s reading.State) (patch ReadeckPatch, e2 Echo, needed bool)` — target raw from the mapping in Global Constraints; `needed` false if target equals `Confirmed`; otherwise `Pending = &target`, patch holds only differing fields plus `ReadAnchor: ""`.
  - `type ReadeckPatch struct{ Progress *int; Archived *bool; ReadAnchor *string }`
  - `func Acknowledge(e Echo) Echo` — pending becomes confirmed after a successful push.

- [ ] **Step 1: Write the failing tests**:
  - `TestFirstSight` (archived 0 → Read; {false,45} → Reading approx 0.45; {false,0} → Unread)
  - `TestInbound_ArchiveMeansRead`, `TestInbound_UnarchiveMeansUnread`, `TestInbound_MarkAsUnreadButton` ({false,100}→{false,0} → MarkUnread)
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
  - `type Store interface` (in `ports.go`), all methods scoped by `reading.UserID`, with `WithTx(ctx, func(Store) error) error`; methods: `Documents`, `Document`, `PutDocument`, `State`, `PutState`, `Tokens`, `PutTokens`, `UpdateApplied(user, id) (bool, error)`, `MarkUpdateApplied`, `Echo`, `PutEcho`, `QueueOutbound(user, doc)`, `TakeOutbound(user) ([]reading.DocumentID, error)`, `DeviceUser(tokenHash string) (reading.UserID, reading.DeviceID, error)`, `PutDevice`, `Cursor(user, source) (time.Time, error)`, `PutCursor`.
  - `type SyncRequest struct { Updates []DeviceUpdate; Held map[reading.DocumentID]reading.FileVersion }`, `DeviceUpdate` = wire-independent mirror of `reading.Update` plus `DocumentID` and `DeviceTime time.Time`.
  - `type Manifest struct { Libraries []Library; Documents []ManifestDoc; Tokens map[reading.CycleToken]int; Count int; Complete bool }`; `ManifestDoc{ Doc Document; State reading.State; Ranks map[LibraryID]int }` — only documents member of at least one library.
  - `type SyncService struct{ store Store; libraries func(reading.UserID) []Library }`; `func (s *SyncService) Sync(ctx context.Context, user reading.UserID, device reading.DeviceID, req SyncRequest) (Manifest, error)` — in one transaction: for each update in order, skip if already applied, apply with `reading.Apply` (deleted documents included), store, mark applied, queue outbound for the document; then build the manifest.

- [ ] **Step 1: Write the failing tests** (with an in-memory fake `Store`):
  - `TestMembers_NotReadIncludesReading`, `TestMembers_LabelsAnyOf`, `TestMembers_SortByTitleThenAdded`, `TestMembers_ExcludesDeleted`
  - `TestSync_AppliesInOrderAndBuildsManifest` (position then MarkRead → state Read; manifest `Complete`, `Count` = len(Documents))
  - `TestSync_ResendAfterLostAnswer` (same request twice → second applies nothing, state identical, continuation via PrevWriteID accepted on a third update with an old base)
  - `TestSync_UpdateForDeletedDocument` (document `Deleted`, update applied to its state, no error, document absent from manifest)
  - `TestSync_QueuesOutbound` (an applied update queues the document once)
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
- Produces: `sqlite.Open(path string) (*Store, error)` implementing `hub.Store` (WAL mode, `foreign_keys=on`, schema applied idempotently with `CREATE TABLE IF NOT EXISTS`, a `schema_version` table set to 1); `files.New(dir string) *Store` with `Put(r io.Reader) (reading.FileVersion, int64, error)` (writes to a temp file, sha256 while copying, renames to `<dir>/<sha256>`), `Open(v reading.FileVersion) (io.ReadSeekCloser, error)`.
- Device tokens stored as sha256 hex only.

- [ ] **Step 1: Write the failing tests**: `TestStore_RoundTrip` (document, state with position, tokens, echo with pending, cursor), `TestStore_UserIsolation` (user B cannot read user A's document or state), `TestStore_TxRollback` (error inside `WithTx` leaves nothing written), `TestStore_OutboundCoalesced` (queue doc twice → `TakeOutbound` returns it once, then empty), `TestFiles_PutIsContentAddressed` (same bytes twice → same version, one file).
- [ ] **Step 2:** Run `go test ./internal/adapters/...` → FAIL.
- [ ] **Step 3:** Implement; schema columns follow the domain types one to one, every table has `user_id` in its primary key.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(store): SQLite and file stores`.

### Task 6: Readeck client and poller

**Files:**
- Create: `internal/adapters/readeck/client.go`, `internal/adapters/readeck/client_test.go`, `internal/domain/hub/poller.go`, `internal/domain/hub/poller_test.go`
- Modify: `internal/domain/hub/ports.go` (add `Readeck` and `Files` ports)

**Interfaces:**
- Produces:
  - Port `hub.Readeck`: `Changes(ctx, since time.Time) ([]Change, error)` (`Change{ID string; Time time.Time; Deleted bool}`; zero `since` = all), `Bookmark(ctx, id string) (Bookmark, error)` (`Bookmark{ID, Title, Site, Lang, Description string; Authors, Labels []string; Created time.Time; Loaded, HasArticle bool; Raw upstream.ReadeckRaw}`), `EPUB(ctx, id string) (io.ReadCloser, error)`, `Patch(ctx, id string, p upstream.ReadeckPatch) error`.
  - Port `hub.Files`: `Put(io.Reader) (reading.FileVersion, int64, error)`.
  - `readeck.New(baseURL, token string, hc *http.Client) *Client` implementing `hub.Readeck`.
  - `type Poller struct{...}`; `func (p *Poller) Cycle(ctx context.Context, user reading.UserID) error`: 1) changes since cursor minus 5 s; 2) for deletes: mark document `Deleted`; for updates: fetch bookmark, skip unless `Loaded && HasArticle`; new document → download EPUB once, `FirstSight`, store (nothing queued); known document → update metadata, `Inbound`, apply returned updates with `reading.Apply`; 3) store cursor = max `Change.Time` seen; 4) push: `TakeOutbound`, for each `Outbound` → `Patch`, on success `Acknowledge`, on error keep `Pending`, re-queue, and continue with the next document; 5) return the first error after finishing.

- [ ] **Step 1: Write the failing tests**:
  - client, against `httptest`: `TestClient_ChangesSendsSince` (RFC3339 `since` query, bearer header), `TestClient_PatchSendsOnlySetFields` (JSON body has `read_progress` and `read_anchor` only), `TestClient_Non2xxIsError`.
  - poller, with fakes: `TestPoller_FirstSightPushesNothing` (300 archived bookmarks → 300 documents Read, zero `Patch` calls), `TestPoller_SkipsNotLoadedOrNoArticle`, `TestPoller_DeleteMarksDeleted`, `TestPoller_ArchiveInReadeckMarksRead`, `TestPoller_PollsBeforePush` (Readeck shows archived, device queued reading 0.5 → state Read, patch not sent), `TestPoller_PushFailureRetries` (Patch fails → document re-queued, pending kept; next cycle succeeds → acknowledged), `TestPoller_CursorUsesReadeckTime`.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `go test ./...` → PASS.
- [ ] **Step 5:** Commit `feat: Readeck client and poller`.

### Task 7: HTTP API, configuration and commands

**Files:**
- Create: `internal/adapters/httpapi/server.go`, `internal/adapters/httpapi/wire.go`, `internal/adapters/httpapi/server_test.go`, `internal/adapters/config/config.go`, `internal/adapters/config/config_test.go`
- Modify: `cmd/reader-hub/main.go`

**Interfaces:**
- Consumes: `hub.SyncService`, `hub.Store`, `files.Store`, `hub.Poller`.
- Produces:
  - `POST /api/v1/sync` (Bearer device token) — JSON request `{"updates":[...], "held":{...}}`, response `{"libraries":[...], "documents":[...], "tokens":{...}, "count":N, "complete":true}`; field names snake_case; positions as `{"format":1,"file":"<sha>","spine":0,"fraction":0.42,"approximate":false}`. Bodies over 1 MiB → 413; invalid JSON → 400, nothing applied.
  - `GET /api/v1/files/{version}` (Bearer) — serves the file only if it is the current file of a document of that user; `http.ServeContent` (Range, ETag = version).
  - `GET /healthz` → 200.
  - Config file (JSON, path from `READER_HUB_CONFIG`): `{"listen":"127.0.0.1:8020","state_dir":"/var/lib/reader-hub","poll_interval":"1m","healthcheck_url":"","users":[{"id":"gaugendre","readeck":{"url":"http://localhost:8006","token_file":"/run/agenix/reader-hub-readeck-gaugendre"},"libraries":[{"id":"readeck","name":"Readeck","sources":["readeck"],"status":"not_read","sort":[{"field":"added","desc":true}]}]}]}`; `config.Load(path) (Config, error)` validates unique user and library IDs and reads token files.
  - `reader-hub serve`: opens stores, starts one poller loop per user (`poll_interval`, pings `healthcheck_url` after each successful cycle when set), serves HTTP; graceful shutdown on SIGTERM.
  - `reader-hub device-add --user <id> --name <name>`: creates a device, prints its token once (32 random bytes, base64url).

- [ ] **Step 1: Write the failing tests**: `TestAPI_SyncRequiresToken` (401 without or with a wrong token), `TestAPI_SyncRoundTrip` (update in, manifest out with the expected JSON field names), `TestAPI_TruncatedBody` (half a JSON body → 400, store unchanged), `TestAPI_FileOnlyForOwner` (user B's token on user A's file → 404), `TestAPI_FileRange` (Range request → 206), `TestConfig_DuplicateLibraryID`.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Implement and wire `main.go`.
- [ ] **Step 4:** Run `go vet ./... && go test ./... && nix build` → all succeed.
- [ ] **Step 5:** Manual check: run `reader-hub device-add` then `serve` against a local config pointing at a Readeck test token; `curl -H "Authorization: Bearer …" -d '{"updates":[],"held":{}}' localhost:8020/api/v1/sync` returns `complete: true` with the bookmarks.
- [ ] **Step 6:** Commit `feat: HTTP API, configuration and commands`.

### Task 8: Deployment on srv-1 (repository `Crocmagnon/nixos-config`)

**Files** (in nixos-config, new branch, worktree via `git wt-add`):
- Modify: `flake.nix` (input `reader-hub = { url = "github:Crocmagnon/reader-hub"; inputs.nixpkgs.follows = "nixpkgs"; }`), `overlays/` (new `reader-hub.nix` exposing `pkgs.reader-hub`, like `overlays/readlist-tagger.nix`)
- Create: `hosts/srv-1/services/reader-hub.nix`; Modify: `hosts/srv-1/services/default.nix`, `hosts/srv-1/services/restic.nix`, secrets declaration (`reader-hub-readeck-gaugendre.age`, created by Gabriel: Claude Code cannot run `agenix`)

**Interfaces:**
- Consumes: the binary and config format from Task 7.

- [ ] **Step 1:** `reader-hub.nix`: `systemd.services.reader-hub` (`DynamicUser`, `StateDirectory = "reader-hub"`, `LoadCredential` for the Readeck token, `after = [ "readeck.service" ]`, `Restart = "on-failure"`), config written with `pkgs.writeText` from a Nix attrset (`builtins.toJSON`), listen `127.0.0.1:8020`; healthchecks check `reader-hub` pinged by the poller.
- [ ] **Step 2:** Caddy: `reader-hub.srv-1-pub.augendre.info` (covered by the existing `*.srv-1-pub` wildcard, no DNS change), public, only `/api/v1/*` and `/healthz` proxied, everything else 404, `import common_headers`.
- [ ] **Step 3:** restic: add `/var/lib/private/reader-hub`; stop the service during the backup like crosspoint-sync.
- [ ] **Step 4:** Comment header in `reader-hub.nix` (French, like the other modules): what it is, how to add a device (`sudo systemd-run … reader-hub device-add` or the exact command that works with DynamicUser), where the state lives.
- [ ] **Step 5:** `nix flake check` and build srv-1 (`mise run` dry build task used by the repo) → succeed.
- [ ] **Step 6:** Draft PR in nixos-config; after Gabriel creates the secret and merges, deploy with `mise run srv-1`.
- [ ] **Step 7:** Verify on srv-1: service active; `curl https://reader-hub.srv-1-pub.augendre.info/healthz` → 200; `/` → 404; sync with a device token returns the Readeck library; archive an article in Readeck → after one poll, it leaves the manifest; a sync with a "reading 0.5" update → Readeck shows 50 % and the article unarchived.
