# reader-hub third slice (BookOrbit) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** reader-hub mirrors one user's BookOrbit books (EPUB primary file) next to their articles, keeps each book's file versions by content signature, converts positions to and from BookOrbit's percentages through the spine's text lengths, reconciles read / unread / progress with BookOrbit in both directions, and offers `bookorbit` as a source of collections in the web UI; in the local stack and deployed on srv-1.

**Architecture:** The domain gains a `reading.Spine` (each spine document's hash and text length, per file version) with the percentage conversions and the translation of a position between versions; spines are computed by the files adapter at download and stored per version. The poller fetches a document's file again when the source's `Item.FileTag` changes, keeps the new bytes only if the content signature changed, and translates the reading state into the new version; device positions naming an older version are translated on arrival. A new adapter, `internal/adapters/bookorbit`, implements `hub.Source` and `hub.Lister` from one paged listing of the whole catalogue per cycle. SQLite gets migration v4.

**Tech Stack:** Go 1.27, `modernc.org/sqlite` (no new dependency), stdlib `archive/zip`, `encoding/xml`, `net/http`; BookOrbit 3.9.0 (`ghcr.io/bookorbit/bookorbit:3.9.0`, PostgreSQL with pgvector) for the local stack; NixOS module in `Crocmagnon/nixos-config`.

**Spec:** `docs/superpowers/specs/2026-11-28-reader-hub-design.md`: "Books store", "Files, versions and document identity", "Positions" (across versions, approximate positions, overall percentage), "State coming from sources" (BookOrbit bullet), "Replication with the sources" and its "BookOrbit" section, "Deleted upstream", "Risks". `docs/superpowers/specs/2026-11-30-web-ui-design.md` binds for collections (managed in the database, sources = the user's configured sources). Conventions come from `docs/superpowers/plans/2026-11-30-slice-2-miniflux.md`. The spec was updated with this plan (its "BookOrbit", "Positions" and "Device protocol" sections) to say what this slice does; the plan does not contradict it.

## Global Constraints

- **`main` builds and passes `mise run lint && mise run test` after every task**: each task's PR is merged into `main` on its own.
- Every Global Constraint of the earlier slices still applies: layout rules, multi-user scoping, transactions per document with source HTTP calls outside them, device clocks informational only, no new dependency (`vendorHash` unchanged, `git diff main -- go.mod go.sum` empty).
- **BookOrbit API, verified in its source at tag v3.9.0** (paths under `server/src/modules/`). Base `<url>/api/v1`. Auth header `Authorization: Bearer <key>` (keys start with `bok_`; a 401 is an expired, revoked or disabled key and fails the poll loudly).
  - Catalogue: `POST /books/query` (`book.controller.ts` `globalQuery`, every library the key may see) with body `{"sort":[{"field":"addedAt","dir":"asc"}],"pagination":{"page":P,"size":200}}` → `{"items":[card…],"total":N,"page":P,"size":200}`. 200 is the maximum `size`. The sort always ends with `books.id ASC` (`book-sort-builder.service.ts`), so pages are stable; `processing` books are never listed. Do not send `collapseSeries` or `collapseLinked` (collapsing happens only when they are `true`).
  - Card fields used (`assemble-book-cards.ts`): `id`, `status` (`present` | `missing`), `title`, `authors` ([]string), `language`, `tags`, `addedAt` (RFC 3339), `files` (`id`, `format`, `role`, `sizeBytes`; the primary file has role `primary`), `readingProgress` (the **primary file's** percentage 0–100, or null), `readStatus` (`{status, source}` or null; `source` is `auto` or `manual`).
  - Download: `GET /books/files/{fileId}/download` (needs the key's `library_download` permission), the stored bytes as is.
  - Status: `PATCH /books/{bookId}/status` `{"status":"read"|"unread"|"reading"}` → 200. Statuses are **per book** (`user_book_status`), not per file.
  - Progress: `PUT /reading-progress` `{"writes":[{"fileId":F,"percentage":X}]}` (X in 0–100, up to 25 writes) → `{"results":[{"fileId":F,"status":"saved"|"superseded",…}]}`. Without `editedAt` it is never `superseded`. The column is a PostgreSQL `real` (float32): 33.3 reads back as 33.29999923706055. A write without `text.cfi` / `koreader` clears them.
  - No rate limit on these routes (the throttler only applies to routes with `@Throttle`, i.e. auth).
- **BookOrbit behaviour that matters** (v3.9.0):
  - Every progress write goes through `ReadingAttemptService.recordActivity` (`user-book-status/reading-attempt.service.ts`), which projects an `auto` status (`reading`, `rereading`, or `read` at the library's `markAsFinishedPercentComplete`, default 98) **over a manual one**: the manual-status guard of `UserBookStatusService.autoUpdate` is unreachable, since `ReadingAttemptService` is always provided. One exception: after a completed read, progress changes nothing unless it went at least 10 points backward ("strong reread evidence"), so a manual `unread` set after a completed read survives later progress.
  - A merge (`book-consolidation/book-merge-rules.ts`) keeps the target book's ID, reparents the source book's files to it (file IDs kept, so per-file progress follows), and reconciles statuses; the source book disappears.
- **Source name** `"bookorbit"`. A BookOrbit document: `UpstreamID` = book ID in decimal; `Title` = `title`; `Site` empty; `Authors` = `authors`; `Labels` = `tags` (calibre-web's tags import as BookOrbit tags; genres are metadata-provider noise and are left out); `Lang` = `language` or empty; `Created` = `addedAt` (stored as `AddedAt`); `Description` empty. `Readable` = `status == "present"` **and** the file with role `primary` has format `epub` (case-insensitive): card progress is the primary file's, so a book whose EPUB is not its primary file would echo the wrong file's progress. BookOrbit's default format priority puts EPUB first. `FileTag` = `"<primary file id>:<sizeBytes>"`, or `"<primary file id>:"` when `sizeBytes` is null.
- **Raw values** (BookOrbit's vocabulary, Gabriel's gesture rules): a card whose `readStatus.source` is `manual` and whose status is `read`, `skimmed` or `abandoned` → `"read"`; manual `unread` or `want_to_read` → `"unread"`; anything else (auto, null, other manual statuses) → `"p=<pct>"`, `pct` = `readingProgress` (null = 0) rounded to one decimal, formatted `%.1f`. Rounding absorbs the float32 round trip.
- **Outbound mapping:** `Read` → `"read"` (PATCH `read`); `Unread` → `"unread"` (PATCH `unread`); `Reading` → `"p=<min(round1(percent·100), 97.0)>"` (PUT progress, **then** PATCH `reading` when the confirmed raw is `"read"` or `"unread"`, so that BookOrbit leaves the manual status: see Review Focus 2). The order matters: a PATCH `reading` that succeeded before a failed PUT would leave the old percentage under a non-`read`/`unread` status, read back as a progress gesture that pulls the devices forward; a PUT that succeeded before a failed PATCH leaves the raw equal to the confirmed one, and the push is simply sent again. On a book read once already, PATCH `reading` projects a **manual `rereading`** (`reading-attempt.service.ts` `applyManualStatus`), which `rawOf` reads as `p=X`. 97 keeps BookOrbit from deriving `read` at its default 98 % threshold while the reader is still reading.
- **Percentages through the spine:** overall percentage of a position = (text lengths of the spine documents before it + fraction × its own length) / total. A spine that is unknown, or whose total is 0, gives the position's fraction (the article rule, unchanged for Readeck and Miniflux). Text length = code points of the text outside `head`, `script` and `style`, whitespace runs collapsed to one space (`utf8.RuneCountInString(strings.Join(strings.Fields(text), " "))`). It is an approximation for percentages only; the normative definition for positions comes with the clients.
- **Content signature** = the ordered list of spine document hashes (hex sha256 of each document's bytes). Spines are stored per file version and never deleted (a few rows per version), so positions in an old version stay translatable after its bytes are freed.
- **Translation across versions** (spec "Across versions"): same file → unchanged. A position at the start (`IsStart()`) stays the start of the new version (spine 0, fraction 0, not approximate): an unread book must not become "approximate, past the cover". Otherwise the spine document is found in the new version by hash (same index first if its hash matches, else the first document with that hash), else by the same index when both spines have the same length; the fraction and the approximate flag carry over. Otherwise the position becomes `to.At(from.Percent(p))`, approximate. Spine hrefs are not compared (YAGNI: hash and index cover a corrected chapter and an inserted one).
- **Schema v4**: `ALTER TABLE documents ADD COLUMN file_tag TEXT NOT NULL DEFAULT ''` and `CREATE TABLE spines (version TEXT NOT NULL, idx INTEGER NOT NULL, hash TEXT NOT NULL, text_len INTEGER NOT NULL, PRIMARY KEY (version, idx))`, appended to `migrations`.
- **Change detection, designer's call replacing the spec's "first pages by `updatedAt` + periodic full comparison with each book's `contentVersion`":** every cycle lists the whole catalogue (one request per 200 books), which is at once the change listing, the source of `Item`s and the full comparison's ID list. No per-book detail request: the file marker comes from the card (`FileTag`). A file replaced by one of exactly the same size keeps its old version until its size changes (`ponytail:` comment in the adapter; upgrade path: the detail's `contentVersion`, one request per book). Above about 5000 books (25 listing requests a minute), revisit; srv-1 has 81.
- **Full comparison** as in slice 2 (`hub.Lister`, the same guard and `--confirm-deletions`). A listing is an error when any page's `total` differs from page 0's, or when the number of distinct IDs collected differs from that `total`: a book deleted while paging shifts the offsets (`offset = page × size`), so the book just after a page boundary is never served, and the poll must fail rather than see it as deleted. Checking only the last page's `total` is not enough: a book already listed and then deleted makes both counts N − 1.
- **Deferred in this slice (do not build):**
  - covers as separate downloads (devices read the cover inside the EPUB) and the book description (it needs a detail request per book);
  - series, series index and a series sort key (no collection uses them; a field, a column and a wire change when one does);
  - **carry-over** of a soft-deleted book's state to a merged one: a BookOrbit merge keeps the target book's ID (already a reader-hub document, so there is no first sight) and the source book disappears. What is lost is the merged-away book's reader-hub state (exact position, and the status and cycle that came from the devices); BookOrbit's reconciled status reaches the target as an ordinary inbound gesture, and the target's card progress stays its own primary file's. Accepted: 81 books on srv-1 and merges are rare. Doing it right needs a check at appearance and at deletion (the comparison runs after the changes in a cycle);
  - the native locator cache and the `koreader` field of progress writes; positions in the held version in the manifest (the server translates a device position from an older version on arrival instead; a client applies a manifest position only to the file version it names: both written into the spec's "Positions" and "Device protocol" by this plan's PR);
  - new versions of Readeck articles (their `FileTag` stays empty), Socket.IO, the one-time import.

## Review Focus

1. **BookOrbit's float32 progress**: a pushed 33.3 % reads back as 33.29999923706055; it must count as the echo, with no gesture and no second push. → Task 5 `TestClient_EchoStable`, Task 7 `TestE2E_BookProgressPushed`.
2. **A book already read once in BookOrbit, marked unread on a device, then read again**: BookOrbit keeps the manual `unread` against small progress, so a plain progress push would never be confirmed and would be resent every minute. The push writes the progress, then leaves the manual status, and is confirmed once; a failure between the two never moves the devices. → Task 5 `TestClient_PushProgressLeavesManualStatus`, Task 7 `TestE2E_BookRereadAfterUnread` (the fake models the guard and the manual `rereading`).
3. **A book already listed, deleted in BookOrbit before the next page is fetched**: the book after the page boundary is skipped by the shifted offsets; the listing fails and nothing is soft-deleted that cycle. → Task 5 `TestClient_ListingShiftedByDeletion`.
4. **A new file version with a chapter inserted, while a device still reports positions in the old one**: the position lands in the same chapter (by hash), not approximate; the old file answers 404. → Task 4 `TestSync_PositionFromOlderVersionTranslated`, Task 7 `TestE2E_BookNewVersion`.
5. **BookOrbit rewriting a file (metadata written into it) without touching its chapters**: no new version, no download for devices. → Task 4 `TestPoller_SameSignatureKeepsVersion`, Task 7 `TestE2E_BookNewVersion`.

---

### Task 1: Spines and percentages in `reading`

**Files:**
- Create: `internal/domain/reading/spine.go`, `internal/domain/reading/spine_test.go`
- Modify: `internal/domain/reading/types.go` (`State.MovedTo`), `internal/domain/reading/types_test.go`

**Interfaces:**
- Produces:
  - `type SpineDoc struct { Hash string; TextLen int }` and `type Spine struct { File FileVersion; Docs []SpineDoc }` (Docs empty = unknown).
  - `func (sp Spine) Percent(p Position) float64` (0–1, rule in Global Constraints; a spine index past the end is clamped to the last document).
  - `func (sp Spine) At(percent float64) Position`: approximate position at an overall percentage, clamped to [0,1]. Unknown spine or total 0 → spine 0, fraction = percent. Otherwise target = percent × total; the first document with a non-zero length whose cumulative end reaches the target, fraction = (target − its start) / its length.
  - `func (sp Spine) SameContent(o Spine) bool`: both known and the same hashes in the same order.
  - `func Translate(p Position, from, to Spine) Position` (rule in Global Constraints).
  - `func (s State) MovedTo(p Position) State`: the same state with its position replaced; cycle, status, revision, write ID and writer unchanged (a version change is not a write).
- [ ] **Step 1: Write the failing tests** (`sp := Spine{File: "v1", Docs: []SpineDoc{{"a", 100}, {"b", 300}}}`):
  - `TestSpine_Percent`: spine 1 fraction 0.5 → 0.625; spine 0 fraction 0.5 → 0.125; `Spine{File: "v1"}` and a spine of zero lengths → the fraction.
  - `TestSpine_At`: 0.625 → spine 1, fraction 0.5, approximate, file `v1`; 0 → spine 0, 0; 1 → spine 1, 1; -1 and 2 clamp; unknown spine, 0.4 → spine 0, 0.4, approximate.
  - `TestSpine_AtSkipsEmptyDocs`: docs `{c,0},{a,100}`, 0 → spine 1 fraction 0.
  - `TestSpine_SameContent`: same hashes, other file → true; one hash differs, other length, either unknown → false.
  - `TestTranslate_ByHash`: from `a,b,c` to `a,x,b,c` (file `v2`), spine 1 fraction 0.4 → spine 2, 0.4, not approximate, file `v2`; an approximate input stays approximate.
  - `TestTranslate_SameStructure`: from `a,b` to `a,b2`, spine 1 → spine 1, same fraction.
  - `TestTranslate_Fallback`: from `a:100,b:100` spine 1 fraction 0.5 (75 %) to `c:100,d:100,e:200` → spine 2, fraction 0.5, approximate.
  - `TestTranslate_SameFile`: `p.File() == to.File` → `p` unchanged.
  - `TestTranslate_StartStaysStart`: the start of `v1` (`a:0,b:100`) into `v2` (`c:0,d:50,e:50`, other structure) → spine 0, fraction 0, not approximate, file `v2`.
  - `TestState_MovedTo`: after `Apply` of a position write, `MovedTo` changes only the position.
- [ ] **Step 2:** `go test ./internal/domain/reading/` → FAIL (undefined).
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `mise run lint && mise run test` → PASS.
- [ ] **Step 5:** Commit `feat(reading): spines, overall percentages and translation across file versions`.

### Task 2: Schema v4, spines in the store, EPUB spine reader

**Files:**
- Modify: `internal/domain/hub/ports.go`, `internal/domain/hub/catalog.go`, `internal/domain/hub/fake_store_test.go`, `internal/adapters/sqlite/store.go`, `internal/adapters/sqlite/store_test.go`, `internal/adapters/files/store_test.go`
- Create: `internal/adapters/files/spine.go`, `internal/adapters/files/spine_test.go`

**Interfaces:**
- Consumes: `reading.Spine`, `reading.SpineDoc` (Task 1).
- Produces:
  - `hub.Document.FileTag string`: the source's marker of the file it was downloaded from; empty for sources whose files never change.
  - `type Spines interface { Spine(ctx context.Context, v reading.FileVersion) (reading.Spine, bool, error); PutSpine(ctx context.Context, sp reading.Spine) error }` in `ports.go`. `PutSpine` of a version already stored is a no-op (a version's spine never changes). `PollerStore` and `SyncStore` both embed `Spines`.
  - `hub.Files` gains `Spine(v reading.FileVersion) (reading.Spine, error)`: the reading order of the stored EPUB `v`.
  - `sqlite`: migration v4 (Global Constraints), `file_tag` read and written with the document, `Spine` / `PutSpine` (`INSERT OR IGNORE`).
  - `files.Store.Spine`: open the zip; `META-INF/container.xml` → first `rootfile` `full-path`; the OPF's `manifest/item` (`id`, `href`) and `spine/itemref` (`idref`) in order; each href is URL-unescaped, stripped of any fragment, and joined to the OPF's directory with `path.Join`; `Hash` = hex sha256 of the entry's bytes; `TextLen` by the rule of Global Constraints, read with `encoding/xml` (`Strict = false`, `AutoClose = xml.HTMLAutoClose`, `Entity = xml.HTMLEntity`). Not a zip, no container, or a missing spine entry → error.
  - Text length: every `CharData` chunk outside `head`, `script` and `style` is appended followed by one space, then the rule of Global Constraints applies to the whole (so `<p>a</p><p>b</p>` counts `a b`; an inline tag inside a word adds one, an accepted approximation).
  - Fakes: `fakeStore` keeps spines in a map; `fakeFiles.Spine` reads the content up to an optional `#` as `hash:len` items separated by `|` (`"a:100|b:300"`; `"a:100|b:300#opf2"` has the same spine and other bytes, standing for an OPF rewrite), and any other content as one document whose hash is the content and whose length is its byte count.
- [ ] **Step 1: Write the failing tests:**
  - `TestStore_MigratesV3`: a v3 database (baseline + `migrations[0]`, `migrations[1]` applied by hand, as `TestStore_MigratesV2` does) with a document → `Open` → version 4, the document read back with `FileTag == ""`; a second `Open` is a no-op. Update the version assertions of the existing tests (`store_test.go` lines 85, 432, 537) from 3 to 4.
  - `TestStore_FileTagRoundTrip`, `TestStore_SpineRoundTrip` (missing → `found == false`; `PutSpine` twice with other values keeps the first).
  - `TestFiles_Spine` (a test helper builds the EPUB with `archive/zip`): OPF at `OEBPS/content.opf`, spine `ch1`, `ch2` with hrefs `Text/ch%201.xhtml` and `Text/ch2.xhtml#top`; `ch1` is `<html><head><title>T</title><style>p{}</style></head><body><p>Hello   world</p><script>x()</script><p>é</p></body></html>` → `TextLen` 13 (`Hello world é`), hashes equal the sha256 of each entry, `File` is the version.
  - `TestFiles_SpineNotEPUB`: plain bytes → error.
- [ ] **Step 2:** `go test ./internal/adapters/...` → FAIL.
- [ ] **Step 3:** Implement; existing hub tests still compile through the fakes.
- [ ] **Step 4:** `mise run lint && mise run test` → PASS.
- [ ] **Step 5:** Commit `feat(store): schema v4 with file tags and spines; read an EPUB's spine`.

### Task 3: Percentages through the spine in the poller

**Files:**
- Modify: `internal/domain/upstream/upstream.go`, `internal/domain/upstream/upstream_test.go`, `internal/domain/hub/poller.go`, `internal/domain/hub/poller_test.go`

**Interfaces:**
- Consumes: Tasks 1 and 2.
- Produces:
  - `upstream.FirstSight(raw Raw, sp reading.Spine, tr Translator, source string)`, `upstream.Inbound(e Echo, raw Raw, s reading.State, sp reading.Spine, tr Translator, source string)`, `upstream.Outbound(e Echo, s reading.State, sp reading.Spine, tr Translator)`: the `file` parameter becomes the spine (its `File`). A `Progress` gesture becomes `sp.At(g.Fraction)`; `Target` receives `sp.Percent(s.Position())`. `Translator`'s doc says the fraction is the overall percentage (0–1).
  - Poller: after each download, `sp, err := p.files.Spine(v)`; an error gives `reading.Spine{File: v}` (an unreadable spine degrades to the article rule, as for today's Readeck test bytes). A known spine is written with `PutSpine` in the transaction that writes the document. `func storedSpine(ctx context.Context, tx Spines, v reading.FileVersion) (reading.Spine, error)` returns the stored spine or `Spine{File: v}`; `inbound` and `push` use it for `d.File`.
- [ ] **Step 1: Write the failing tests:**
  - `upstream_test.go`: the existing tests pass `reading.Spine{File: file}` and keep their expectations. `TestInbound_ProgressThroughSpine`: spine `a:100,b:300`, a gesture of 0.625 → position spine 1, fraction 0.5, approximate. `TestOutbound_TargetThroughSpine`: state at spine 1 fraction 0.5 → `Target` receives 0.625.
  - `TestPoller_SpineRecordedAtDownload`: the fake source's file is `"a:100|b:300"` → after a cycle, the store holds that spine for the document's file; a first-sight raw with progress 62 → position spine 1, fraction ≈ (0.62·400 − 100)/300, approximate.
  - `TestPoller_PushUsesSpine`: a device position at spine 1 fraction 0.5 on that document → the push target encodes 62 (`int(0.625·100)` in `testTranslator`).
  - The Readeck and Miniflux poller tests pass unchanged.
- [ ] **Step 2:** `go test ./internal/domain/...` → FAIL.
- [ ] **Step 3:** Implement. Give `fakeSource`'s `bookmark` a `file string` (returned by `File`, default `"epub " + id`).
- [ ] **Step 4:** `mise run lint && mise run test` → PASS.
- [ ] **Step 5:** Commit `feat(hub): overall percentages through the spine's text lengths`.

### Task 4: File versions

**Files:**
- Modify: `internal/domain/hub/ports.go` (`Item.FileTag`), `internal/domain/hub/poller.go`, `internal/domain/hub/poller_test.go`, `internal/domain/hub/sync.go`, `internal/domain/hub/sync_test.go`

**Interfaces:**
- Consumes: Tasks 1–3.
- Produces:
  - `Item.FileTag string`: changes whenever the source's file may have changed; empty for sources whose files never change.
  - `reconcile`: a file is downloaded when the document is new, when it is deleted and its bytes are gone (as today), **or** when `it.FileTag != known.FileTag`. In the write transaction, for an existing document and a downloaded version `v != d.File`: let `old` = `storedSpine(d.File)`. If `p.stored(d.File)` (checked before the transaction) and `old.SameContent(sp)`, the download is discarded (`v` released after commit). Otherwise the new version is adopted: `d.File`, `d.FileSize` = `v`, size; the state becomes `s.MovedTo(reading.Translate(s.Position(), old, sp))`; the old version is released after commit. In every case `d.FileTag = it.FileTag`.
  - `func (p *Poller) release(ctx context.Context, v reading.FileVersion) error`: in a transaction, `FileInUse(v)`; if unused, `files.Remove(v)` after it. `softDelete` uses it after its transaction instead of its own check (one path to free a file).
  - No write-avoidance: BookOrbit lists every book every minute (Task 5), so every book goes through `reconcile` each cycle, about 81 small transactions a minute on srv-1. A `ponytail:` comment on the change loop of `Cycle` says so, and that skipping unchanged documents and echoes is the fix once a source holds a few thousand records.
  - `applyUpdate` (the free function in `sync.go`): a `SetPosition` whose `Position.File()` differs from `doc.File`, when both spines are stored, is translated with `reading.Translate` before `Apply`; otherwise it is applied as today.
- [ ] **Step 1: Write the failing tests** (fake source: bookmark `file` and `fileTag` fields, `Item.FileTag` from `fileTag`):
  - `TestPoller_NewVersionTranslatesPosition`: file `"a:100|b:100"`, tag `t1`; a device position at spine 1 fraction 0.4; then file `"a:100|x:50|b:100"`, tag `t2` → after a cycle `File` is the new version, the state is spine 2, fraction 0.4, not approximate, same revision; the old version is gone from `fakeFiles`; one download per cycle.
  - `TestPoller_SameSignatureKeepsVersion`: file `"a:100|b:100"`, then `"a:100|b:100#opf2"` with tag `t2` → `File` unchanged, `FileTag == "t2"`, the new bytes removed from `fakeFiles`, and a further cycle downloads nothing.
  - `TestPoller_NewVersionKeptWhileShared`: the old version is also another user's live document's file → it stays.
  - `TestPoller_UnknownOldSpineFallsBack`: the old version has no stored spine → the state takes `sp.At(fraction)`, approximate.
  - `TestSync_PositionFromOlderVersionTranslated`: document on `v2` (`a,x,b`), spines of `v1` (`a,b`) and `v2` stored; a device `SetPosition` with file `v1`, spine 1, fraction 0.3 → stored state spine 2, fraction 0.3, file `v2`.
  - `TestSync_PositionUnknownVersionAppliedAsIs`: file `vX` with no spine → applied as today.
  - The existing restore and soft-delete tests pass unchanged.
- [ ] **Step 2:** `go test ./internal/domain/hub/` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `mise run lint && mise run test` → PASS.
- [ ] **Step 5:** Commit `feat(hub): file versions by content signature; positions translated across versions`.

### Task 5: BookOrbit translator and client

**Files:**
- Create: `internal/adapters/bookorbit/translate.go`, `internal/adapters/bookorbit/translate_test.go`, `internal/adapters/bookorbit/client.go`, `internal/adapters/bookorbit/client_test.go`

**Interfaces:**
- Consumes: `hub.Source`, `hub.Lister`, `hub.Item`, `hub.Change`, `hub.ErrNotFound`, `upstream.Translator`.
- Produces:
  - `type card struct` (the fields of Global Constraints) and `func rawOf(c card) upstream.Raw` (rule of Global Constraints).
  - `type Translator struct{}`: `Gesture(prev, cur)`: `cur == "read" && prev != "read"` → `Read` (first sight included); `cur == "unread"` and `prev` is `"read"` or `p=X` with X > 0 → `Unread` (marking "want to read" a book never started must not open a cycle); `cur` = `p=X` with X > the previous percentage (0 when `prev` is not a `p=` raw) → `Progress` X/100; otherwise none (an unparsable raw included). `Target` per the outbound mapping.
  - `func New(baseURL, token string, hc *http.Client) *Client` (nil `hc` = `http.DefaultClient`), embedding `Translator`; `Name()` = `"bookorbit"`; `var pageSize = 200` (a var for tests).
  - `Changes(ctx, _)`: pages `POST /api/v1/books/query` until a page is short; every page's `total` must equal page 0's and the number of distinct IDs collected must equal it, else `catalogue changed while listing (%d books listed, %d reported)`. Keeps the cards in the client (`map[string]card`, replacing any previous listing) and returns one `Change{ID}` per card (zero `Time`: the cursor never moves, and `since` is ignored).
  - `Item(ctx, id)`: from the listing; an ID not in it → `hub.ErrNotFound` (only retried IDs can miss, and a listing that lost books fails above); called before any listing → an error that is not `ErrNotFound`. Mapping and `Readable`, `FileTag` per Global Constraints; `Raw = rawOf(card)`.
  - `File(ctx, id)`: downloads the listed card's primary file; non-2xx → error.
  - `Push(ctx, id, confirmed, target)`: `"read"` / `"unread"` → `PATCH /api/v1/books/{id}/status` `{"status":…}`. `p=X` → `PUT /api/v1/reading-progress` `{"writes":[{"fileId":<primary file id>,"percentage":X}]}`, whose result must be `saved`; then, when `confirmed` is `"read"` or `"unread"`, `PATCH … {"status":"reading"}`. A failed PUT sends no PATCH. A book absent from the listing → error. A `p=X` push to a book listed but not readable (its primary file is no longer an EPUB, or it is `missing`) → error: the percentage was computed on the EPUB and must not land on another file; `read` / `unread` are sent as usual. The document itself stays as it is, like a Readeck bookmark that stops being readable. The `ponytail:` comment in `Push` says the consequence: the entry stays queued, so the poll fails every minute (healthcheck red) until the book is readable again (fix the library's `formatPriority` or the file in BookOrbit).
  - `IDs(ctx)`: every listed book ID, readable or not; before any listing → error.
  - Any 401 → `bookorbit refused the API key (expired, revoked or disabled?)`. Compile-time `var _ hub.Source = (*Client)(nil)`, `var _ hub.Lister = (*Client)(nil)`.
- [ ] **Step 1: Write the failing tests** (`httptest` fake recording requests; progress stored as `float32` and served as `float64(float32(x))`):
  - `TestRawOf` (table): manual `read`, `skimmed`, `abandoned` → `read`; manual `unread`, `want_to_read` → `unread`; manual `reading`, `on_hold`, `rereading` with 40 → `p=40.0`; auto `read` at 99 → `p=99.0`; null status, null progress → `p=0.0`; 33.29999923706055 → `p=33.3`.
  - `TestTranslator_Gestures` (table): `""→read` Read; `""→unread` none; `""→p=30.0` Progress 0.30; `p=30.0→p=40.0` Progress 0.40; `p=40.0→p=10.0` none; `p=40.0→read` Read; `read→unread` Unread; `p=40.0→unread` Unread; `p=0.0→unread` none; `unread→unread` none; `unread→p=0.0` none; `read→p=97.0` Progress 0.97; `x→garbage` none.
  - `TestTranslator_Target`: Read → `read`; Unread → `unread`; Reading 0.333 → `p=33.3`; Reading 0.99 → `p=97.0`; Reading 0 → `p=0.0`.
  - `TestClient_ListsWholeCatalogue`: `pageSize = 2`, 5 cards → requests with pages 0, 1, 2, size 2, sort `addedAt` asc, header `Authorization: Bearer <key>`, no collapse fields → 5 changes; `Item` maps every field of Global Constraints.
  - `TestClient_ListingShiftedByDeletion`: `pageSize = 2`, 5 books; the fake deletes book 1 right after serving page 0 and pages by offset like BookOrbit (so book 3 is never served, and later pages report `total` 4) → error; `IDs` then errors. A book added during the listing → error too (the next poll lists it).
  - `TestClient_Readable`: present with a primary EPUB → readable, `FileTag` `"70:1234"`; primary PDF with a content EPUB → not; `missing` → not; format `EPUB` → readable.
  - `TestClient_ItemNotListed`: → `ErrNotFound`; `Item` before `Changes` → error, not `ErrNotFound`.
  - `TestClient_File`: GETs `/api/v1/books/files/70/download`; 404 → error.
  - `TestClient_PushStatus`: `read` → one PATCH `/api/v1/books/7/status` body exactly `{"status":"read"}`.
  - `TestClient_PushNotReadable`: a listed book whose primary file is a PDF → `p=40.0` errors, no request sent; `read` to the same book → one PATCH.
  - `TestClient_PushProgressLeavesManualStatus`: confirmed `p=10.0`, target `p=33.3` → only the PUT, body exactly `{"writes":[{"fileId":70,"percentage":33.3}]}`; confirmed `unread` → the PUT, then PATCH `{"status":"reading"}`, in that order; the PUT answering 500 → error and no PATCH; the PATCH answering 500 after a saved PUT → error and nothing else; a `superseded` result → error; 401 → the key error.
  - `TestClient_EchoStable`: push `p=33.3`, list again → `rawOf` of the card equals the target.
- [ ] **Step 2:** `go test ./internal/adapters/bookorbit/` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `mise run lint && mise run test` → PASS.
- [ ] **Step 5:** Commit `feat(bookorbit): catalogue, files, status and progress`.

### Task 6: Configuration, wiring and a fake BookOrbit

**Files:**
- Modify: `internal/adapters/config/config.go`, `internal/adapters/config/config_test.go`, `cmd/reader-hub/main.go`, `cmd/reader-hub/e2e_test.go`, `cmd/reader-hub/webui_e2e_test.go`, `CLAUDE.md` ("Design" lists this plan)
- Create: `cmd/reader-hub/fakebookorbit_test.go`

**Interfaces:**
- Consumes: everything above.
- Produces:
  - Config: `config.Readeck` is renamed `config.Conn` (`URL`, `TokenFile`) and used by `User.Readeck` and the new `User.BookOrbit *Conn` (JSON `bookorbit`, same rules as `readeck`). `Sources()` appends `"bookorbit"`, which makes it a source of collections in the web UI with no web change.
  - `pollOnce`: Readeck, Miniflux, then `bookorbit.New(u.BookOrbit.URL, token, hc)`, each failing alone.
- Test harness, used by Task 7 too: a **fake BookOrbit** in `httptest`: books in memory (ID, title, authors, tags, language, `addedAt`, `present`/`missing`, files with ID, format, role, bytes; a manual or auto status; a `float32` progress on the primary file). It serves the four routes of Global Constraints with their semantics (sort `addedAt` then ID, offset paging with `page`/`size`/`total`), checks the bearer key, can answer 401 to everything, records every PATCH and PUT body, and models BookOrbit's status rules: each book remembers whether it was ever `read`; PATCH sets a manual status, except PATCH `reading` on a book read before, which sets a manual `rereading`; a PUT sets the progress and, unless the status is manual `read` or `unread`, an auto status (`read` at ≥ 98, `reading` above 0). A helper `testEPUB(chapters ...string) []byte` builds a minimal EPUB with `archive/zip` (duplicated from the files adapter's test helper: test files cannot be shared across packages). `newEnv` configures it, with libraries `livres` (`["bookorbit"]`, `not_read`, title asc) and `sf` (`["bookorbit"]`, labels `["sf"]`). Every existing scenario passes unchanged.
- [ ] **Step 1: Write the tests** (one function each):
  1. `TestE2E_BookOrbitToDevice`: a 3-chapter EPUB book tagged `sf`, a PDF-primary book, a `missing` book → poll → only the first, in `livres` and `sf`, `labels` `["sf"]`, `added_at` from the card; its file downloads byte for byte.
  2. `TestE2E_BookStatusFromBookOrbit`: manual `read` → `read`, gone from `livres`, no PATCH. Auto `read` at 99 % on another book → still `reading`, approximate position in its last chapter. Manual `unread` on the first → new cycle, `unread`, no request.
  3. `TestE2E_BookOrbitDownDoesNotBlockReadeck`: the fake answers 401 → poll fails with the key error, a new Readeck bookmark still reaches the manifest.
  4. In `webui_e2e_test.go`, `TestE2E_CollectionFormOffersBookOrbit`: `GET /web/libraries/new` has a `bookorbit` checkbox; creating a collection with it reaches the device with the book.
  - `TestConfig_BookOrbit` (url and token_file required, relative token resolved, `Sources()` lists `bookorbit`).
- [ ] **Step 2:** `mise run test` → fails until the wiring exists. Fix any real bug a test reveals in its own `fix: …` commit, never by weakening a test.
- [ ] **Step 3:** `mise run lint && mise run test` → PASS, each scenario under a second.
- [ ] **Step 4:** Commit `feat: poll BookOrbit; configuration and a fake BookOrbit`.

### Task 7: End-to-end scenarios for books: progress, re-reading, versions, deletions

**Files:**
- Modify: `cmd/reader-hub/fakebookorbit_test.go`, `cmd/reader-hub/e2e_test.go`

**Interfaces:**
- Consumes: Task 6's fake BookOrbit and `newEnv`.
- Produces: the fake gains `remove(id…)` and `replaceFile(bookID, bytes)` (new bytes, new size, same file ID); the device helper gains `setPositionAt(doc, spine, fraction)` (`setPosition` = spine 0) and keeps the spine it adopts.
- [ ] **Step 1: Write the scenarios** (one function each):
  1. `TestE2E_BookProgressPushed`: chapters of lengths 100, 300, 100; the device sets spine 1 fraction 0.5 → poll → one PUT with `percentage` 50 ((100+150)/500), no PATCH; a second poll sends nothing (float32 echo). The device sets spine 2 fraction 0.99 → PUT 97. The device marks read → one PATCH `read`.
  2. `TestE2E_BookRereadAfterUnread`: a book with a manual `read` and progress 97; the device marks unread → PATCH `unread`; the device sets a position → the PUT, then PATCH `reading` (the fake now shows a manual `rereading`); a further poll sends nothing.
  3. `TestE2E_BookNewVersion`: the device holds the book at chapter 2 of 3 (spine 1); `replaceFile` with a chapter inserted before it, and the device sets a new position in the old version before syncing → poll, sync → manifest file is the new version, position spine 2, not approximate; `GET` of the old version → 404. Then `replaceFile` with the same chapters and another OPF (BookOrbit writing metadata) → poll → manifest file unchanged.
  4. `TestE2E_BookDeleted`: a book removed → soft-deleted, its file 404. 15 of 20 unread books removed → `pollFails`, all still listed; `ConfirmDeletions` → removed.
- [ ] **Step 2:** `mise run test` → a scenario failing on a real bug gets its fix in its own `fix: …` commit, never by weakening the scenario.
- [ ] **Step 3:** `mise run lint && mise run test` → PASS, each scenario under a second.
- [ ] **Step 4:** Commit `test: end-to-end scenarios for BookOrbit progress, re-reading, versions and deletions`.

### Task 8: BookOrbit in the local stack

**Files:**
- Modify: `dev/stack/up.sh`, `dev/stack/stack.py`, `dev/stack/README.md`, `CLAUDE.md` (the stack line mentions BookOrbit)

**Interfaces:**
- Produces: `run/env` gains `BOOKORBIT_URL`, `BOOKORBIT_USER`, `BOOKORBIT_PASSWORD`, `BOOKORBIT_TOKEN` (the API key), `BOOKORBIT_PID`. `stack.py` gains `epub <out> <title> <author> <lang> <chapter.html>…` (builds an EPUB with `zipfile`: `mimetype` first and stored, container, OPF, one XHTML per chapter from each article's `<article>`), `bookorbit books` (id, status, read status, progress, title), `bookorbit status <id> <status>`, `bookorbit progress <id> <pct>` (on the primary file), `bookorbit scan`.
- [ ] **Step 1: The BookOrbit block** in `up.sh`, after Miniflux:
  - `POSTGRES_IMAGE` becomes `pgvector/pgvector:pg18` (BookOrbit's compose image; it is built on `postgres:18`, same data layout), shared by Miniflux and BookOrbit: `docker exec … psql -U postgres -c 'CREATE DATABASE bookorbit'`. BookOrbit creates the `vector`, `pg_trgm`, `unaccent` and `uuid-ossp` extensions itself.
  - Books, free of rights because the stack's articles are written for it: `stack.py epub` writes *Three Stories* (the three articles as three chapters, `en`) into `run/books/three-stories/` and *The Orchard* (one chapter, `fr` in its metadata) into `run/books/the-orchard/`: one folder per book, since BookOrbit's libraries default to `book_per_folder` (as srv-1's).
  - `BOOKORBIT_VERSION=3.9.0`, image `ghcr.io/bookorbit/bookorbit:$BOOKORBIT_VERSION`, started with `start` like PostgreSQL: `docker run --rm --name reader-hub-dev-bookorbit-<port> --label "stack=$here/" --network host -e HOST=127.0.0.1 -e PORT=<port> -e POSTGRES_HOST=127.0.0.1 -e POSTGRES_PORT=<pg port> -e POSTGRES_USER=postgres -e POSTGRES_PASSWORD=<secret> -e POSTGRES_DB=bookorbit -e JWT_SECRET=<random> -e SETUP_BOOTSTRAP_TOKEN=<random> -e APP_URL=http://127.0.0.1:<port> -e PUID=$(id -u) -e PGID=$(id -g) -v "$run/books:/books" --tmpfs /data`. It migrates on start; wait on `/api/v1/health`.
  - Seed through the API: `POST /api/v1/auth/setup` (header `X-Setup-Token`, body `{username:"dev", name:"Dev", email:"dev@example.invalid", password:<secret with upper, lower and digit>}`) → `accessToken`; with it as bearer, `POST /api/v1/libraries` `{name:"Livres", icon:"book", folders:["/books"]}` (creating it starts a scan); wait until `POST /api/v1/books/query` reports both books; `POST /api/v1/api-keys` `{name:"reader-hub", access:"write", permissions:["library_download"], expiresInDays:null}` → `token` (keys cannot create keys: only a session can).
  - reader-hub config: `bookorbit` for user `dev` (`url` = `http://127.0.0.1:<port>`), library `livres` (`["bookorbit"]`, `not_read`, title asc). The final check expects `hub count` = articles + 2 (Miniflux) + 2.
- [ ] **Step 2:** README: BookOrbit in "What `up.sh` starts", the new `run/env` keys and commands, the shared pgvector container.
- [ ] **Step 3: Manual integration run** (record the outcome in the PR description): `up.sh` succeeds; `hub count` as above; *Three Stories* downloaded from reader-hub opens in KOReader (or passes `epubcheck`). `stack.py bookorbit status <id> read` → within a poll it leaves `livres`. A device position at the second chapter via `curl` on `/api/v1/sync` → `stack.py bookorbit books` shows the matching percentage and status `reading` (auto); a second poll sends nothing (reader-hub's log). A device `mark_read` → BookOrbit shows `read` (manual). `down.sh` leaves no container and no process.
- [ ] **Step 4:** Commit `feat(dev): BookOrbit in the local stack`.

### Task 9: Deployment on srv-1 (repository `Crocmagnon/nixos-config`)

BookOrbit 3.9.0 is already deployed on srv-1 by separate work (`~/bookorbit-deploy-report.md`, nixos-config PR #62, branch `bookorbit`): `bookorbit.service` listens on `127.0.0.1:8030` only (`hosts/srv-1/services/bookorbit.nix`, `HOST = 127.0.0.1`, `PORT = 8030`), with its library "Livres" in `/var/lib/bookorbit/library` (`book_per_folder`, `fileWriteEnabled = false`), 81 books, 43 manual `read` and 2 manual `unread` statuses imported from calibre-web. **Prerequisite: PR #62 is merged into nixos-config's `main`** (check it now, `gh pr view 62 --repo Crocmagnon/nixos-config`); branch this task from that `main`.

**Files** (in nixos-config, new branch, worktree via `git wt-add`):
- Modify: `hosts/srv-1/services/reader-hub.nix`, `hosts/srv-1/age/agenix-rules.nix` (add `reader-hub-bookorbit-gaugendre.age`), `flake.lock` (bump the `reader-hub` input once this slice is merged)
- Create: `hosts/srv-1/age/reader-hub-bookorbit-gaugendre.age`, made by the controller from `~/bookorbit-reader-hub.key` (`agenix -e` with the key piped in, never printed or logged). That key already exists (owner `gaugendre`, access `write`, permission `library_download`, no expiry, all libraries).

- [ ] **Step 1: Before deploying, on srv-1** (report the numbers to Gabriel), key read from the file and never echoed, against `http://127.0.0.1:8030/api/v1`:
  - `POST /books/query` `{"pagination":{"page":0,"size":200}}` → `total` (81 expected; above 5000, ask Gabriel first: Global Constraints), the number of readable books (status `present`, primary file `epub`), and **the number of books with an `epub` file that is not primary**: those never reach the devices (Global Constraints, `Readable`). If there are any, give Gabriel their titles and the fix (put `epub` first in the library's format priority, `formatPriority`).
  - `GET /libraries` → `markAsFinishedPercentComplete` of "Livres"; below 98, tell Gabriel (pushed progress is clamped at 97).
  - `sqlite3 /var/lib/private/reader-hub/reader-hub.db 'SELECT version FROM schema_version'` → `3` (no `sqlite3` on srv-1: `nix build --no-link --print-out-paths 'nixpkgs#sqlite^bin'`). Stop `reader-hub-poll.timer`, wait for `reader-hub-poll.service` to be inactive, stop `reader-hub.service`, take `.backup /var/lib/private/reader-hub/reader-hub.db.slice-web`, start both again.
- [ ] **Step 2: `reader-hub.nix`.** The user gains `bookorbit = { url = "http://127.0.0.1:8030"; token_file = "bookorbit-gaugendre"; };` (`127.0.0.1`, not `localhost`: BookOrbit listens on IPv4 only). `reader-hub-poll`: `LoadCredential` gains `bookorbit-gaugendre:${config.age.secrets."reader-hub-bookorbit-gaugendre".path}`, `after` gains `bookorbit.service`. The French header comment mentions BookOrbit as the third source, the `--confirm-deletions` lines gain the third `LoadCredential`, and the rollback, on the model of the existing one:
  1. stop the timer, wait for the poll, stop `reader-hub.service`;
  2. `UPDATE schema_version SET version = 3` (migration v4 only adds a column and a table, and the web-slice binary reads with explicit column lists);
  3. revert the nixos-config commit as a whole (new PR), deploy, start the units again. BookOrbit documents left in the database are then served as they are and never polled;
  4. **to come back to slice 3 later, first set `version = 4`**: replaying migration v4 on a database that has its column fails;
  5. last resort: put back `reader-hub.db.slice-web` (the `.backup` of Step 1), deleting `-wal` and `-shm`, units stopped; it also loses the devices' progress synced since the deploy.
- [ ] **Step 3:** `nix flake check` and the repository's srv-1 dry build → succeed.
- [ ] **Step 4:** Draft PR in nixos-config. Once Gabriel merges it, deploy with `mise run srv-1`.
- [ ] **Step 5:** Gabriel creates a collection "Livres" (source `bookorbit`) in the web UI: collections live in the database.
- [ ] **Step 6: Verify on srv-1:** `schema_version` = 4; the first poll (it downloads every EPUB: note its duration from the journal) and later polls succeed, healthchecks green; a later poll's duration with the whole catalogue; a sync lists the books in "Livres", the 43 read ones absent from a `not_read` collection; a book marked read in BookOrbit leaves it after one poll; a device position shows in BookOrbit as a percentage with status *reading*, and a second poll writes nothing; `du -sh /var/lib/private/reader-hub/files` before and after the first import.
