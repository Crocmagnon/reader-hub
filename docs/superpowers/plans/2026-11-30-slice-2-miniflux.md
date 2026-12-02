# reader-hub second slice (Miniflux) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** reader-hub mirrors one user's Miniflux entries next to their Readeck bookmarks, builds each entry's EPUB once with Readeck's rendering, reconciles read/unread with Miniflux in both directions, and serves a capped "Flux" library (newest unread entries, documents being read kept beyond the cap), deployed on srv-1.

**Architecture:** A second adapter, `internal/adapters/miniflux`, implements the existing `hub.Source` port (change listing by `changed_at`, item fetch, EPUB build, status push) plus a new optional `hub.Lister` port that the poller uses for a full comparison, because Miniflux deletes entries without leaving a trace in its change listing. The domain gains a library maximum count, routes outbound pushes by source, and frees the file of a soft-deleted document. SQLite gets its first numbered migration (v1 → v2), because v1 is live on srv-1.

**Tech Stack:** Go 1.27, `modernc.org/sqlite` (still the only dependency), stdlib `encoding/xml` (lenient HTML to XHTML), `archive/zip`, `html/template`, `net/http`; Miniflux 2.3.5 (PostgreSQL) for the local stack; NixOS module in `Crocmagnon/nixos-config`.

**Spec:** `docs/superpowers/specs/2026-11-28-reader-hub-design.md`: "Files, versions and document identity" (Miniflux bullet), "State coming from sources", "Replication with the sources", "Deleted upstream", "Libraries" (maximum count), "Risks" (Miniflux volume), "Left to the builder". The first slice's plan, `docs/superpowers/plans/2026-11-29-first-slice-readeck.md`, sets the conventions this plan keeps.

## Global Constraints

- Every Global Constraint of the first slice still applies: the layout rules, multi-user scoping, transactions per document with source HTTP calls outside them, device clocks informational only, writers recorded generically.
- **No new dependency.** Readeck's converter pulls `templ`, `gabriel-vasile/mimetype`, `go-shiori/dom`, `google/uuid` and `x/net/html`: none of them come along. HTML to XHTML uses `encoding/xml` in non-strict mode, media types come from `http.DetectContentType`, and the chapter template is `html/template`. `vendorHash` in `flake.nix` must stay unchanged; if it changes, a dependency slipped in.
- Code copied from Readeck (`pkg/epub/epub.go`, `pkg/epub/types.go`, the chapter layout of `internal/bookmarks/converter/x-epub.templ`, the compiled `epub.css`) keeps its SPDX header (`AGPL-3.0-only`, © Olivier Meunier) and adds `// Adapted for reader-hub: <what changed>.`
- Miniflux routes (verified in Miniflux 2.3.5's source, the version on srv-1). Auth header `X-Auth-Token: <token>`.
  - `GET /v1/entries?[status=unread|changed_after=<unix s>]&order=id&direction=asc&limit=N&after_entry_id=<last id>` → `{"total":n,"entries":[entry…]}`: keyset pagination on `id` inside the window. `changed_after` is strict (`changed_at >`), in whole seconds. Do not page by offset over `order=changed_at`: a bulk mark-read gives every entry the same `changed_at`, with no tie-breaker.
  - `GET /v1/entries/{id}` → entry; 404 if absent.
  - `GET /v1/entries/ids?limit=10000` → `{"total":n,"entry_ids":[…]}`, every status. This route ignores `after_entry_id`, `order` and `direction` (it sorts by ID descending and pages by offset only), so the client sends one request and treats `total != len(entry_ids)` as an error (more than 10000 entries is not supported).
  - `PUT /v1/entries` with `{"entry_ids":[id],"status":"read"|"unread"}` → 204, **also for unknown IDs**: a push never reveals a deletion, and the full comparison does.
  - Entry fields used: `id, status, title, url, author, content, language, created_at, changed_at, feed{title, site_url, category{title}}`. Miniflux rewrites content image URLs to its media proxy when its media proxy mode covers them, as absolute URLs under its `BASE_URL`: on srv-1 that is `https://reader.augendre.info/`, not the `http://localhost:8001` reader-hub uses.
- Miniflux behaviour that matters (2.3.5 source): `changed_at` moves on status and starred changes, not on content refreshes, and a bulk change (mark all as read) gives every entry the same `changed_at`. Entries are **hard-deleted**, leaving a tombstone, by a daily cleanup that skips starred entries: read entries after `CLEANUP_ARCHIVE_READ_DAYS` (default 60), and **unread entries too** after `CLEANUP_ARCHIVE_UNREAD_DAYS` (default 180, counted from `created_at`; srv-1 keeps both defaults). "Flush history" deletes read entries at once, and deleting a feed deletes its entries. There is no `removed` status any more. The change listing therefore never reports a deletion.
- Miniflux gesture rules (Gabriel's decisions): `read` and `unread` are both explicit gestures. Opening an entry on the web (`mark_read_on_view`, left on) is read. `read` → `unread` is unread (new cycle). Miniflux carries no progress. Outbound: read → `read`; reading and unread → `unread`.
- Source names, stored as `Document.Source`: `"readeck"`, `"miniflux"`.
- A Miniflux document: `UpstreamID` = entry ID in decimal, `Title` = title, `Site` = feed title, `Authors` = `[author]` when not empty, `Labels` = `[feed category title]`, `Lang` = `language`, `AddedAt` = `created_at` (when Miniflux received the entry; Gabriel's ruling), `Description` empty. Mapping the category to a label lets one label filter cover both sources ("Readeck tech + Miniflux tech").
- Maximum count (spec "Libraries"): applied after filters and sort. The first N documents stay, plus every later document that passes the filters and is `Reading`. Ranks are indexes in the resulting list.
- Schema: the deployed database is version 1. Every change from now on is a numbered migration applied by `sqlite.Open` in one transaction. `schema.sql` stays the v1 baseline, and a database newer than the binary is refused.
- Full comparison: it compares only the documents of the source being polled (`Document.Source == src.Name()`), and runs **on every cycle**, not periodically as the spec says. It is one request, and a periodic schedule would need extra stored state for nothing. Read documents missing upstream are always soft-deleted, since the 60-day purge and "flush history" delete read entries in bulk. The guard counts only the missing documents that are **not read** (unread or reading). The daily 180-day purge of unread entries trickles in under the guard. A backlog imported all at once (the first import) reaches 180 days on the same day, and that day can trip the guard: the `--confirm-deletions` procedure of Task 10 lets it through. It refuses when more than `massDeleteMin = 10` of them are missing **and** they are more than `massDeleteShare = 0.2` of the source's non-deleted, not-read documents. `reader-hub poll --confirm-deletions` lifts the refusal for one run.
- Deferred in this slice (do not build): feed filters and feed icons, re-extraction or new versions of a Miniflux EPUB (built once), the full comparison for Readeck (its sync route reports deletions), enclosures (images included), BookOrbit, OPDS, web UI, client changes.

## Review Focus

1. **Entry content that is HTML, not XML** (unclosed `<p>`/`<li>`, `<br>`, `&nbsp;`, unquoted attributes, stray end tags): the chapter is still well-formed XHTML, and the text is kept. → Task 5 test `TestXHTML_TagSoup`.
2. **One user's outbox holding Readeck and Miniflux documents**: each source's cycle pushes only its own documents and leaves the others queued, never dropping or misrouting them. → Task 3 test `TestPoller_PushSkipsOtherSources`, Task 8 test `TestE2E_TwoSourcesOneLibrary`.
3. **The first start of this release on srv-1's existing v1 database**: the libraries and every row survive, the version becomes 2, and a second start does nothing. → Task 2 test `TestStore_MigratesV1`.
4. **Miniflux answering an empty or partial ID list, or a feed deleted with hundreds of unread entries**: nothing is soft-deleted, the poll fails loudly, and `--confirm-deletions` lets it through. Even then, the Readeck documents of the same user are never compared against Miniflux's IDs, so their state and files stay untouched. → Task 4 tests `TestPoller_FullComparisonRefusesMassDelete` and `TestPoller_FullComparisonScopedToSource`.
5. **A bulk mark-read on the web giving hundreds of entries the same `changed_at`**: every one of them is seen and reconciled, none skipped by pagination. → Task 7 test `TestClient_ChangesKeysetNoSkip`, Task 8 test `TestE2E_BulkMarkReadOnTheWeb`.

---

### Task 1: Library maximum count

**Files:**
- Modify: `internal/domain/hub/library.go`, `internal/domain/hub/library_test.go`

**Interfaces:**
- Produces: `Library.Max int` (0 = no maximum). `Members` keeps its signature and applies the rule from Global Constraints after sorting.

- [ ] **Step 1: Write the failing tests** (existing helpers `doc`, `statusState`, `wantMembers`):
  - `TestMembers_MaxCount`: 5 unread documents added on days 1–5, `Status: NotRead`, sort added desc, `Max: 3` → days 5, 4, 3.
  - `TestMembers_MaxKeepsReading`: same, with day 1 `Reading` → 5, 4, 3, 1 (day 1 has rank 3). With day 1 `Read` → 5, 4, 3.
  - `TestMembers_MaxZeroIsUnlimited`: `Max: 0` → all 5.
- [ ] **Step 2:** Run `go test ./internal/domain/hub/ -run TestMembers` → FAIL (`Max` undefined).
- [ ] **Step 3:** Implement: after sorting, keep index `i` when `lib.Max == 0 || i < lib.Max || states[d.ID].Status() == reading.Reading`.
- [ ] **Step 4:** Run `mise run test` → PASS.
- [ ] **Step 5:** Commit `feat(hub): library maximum count, documents being read kept beyond it`.

### Task 2: Schema v2, library maximum in the store, configuration

**Files:**
- Modify: `internal/adapters/sqlite/store.go`, `internal/adapters/sqlite/store_test.go`, `internal/adapters/config/config.go`, `internal/adapters/config/config_test.go`

**Interfaces:**
- Consumes: `hub.Library.Max` (Task 1).
- Produces:
  - `sqlite.Open` applies the v1 baseline (`schema.sql`, unchanged), then `var migrations = []string{ /* v2 */ "ALTER TABLE libraries ADD COLUMN max_count INTEGER NOT NULL DEFAULT 0" }`. Migration `i` takes the database to version `i+2`. Everything runs in the transaction `Open` already uses. A stored version greater than `1+len(migrations)` → `fmt.Errorf("database schema version %d is newer than this binary (%d)", …)`.
  - `PutLibraries` / `Libraries` persist `Max` as `max_count`.
  - `config.User.Miniflux *config.Miniflux` (`URL`, `TokenFile`, same rules as `Readeck`: both required, relative `token_file` resolved against `$CREDENTIALS_DIRECTORY`; plus optional `PublicURL`, JSON `public_url`: Miniflux's own `BASE_URL`, when it differs from `url`; it must parse as an absolute http(s) URL).
  - Library JSON gains `"max_count": N` (≥ 0). Every name in a library's `sources` must be a source configured for that user (`"readeck"` if `readeck` is set, `"miniflux"` if `miniflux` is set): `library <id>: source "<name>" not configured for user <id>`.

- [ ] **Step 1: Write the failing tests:**
  - `TestStore_MigratesV1`: open a raw `sql.Open("sqlite", path)`, execute the package's `schema` (the v1 baseline), insert a user and a library row with v1's columns, close. Then `Open(path)` → `schema_version` = 2, and `Libraries` returns the library with `Max == 0`. Close and `Open` again → no error, version still 2.
  - `TestStore_RefusesNewerSchema`: set `schema_version` to 99 → `Open` fails with "newer than this binary".
  - `TestStore_LibraryMaxRoundTrip`: `Max: 50` written and read back.
  - Update the existing `schema_version` assertion in `store_test.go` (line 82) from 1 to 2.
  - `TestConfig_Miniflux` (url and token_file required, relative token resolved, `public_url` optional and read, `"public_url":"reader"` rejected), `TestConfig_MaxCount` (`-1` rejected, `50` read), `TestConfig_LibrarySourceNotConfigured` (`"sources":["miniflux"]` on a user with only Readeck → error).
- [ ] **Step 2:** Run `go test ./internal/adapters/...` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `mise run lint && mise run test` → PASS.
- [ ] **Step 5:** Commit `feat(store): numbered migrations, schema v2 with library maximum count; Miniflux in the configuration`.

### Task 3: Poller across sources: route pushes by source

**Files:**
- Modify: `internal/domain/hub/poller.go`, `internal/domain/hub/poller_test.go`, `internal/domain/hub/ports.go` (doc comment of `Source.Changes`)

**Interfaces:**
- Produces: `Poller.push` leaves an entry untouched (no drop, no `DoneOutbound`, no push) when its document's `Source != src.Name()`. `Source.Changes` doc: "zero means the first import: every record the source mirrors" (Miniflux mirrors only unread entries at first import, Task 7).

- [ ] **Step 1: Write the failing test** `TestPoller_PushSkipsOtherSources`. Give `fakeSource` a `name` field (default `"readeck"`). One user has a document of `"readeck"` and one of `"other"`, both queued after device updates. `Cycle` with the readeck fake → one push, for the readeck document only, and the other document is still in `PendingOutbound`. `Cycle` with a fake named `"other"` → its push happens, and the readeck fake gets nothing more.
- [ ] **Step 2:** Run `go test ./internal/domain/hub/ -run TestPoller_PushSkipsOtherSources` → FAIL (the readeck cycle pushes both).
- [ ] **Step 3:** Implement the check in `push`'s first transaction, before the echo is read.
- [ ] **Step 4:** Run `mise run test` → PASS.
- [ ] **Step 5:** Commit `fix(hub): a source's cycle pushes only its own documents`.

### Task 4: Full comparison and release of deleted documents' files

**Files:**
- Modify: `internal/domain/hub/ports.go`, `internal/domain/hub/poller.go`, `internal/domain/hub/poller_test.go`, `internal/domain/hub/fake_store_test.go`, `internal/adapters/sqlite/store.go`, `internal/adapters/sqlite/store_test.go`, `internal/adapters/files/store.go`, `internal/adapters/files/store_test.go`

**Interfaces:**
- Produces (package `hub`):
  - `type Lister interface { IDs(ctx context.Context) ([]string, error) }`: every record the source still holds. An optional companion of `Source`, discovered with `src.(Lister)`.
  - `Documents` gains `FileInUse(ctx context.Context, v reading.FileVersion) (bool, error)`, true if a non-deleted document of **any** user has `File == v` (bytes are shared between users).
  - `Files` gains `Remove(v reading.FileVersion) error` (a missing file is not an error).
  - `Poller.ConfirmDeletions bool`, set by `cmd` from `poll --confirm-deletions`.
  - `Cycle`, after the cursor is stored and before pushing, when `src` is a `Lister`. Candidates are the user's non-deleted documents with `Source == src.Name()` (checked explicitly: `Documents(user)` returns every source) whose `UpstreamID` is not in `IDs()`. The guard applies the rule from Global Constraints to the candidates that are not read. When it trips without `ConfirmDeletions`: error `refusing to delete %d of %d unread %s documents; run poll --confirm-deletions if this is expected`, nothing deleted, read candidates included. Otherwise every candidate is soft-deleted. A failing `IDs()` is an error and deletes nothing. Pushes still run in both cases.
  - One soft-delete path, used by a `Deleted` change, a not-found retry and the full comparison. In one transaction: `PutDocument` with `Deleted`, `DropOutbound`, then `FileInUse` (queried after the `PutDocument`, so the document itself no longer counts), noting the file when it is no longer used. After the commit, `files.Remove`.
  - Restore: when a readable item's document is `Deleted` and `files.Open(d.File)` fails, the file is downloaded again before the transaction, and `File`/`FileSize` are replaced. A deleted document whose bytes are still there keeps its file.
- Produces (adapters): `sqlite.Store.FileInUse` (`SELECT EXISTS(… documents WHERE file = ? AND deleted = 0)`), `files.Store.Remove` (validates `v` like `Open`, ignores `fs.ErrNotExist`).

- [ ] **Step 1: Write the failing tests:**
  - `TestPoller_FullComparisonSoftDeletes`: a `Lister` fake with documents 1, 2, 3, of which 2 is queued; `IDs()` = 1, 3 → document 2 `Deleted`, entry dropped, state kept, file gone from `fakeFiles`; 1 and 3 untouched.
  - `TestPoller_FullComparisonRefusesMassDelete`: 40 unread documents, `IDs()` returns none → `Cycle` errors with "refusing", no document deleted, files kept, queued pushes of other documents still sent. Same with `ConfirmDeletions: true` → all 40 deleted, no error.
  - `TestPoller_FullComparisonReadNeverTrips`: 40 read documents and 5 unread ones; `IDs()` lists only the 5 unread → the 40 are deleted, no error.
  - `TestPoller_FullComparisonScopedToSource`: one user with 5 documents of a non-`Lister` source `readeck` and 3 of a `Lister` source `other`; `other`'s `IDs()` returns none and `ConfirmDeletions: true` → the 3 `other` documents deleted; the 5 `readeck` documents, their states and their files untouched.
  - `TestPoller_FullComparisonIDsFailure`: `IDs()` errors → error returned, nothing deleted.
  - `TestPoller_DeletedFileKeptWhileShared`: users A and B hold documents with the same file; A's is deleted → the file stays. Deleting B's too removes it.
  - `TestPoller_RestoredDocumentRedownloads`: a deleted document whose file was removed comes back readable → `File` downloaded again, `Deleted` false, `SyncService.File` serves it. A deleted document whose file is still stored comes back → no download.
  - `TestStore_FileInUse` (another user's live document counts, deleted documents do not), `TestFiles_RemoveMissingIsNotError`.
- [ ] **Step 2:** Run `mise run test` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `mise run lint && mise run test` → PASS. The existing Readeck poller tests pass unchanged: their fake is not a `Lister`.
- [ ] **Step 5:** Commit `feat(hub): full comparison for sources without deletion log; free the files of deleted documents`.

### Task 5: EPUB from a Miniflux entry (Readeck's rendering)

**Files:**
- Create: `internal/adapters/miniflux/epub/epub.go`, `internal/adapters/miniflux/epub/types.go` (copied from Readeck's `pkg/epub`), `internal/adapters/miniflux/xhtml.go`, `internal/adapters/miniflux/book.go`, `internal/adapters/miniflux/chapter.html.tmpl`, `internal/adapters/miniflux/stylesheet.css`, `internal/adapters/miniflux/xhtml_test.go`, `internal/adapters/miniflux/book_test.go`

**Interfaces:**
- Produces:
  - Package `epub` = Readeck's `pkg/epub` (from `~/Projects/codeberg.org/readeck/readeck`, the source used in slice 1's research) with one API change: `AddImage(id, name, mediaType string, r io.Reader) error` takes the media type instead of sniffing it with `mimetype`.
  - `stylesheet.css`: Readeck 0.23.6's compiled `epub.css`, taken from an EPUB it exports: `unzip -p article.epub OEBPS/Styles/stylesheet.css` on a bookmark of the dev stack, which pins 0.23.6.
  - `type entry struct` (the Miniflux JSON fields from Global Constraints, shared with the client in Task 7).
  - `type fetchImage func(ctx context.Context, url string) (data []byte, mediaType string, err error)`
  - `func toXHTML(html string, img func(src string) (local string, ok bool)) string`: a well-formed XHTML fragment wrapped in `<div>`.
  - `func buildEPUB(ctx context.Context, e entry, fetch fetchImage) ([]byte, error)`: one spine document `Text/entry.xhtml` (the `.xhtml` extension is a deliberate departure from Readeck's `.html`), `Styles/stylesheet.css`, images in `Images/img-<n>.<ext>`. OPF: title = entry title, creator = feed title, language = `language` or `und`, identifier `urn:reader-hub:miniflux:<first 32 hex of sha256(feed site_url + "\x00" + entry id)>`.

`toXHTML` algorithm (the token loop the tests cannot dictate):

```
decoder: xml.NewDecoder, Strict=false, Entity=xml.HTMLEntity; read with RawToken (no nesting checks)
stack := ["div"]; emit <div>
StartElement: skip prefixed names; lower-case name and attribute names; drop prefixed attrs,
  srcset, sizes, on* attrs.
  name in {iframe, video, audio, object, embed, source, track, script, style}: skip the whole subtree (depth counter)
  name == img: src → img(src); !ok → emit alt as text instead; ok → <img src=local alt=…/>
  emit; if name in xml.HTMLAutoClose → emit its end now, else push
EndElement: lower-case; not in stack (or void) → ignore; else emit ends down to and including it
CharData: emit; Comment/ProcInst/Directive: drop
syntax error or EOF: stop, emit ends for everything left on the stack
```

Chapter template (Readeck's `x-epub.templ` layout, in `html/template`, XHTML 1.1 doctype and the same `<head>`): `h1.title`, `ul.info` with feed title (`strong`), publication date as `2006-01-02`, `By`-free author list (no localised strings), a link to the entry URL showing its host, then `main.content` with the XHTML, then `<hr/>` and the entry URL. Readeck's QR code, notes and highlights are left out.

Images: each distinct `src`, in document order, is fetched once, within `maxImageBytesTotal = 5 << 20` per entry and `imagesTimeout = 60 * time.Second` for all of them (one context for the entry). A failed, refused, over-budget or non-image fetch drops the `<img>` and keeps its alt text. It never fails the build: a dead image must not keep an entry out forever. Enclosures are ignored (deferred).

- [ ] **Step 1: Write the failing tests:**
  - `TestXHTML_TagSoup`: for each of `<p>Hello&nbsp;world &eacute; <br> line<img src="a.png" alt=x>`, `<ul><li>one<li>two</ul><p>para<p>para2`, `<p>a <b>bold <i>both</b> after</i></p>`, `<input disabled> <a href="?a=1&b=2">x</a></br>`, `<svg xmlns:xlink="…"><use xlink:href="#a"/></svg><P CLASS=x>up</P>`, the output parses with a strict `xml.Decoder` to EOF without error. The first keeps the text `Hello world é` and an `<img` with `src`; the third keeps `after`.
  - `TestXHTML_DropsEmbedsAndScripts`: `<iframe src=…>fallback</iframe><video><source src=…>txt</video><script>x</script><img srcset="a 1x" src="b">` → none of `iframe`, `video`, `source`, `script`, `fallback`, `srcset` in the output; the `img` keeps `src`.
  - `TestBuildEPUB_Structure`: the first zip entry is `mimetype`, stored (not deflated), content `application/epub+zip`. `OEBPS/content.opf` has the title, the feed title as creator, `fr`, and exactly one `itemref`; `language: ""` gives `und`. The chapter parses as strict XML, contains the title in `h1`, the feed title, `2026-11-30`, the author, and a link to the entry URL. `OEBPS/Styles/stylesheet.css` equals the embedded file.
  - `TestBuildEPUB_Images`: content with `<img src="u1" alt="one">` twice, `<img src="bad" alt="two">` and `<img src="u2">`. The stub fetch returns PNG bytes for u1 and u2 and an error for `bad` → `Images/img-1.png` and `Images/img-2.png` only, both in the manifest with `image/png`; u1 is fetched once; the chapter has `src="../Images/img-1.png"` twice and the text `two`.
  - `TestBuildEPUB_ImageBudget`: 3 images of 2 MiB each → 2 embedded, the third dropped with its alt text.
- [ ] **Step 2:** Run `go test ./internal/adapters/miniflux/...` → FAIL.
- [ ] **Step 3:** Copy and adapt `pkg/epub`, add the stylesheet, implement `toXHTML`, the template and `buildEPUB`.
- [ ] **Step 4:** Run `mise run lint && mise run test` → PASS. `git diff main -- go.mod go.sum` is empty.
- [ ] **Step 5:** Commit `feat(miniflux): build an entry's EPUB with Readeck's rendering`.

### Task 6: Image fetching that cannot reach the local network

reader-hub runs on srv-1 next to unauthenticated local services; srv-1's Miniflux sets `FETCHER_ALLOW_PRIVATE_NETWORKS = 0` for this reason. Image URLs come from arbitrary feeds.

**Files:**
- Create: `internal/adapters/miniflux/images.go`, `internal/adapters/miniflux/images_test.go`

**Interfaces:**
- Produces: `func newImageFetcher(timeout time.Duration, apiURL, publicURL string) fetchImage`. `apiURL` is the configured Miniflux `url`, and its `host:port` is the one allowed local address. `publicURL` is the optional `public_url` (empty = none). The rewrite, exactly: let `pub = strings.TrimSuffix(publicURL, "/")` and `api = strings.TrimSuffix(apiURL, "/")` (one slash trimmed each). An image URL equal to `pub` or starting with `pub + "/"` becomes `api + strings.TrimPrefix(u, pub)`, which keeps the rest's path and query and joins them with exactly one `/`. On srv-1, `https://reader.augendre.info/proxy/x?y` becomes `http://localhost:8001/proxy/x?y`. The allowed `host:port` is derived from `apiURL`: `u.Host` when it carries a port, else `net.JoinHostPort(u.Hostname(), "80"|"443")` from the scheme, because the transport's `addr` always carries a port.
  - Its own `http.Client`, with `Transport.Proxy = nil`. `Transport.DialContext` dials `addr == allowed` with a plain `net.Dialer`. Every other address goes through a `net.Dialer{Control: …}` whose `Control` parses the IP actually being dialled and refuses it when it is loopback, private, in `100.64.0.0/10` (CGNAT, Tailscale), link-local, unspecified or multicast. Checking at dial time covers redirects and DNS rebinding with no resolve-then-dial step.
  - Only `http`/`https` URLs. The body is read through `io.LimitReader(maxImageBytes+1)` with `maxImageBytes = 2 << 20`, so a larger image is an error. The media type comes from `http.DetectContentType` and is kept only if it is `image/jpeg`, `image/png`, `image/gif` or `image/webp`.

- [ ] **Step 1: Write the failing tests** (`httptest` servers listen on 127.0.0.1):
  - `TestFetchImage_AllowsMinifluxHost`: a PNG served by the server at `apiURL` → bytes and `image/png`.
  - `TestFetchImage_PublicURLRewritten`: `apiURL` = the server's URL with no trailing slash (as on srv-1), `publicURL = "https://reader.example/"`; fetching `https://reader.example/proxy/abc?s=1` requests exactly `/proxy/abc?s=1` from that server. `https://reader.examplex/a` is not rewritten (and is refused or fails, never reaching the server).
  - `TestAllowedHostPort`: `http://localhost` → `localhost:80`, `https://h` → `h:443`, `http://h:8001/` → `h:8001`.
  - `TestFetchImage_RefusesLocalAddresses`: the same server with another `apiURL` → error. `http://127.0.0.1:1/x`, `http://[::1]:1/x`, `http://10.0.0.1/x`, `http://100.100.1.1/x` → error from `Control`, before any connection.
  - `TestFetchImage_RefusesRedirectToLocal`: the allowed server redirects to another local server → error.
  - `TestFetchImage_SizeAndType`: 3 MiB → error, an HTML body → error, `ftp://…` → error.
- [ ] **Step 2:** Run `go test ./internal/adapters/miniflux/ -run TestFetchImage` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `mise run lint && mise run test` → PASS.
- [ ] **Step 5:** Commit `feat(miniflux): fetch entry images without reaching the local network`.

### Task 7: Miniflux translator and client

**Files:**
- Create: `internal/adapters/miniflux/translate.go`, `internal/adapters/miniflux/translate_test.go`, `internal/adapters/miniflux/client.go`, `internal/adapters/miniflux/client_test.go`

**Interfaces:**
- Consumes: `hub.Source`, `hub.Lister`, `hub.Item`, `hub.Change`, `hub.ErrNotFound`, `upstream.Translator`; `entry`, `buildEPUB` (Task 5); `newImageFetcher` (Task 6).
- Produces:
  - `type Translator struct{}`. Raw = the status string itself (`"read"` / `"unread"`); any other value yields no gesture. `Gesture(prev, cur)`: `cur == "read" && prev != "read"` → `Read` (first sight included); `cur == "unread" && prev == "read"` → `Unread`; otherwise none. `Target`: `Read` → `"read"`, else `"unread"`.
  - `func New(baseURL, publicURL, token string, hc *http.Client) *Client` (nil `hc` = `http.DefaultClient`). It embeds `Translator` and builds its image fetcher with `newImageFetcher(hc.Timeout or 30 s, baseURL, publicURL)`. `Name()` = `"miniflux"`.
  - `Changes(ctx, since)`: zero `since` → `status=unread`; otherwise `changed_after=<since.Unix()>` (floor), all statuses. Always `order=id&direction=asc&limit=pageSize` (`var pageSize = 250`, a var for tests), plus `after_entry_id=<last ID of the previous page>` from the second page on, until a page is short. Keyset on the unique ID cannot skip an entry inside the window, whatever the ties on `changed_at`. `Change{ID, Time: start}`, never `Deleted`, where `start` is the HTTP `Date` header of the first page's response, floored to the second (Miniflux's own clock, like `changed_at`; controller ruling after review: `start` rather than `min(changed_at, start)`, so idle cycles stop re-fetching the last 5 s before the newest `changed_at` and the first import does not miss entries read between its newest unread `changed_at` and `start`). A missing or invalid `Date` header is an error. The cursor therefore never passes the moment the listing began. An entry on an already-read page that changes during the listing has `changed_at` after `start`, so the next cycle's window (cursor minus the 5 s overlap) still contains it.
  - `Item(ctx, id)`: `GET /v1/entries/{id}`, 404 → `hub.ErrNotFound`. Mapping from Global Constraints, `Readable` always true, `Raw` = status.
  - `File(ctx, id)`: fetches the entry, `buildEPUB`, returns the bytes as an `io.ReadCloser`.
  - `Push(ctx, id, _, target)`: `PUT /v1/entries` `{"entry_ids":[<id as int64>],"status":"<target>"}`. Any non-2xx is an error.
  - `IDs(ctx)`: one `GET /v1/entries/ids?limit=10000`; `total != len(entry_ids)` → error `miniflux holds %d entries, more than one page of %d`. This makes the full comparison fail, which is safe, instead of deleting what it could not list.
  - Compile-time assertions: `var _ hub.Source = (*Client)(nil)`, `var _ hub.Lister = (*Client)(nil)`.

- [ ] **Step 1: Write the failing tests:**
  - `TestTranslator_Gestures` (table): `""→unread` none, `""→read` Read, `unread→read` Read, `read→unread` Unread, `read→read` none, `unread→removed` none.
  - `TestTranslator_Target`: Read → `read`, Reading 0.5 → `unread`, Unread → `unread`.
  - `TestClient_ChangesFirstImportUnreadOnly`: query has `status=unread`, `order=id`, `direction=asc`, no `changed_after`, header `X-Auth-Token`.
  - `TestClient_ChangesSincePaginates`: `since` = 2026-11-30T10:00:05.9Z → `changed_after=1796032805`. With `pageSize = 2` and 5 entries, the requests carry no `after_entry_id`, then the 2nd ID, then the 4th → 5 changes with their `changed_at`. The first page's `Date` header is 10:00:30Z and the last entry's `changed_at` is 10:00:40Z (changed during the listing) → that change's `Time` is 10:00:30Z.
  - `TestClient_ChangesKeysetNoSkip`: 7 entries share one `changed_at` (a bulk mark-read), and the fake honours `after_entry_id` and `limit` like Miniflux does → with `pageSize = 3`, all 7 IDs are returned exactly once.
  - `TestClient_ItemMapping`: every field of Global Constraints, including no author → `Authors` empty.
  - `TestClient_ItemNotFound`: 404 → `errors.Is(err, hub.ErrNotFound)`.
  - `TestClient_PushSendsStatus`: body exactly `{"entry_ids":[42],"status":"read"}`, 204 → nil; 500 → error.
  - `TestClient_IDs`: one request with `limit=10000` → all IDs. An answer with `total: 3` and two IDs → error.
  - `TestClient_FileIsEPUB`: the client is built with `publicURL = "https://reader.example/"`, and an entry's image is `https://reader.example/proxy/x`, served by the same fake as `/proxy/x` → a zip whose chapter references `../Images/img-1.png`.
- [ ] **Step 2:** Run `go test ./internal/adapters/miniflux/` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `mise run lint && mise run test` → PASS.
- [ ] **Step 5:** Commit `feat(miniflux): client and gesture translation`.

### Task 8: Wiring and end-to-end tests with a fake Miniflux

**Files:**
- Modify: `cmd/reader-hub/main.go`, `cmd/reader-hub/e2e_test.go`
- Create: `cmd/reader-hub/fakeminiflux_test.go`

**Interfaces:**
- Consumes: everything above.
- Produces:
  - `app.pollOnce(ctx, hc)` runs, for each user, one `Cycle` per configured source: Readeck first, then Miniflux, each with its own token file. Errors are joined, and one source failing does not skip the other.
  - `poll` parses `--confirm-deletions` and sets `a.poller.ConfirmDeletions`. Update `usage` accordingly.
  - `miniflux.New(u.Miniflux.URL, u.Miniflux.PublicURL, token, hc)`.
  - The HTTP timeout constant becomes source-neutral (`sourceTimeout`).
- Test harness: a **fake Miniflux** in `httptest`, with entries in memory and a controllable clock (each change bumps `changed_at` by one second). It has `markAllRead()`, which gives every changed entry the **same** `changed_at` like Miniflux's bulk update. It serves the four routes of Global Constraints with their real semantics: strict `changed_after`, `status` filter, `order=id` ascending with `after_entry_id` and `limit` on `/v1/entries`, and a single page (ID descending, `total`) on `/v1/entries/ids`. It sets the `Date` header from its own clock (net/http would otherwise write the real time, which would cap every change's time). It checks `X-Auth-Token`, records every `PUT /v1/entries` body (204 even for unknown IDs), can answer 500 on demand, hard-deletes entries (`purge(ids…)`), and serves PNG images under `/proxy/`. Content image URLs use a public base (`https://reader.example/proxy/…`) that the config maps through `public_url`. `newEnv` adds `miniflux` (with `public_url`) to the user, and two libraries next to the existing `unread` one: `flux` (`["miniflux"]`, `not_read`, added desc, `max_count: 3`) and `tech` (`["readeck","miniflux"]`, labels `["tech"]`, `not_read`). The existing Readeck scenarios must pass unchanged. `docID` gains a source parameter.

- [ ] **Step 1: Write the scenarios** (one function each):
  1. `TestE2E_MinifluxToDevice`: an unread entry in category `news` with one image under the public base and one image on another local server → poll → listed in `flux` with feed title as `site`. Its file is a valid EPUB: one `itemref`, the proxied image embedded, the other dropped with its alt text kept.
  2. `TestE2E_MinifluxFirstImportSkipsRead`: before the first poll, entries 1 (unread) and 2 (read) → only 1 becomes a document. Then 2 is starred (changed) → poll → document 2, `read`, in no `not_read` library.
  3. `TestE2E_ReadOnDeviceMarksMinifluxRead`: the device marks read → poll → one PUT `{"entry_ids":[id],"status":"read"}` → the entry leaves `flux`. A later poll after the fake bumps `changed_at` → no new PUT (echo).
  4. `TestE2E_ReadingNotPushedToMiniflux`: device position 0.5 → poll → no PUT, the state stays `reading` at 0.5.
  5. `TestE2E_MinifluxWebReadAndUnread`: read on the fake (web opening) → poll → gone from `flux`. Unread on the fake → poll → back with a new cycle, `unread` at the start, no PUT.
  6. `TestE2E_FluxMaxCount`: entries A–C unread → `flux` = C, B, A. The device reads A to 0.3, then entries D and E arrive → `flux` = E, D, C, A (A has rank 3). The device marks A read → `flux` = E, D, C.
  7. `TestE2E_MinifluxPurge`: an entry read on the device, then purged → poll → absent, `GET /api/v1/files/<its version>` → 404, the file is gone from `<state_dir>/files`, and a later device update for it is accepted. Then 15 of 20 unread entries are purged → `pollFails`, all still listed. With the `--confirm-deletions` path (`a.poller.ConfirmDeletions = true`) → removed.
  8. `TestE2E_TwoSourcesOneLibrary`: a Readeck bookmark labelled `tech` and a Miniflux entry in category `tech` → both in `tech`. The device marks both read → one poll → the fake Readeck got one PATCH for the bookmark only, the fake Miniflux one PUT for the entry only, and nothing is left queued.
  9. `TestE2E_MinifluxDownDoesNotBlockReadeck`: the fake Miniflux answers 500 to every route → poll returns an error, yet a new Readeck bookmark still reaches the manifest.
  10. `TestE2E_BulkMarkReadOnTheWeb`: 5 unread entries are imported, then `markAllRead()` gives them one shared `changed_at` → poll → all 5 are `read` and absent from `flux`, and no PUT is sent. They fit in one page; pagination across ties is Task 7's `TestClient_ChangesKeysetNoSkip`. The fake does not clamp `limit`.
- [ ] **Step 2:** Run `mise run test` → the scenarios fail until the wiring exists. Then fix any real bug they reveal in its own commit (`fix: …`), never by weakening a scenario.
- [ ] **Step 3:** `mise run lint && mise run test` → PASS, each scenario under a second (no sleeps).
- [ ] **Step 4:** Commit `feat: poll Miniflux; end-to-end scenarios with a fake Miniflux`.

### Task 9: Miniflux in the local stack

**Files:**
- Modify: `dev/stack/up.sh`, `dev/stack/down.sh` (only if the PostgreSQL container needs it), `dev/stack/stack.py`, `dev/stack/README.md`, `CLAUDE.md` (the stack line mentions Miniflux and Docker; "Design" also points at this plan)
- Create: `dev/stack/feed.xml.tmpl`

**Interfaces:**
- Produces: `run/env` gains `MINIFLUX_URL`, `MINIFLUX_USER`, `MINIFLUX_PASSWORD`, `MINIFLUX_TOKEN`, `POSTGRES_PID`, `MINIFLUX_PID`. New `stack.py` commands: `miniflux key <url> <user> <password>` (prints a new API key: `POST /v1/api-keys` with Basic auth), `miniflux entries` (id, status, title), `miniflux read <id>`, `miniflux unread <id>`, `miniflux flush` (`PUT /v1/flush-history`: purges read entries), `miniflux refresh` (`PUT /v1/feeds/refresh`).

- [ ] **Step 1: The Miniflux block** in `up.sh`, after Readeck, on the model of the Readeck block:
  - PostgreSQL: `docker run --rm --name reader-hub-dev-pg-<port> --label "stack=$here/" -p 127.0.0.1:<port>:5432 --tmpfs /var/lib/postgresql/data -e POSTGRES_PASSWORD=<secret> postgres:18-alpine`, started with `start` (attached: `docker run` forwards SIGTERM, and `--rm` removes the container). The label puts `$here/` in its command line, so `down.sh`'s `ours` check recognises it. Wait with `pg_isready` through `docker exec`.
  - Miniflux: pinned `MINIFLUX_VERSION=2.3.5`, binary `miniflux-linux-amd64` from `github.com/miniflux/v2/releases`, SHA-256 at the top of `up.sh` (from the release's checksum file if it has one; otherwise compute it once and note its source in the comment). Downloaded into `.cache/` like Readeck. Environment: `DATABASE_URL`, `RUN_MIGRATIONS=1`, `CREATE_ADMIN=1`, `ADMIN_USERNAME=dev`, `ADMIN_PASSWORD=<secret>`, `LISTEN_ADDR=127.0.0.1:<port>`, `BASE_URL=http://localhost:<port>/`, `FETCHER_ALLOW_PRIVATE_NETWORKS=1`, `MEDIA_PROXY_MODE=all`. reader-hub reaches Miniflux at `http://127.0.0.1:<port>`, so proxy URLs under `BASE_URL` reproduce srv-1's mismatch: without `public_url` the dialer would refuse them. Wait on `/healthcheck`.
  - Seed: an API key, a category `tech` (`POST /v1/categories`), and a feed (`POST /v1/feeds`, `category_id`) at `$ARTICLES_URL/feed.xml`. `up.sh` renders `feed.xml.tmpl` into the articles server's directory: the articles server then serves a copy of `articles/` plus `feed.xml` from `run/www/`, so `articles/` stays untouched. The feed has one item per article, with the article body inline and `sky.png` referenced by absolute URL. Wait until `miniflux entries` lists as many entries as there are articles.
  - reader-hub config: `miniflux` for user `dev` (`url` = `http://127.0.0.1:<port>`, `public_url` = `http://localhost:<port>/`), library `flux` (`["miniflux"]`, `not_read`, added desc, `max_count: 2`). The final check expects `hub count` = articles (Readeck) + 2.
- [ ] **Step 2:** README: Miniflux in "What `up.sh` starts", the new `run/env` keys, the `stack.py miniflux …` commands, and "needs `docker`".
- [ ] **Step 3: Manual integration run** (record the outcome in the PR description): `dev/stack/up.sh` succeeds. `hub count` = articles + 2. A Flux EPUB downloaded from reader-hub opens in KOReader (or passes `epubcheck` if installed) and shows `sky.png`. `stack.py miniflux read <id>` → within a poll, the document leaves `flux` and the third entry takes its place. A device `MarkRead` via `curl` on `/api/v1/sync` → `stack.py miniflux entries` shows it `read`. `stack.py miniflux flush` → the purged documents' files return 404. `dev/stack/down.sh` leaves no container (`docker ps --filter label=stack`) and no process.
- [ ] **Step 4:** Commit `feat(dev): Miniflux and PostgreSQL in the local stack`.

### Task 10: Deployment on srv-1 (repository `Crocmagnon/nixos-config`)

**Files** (in nixos-config, new branch, worktree via `git wt-add`):
- Modify: `hosts/srv-1/services/reader-hub.nix`, `hosts/srv-1/age/agenix-rules.nix` (add `reader-hub-miniflux-gaugendre.age`), `flake.lock` (bump the `reader-hub` input after this branch is merged)
- Create: `hosts/srv-1/age/reader-hub-miniflux-gaugendre.age`. The controller creates it from `~/.config/miniflux/token`, Gabriel's Miniflux API key, which has full access (Miniflux has no read-only keys): `agenix -e` with the token piped in, never printed or logged.

- [ ] **Step 1: Before deploying, on srv-1** (report the numbers to Gabriel):
  - `sudo sqlite3 /var/lib/private/reader-hub/reader-hub.db 'SELECT version FROM schema_version'` → `1`. Then stop `reader-hub-poll.timer`, wait for `reader-hub-poll.service` to be inactive, stop `reader-hub.service`, take a copy with `sudo sqlite3 /var/lib/private/reader-hub/reader-hub.db ".backup /var/lib/private/reader-hub/reader-hub.db.slice1"`, and start both again.
  - Sizes, token read from the file and never echoed: the unread `total` from `/v1/entries?status=unread&limit=1` (the first import; above 1000, ask Gabriel first), and the `total` from `/v1/entries/ids?limit=1` (every status: `IDs()` fails above 10000; above about 8000, ask Gabriel first).
- [ ] **Step 2: `reader-hub.nix`.** The user gains `miniflux = { url = "http://localhost:8001"; public_url = "https://reader.augendre.info/"; token_file = "miniflux-gaugendre"; };` (`public_url` = Miniflux's `BASE_URL`, so proxied images are fetched from localhost). Libraries gain `{ id = "flux"; name = "Flux"; sources = [ "miniflux" ]; status = "not_read"; sort = [ { field = "added"; desc = true; } ]; max_count = 50; }`. `reader-hub-poll`: `LoadCredential` becomes a list with `miniflux-gaugendre:${config.age.secrets."reader-hub-miniflux-gaugendre".path}`, and `after` gains `miniflux.service`. The French header comment changes from "tranche Readeck seule" to Readeck and Miniflux, and documents two procedures:
  - **Confirming a refused mass deletion:** `systemctl stop reader-hub-poll.timer`; wait until `systemctl is-active reader-hub-poll.service` is no longer `active`/`activating`; run the `systemd-run` line of `device-add` with `reader-hub poll --confirm-deletions` and both `LoadCredential`s; then `systemctl start reader-hub-poll.timer`.
  - **Rollback**, below.
- [ ] **Step 3:** `nix flake check` and the repository's srv-1 dry build → succeed.
- [ ] **Step 4:** Draft PR in nixos-config. Once Gabriel merges it, deploy with `mise run srv-1`.
- [ ] **Step 5: Verify on srv-1:** `schema_version` = 2; the first poll finishes and later polls succeed (healthchecks green). A sync returns `flux` with at most 50 documents, plus any being read, newest first, and the Readeck library unchanged. A Flux EPUB with images shows them. Opening an entry in Miniflux's web UI → after one poll it leaves `flux`. Marking a Flux document read from a device → Miniflux shows it read. Run `du -sh /var/lib/private/reader-hub/files` after the first import and a week later, and report both to Gabriel (Risks: Miniflux volume).
- [ ] **Rollback (written into the module's comment and the PR):** revert the nixos-config commit as a whole, so the slice-1 binary and its config return together: the slice-1 binary rejects the new config fields (`miniflux`, `max_count`, `public_url`). Before deploying the revert, stop the timer and both units, then restore `reader-hub.db.slice1` over `reader-hub.db` (removing `-wal`/`-shm`). Restoring it discards the device progress recorded since the deploy, Readeck documents included. A slice-1 binary on the v2 database would refuse nothing, but it would push queued Miniflux documents to Readeck: its poller does not route by source. If the copy is too old to restore, delete the Miniflux outbox rows instead: `DELETE FROM outbound WHERE doc_id IN (SELECT id FROM documents WHERE source = 'miniflux')`.
