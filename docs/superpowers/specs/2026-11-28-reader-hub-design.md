# reader-hub: server design

## Intent

Gabriel reads books and articles on two e-readers: a Kobo Libra H2O running KOReader and an
Xteink X4 Pro running CrossPoint. Today each device talks to several services, each through its
own plugin or protocol: calibre-web over OPDS, a KOSync server (crosspoint-sync), Readeck through
`readeck.koplugin`, and Miniflux through another plugin. Each of these protocols carries only part
of the picture: OPDS is a catalogue with no reading state, and KOSync carries only a position. The
devices also block the screen on Wi-Fi for every online action.

The long-term goal is a coherent reading system: one server that the e-readers talk to, and on each
device a client designed for it, offline-first, syncing in the background, with several filterable
libraries. It is three projects, built in this order:

1. **reader-hub (this document)**: the server and the device sync protocol.
2. A Kobo client: KOReader's reading engine with a new shell and non-blocking sync (later design).
3. An X4 Pro client: a CrossPoint fork with the same shell (later design). Upstream CrossPoint
   closed new network connectors (`SCOPE.md`), so this will be a maintained fork.

reader-hub is the single entry point for both clients. In its first stage it is an API server that
merges three existing services and relies on each for what it does well:

- **BookOrbit** stores and manages books (metadata, covers, web UI). It replaces calibre-web.
- **Readeck** saves and extracts web articles.
- **Miniflux** follows RSS feeds.

Later (stage B), reader-hub grows its own web UI and gradually replaces the screens of these three
services. The design must not block that.

## Goals (first version)

- One API through which an e-reader gets everything it reads: books, Readeck articles and Miniflux
  entries, as files plus metadata.
- **Libraries**: named, saved views that merge one or more sources with filters, a sort order and an
  optional maximum count. The device holds exactly what each library contains, and nothing else.
- **Reading state** per document, uniform across sources: status (unread / reading / read) and
  position. Synced between devices and replicated to the source.
- Offline-first clients: devices sync when they can, with changes made offline carried in their own
  queue; the protocol never needs a device to be online to read or change state.
- Robust to source outages: devices are served from reader-hub's own copy, and changes bound for a
  source wait in a queue until the source accepts them.
- Multi-user from the start, even though there is one user today.

## Non-goals (first version)

- **No compatibility with stock KOReader or CrossPoint** (no OPDS, no KOSync). reader-hub serves only
  its own clients. *(Gabriel's decision: an earlier draft had compatibility endpoints as a bridge;
  two reviews showed they cost more than the rest of the reconciliation put together.)* See
  "Transition" for what this means until the clients exist.
- No web UI. Libraries are declared in configuration (see below). A small web page for managing
  libraries, behind OIDC, is expected soon after (stage C), then the stage B web UI.
- No highlights, notes, bookmarks or reading statistics. They can be added later without changing
  the rest. crosspoint-sync is retired when the devices move to reader-hub, and its statistics stop
  until reader-hub has its own (Gabriel's decision).
- No library editing from the devices.
- No adding or editing books, articles or feeds through reader-hub, except importing
  Adobe-protected books into BookOrbit (`2026-12-01-adobe-import-design.md`): the rest stays in
  BookOrbit, Readeck and Miniflux.
- No "finished at 98 %" threshold: the clients send "finished" explicitly.

## Anti-goals

- The device must never block on the network for an action the user did not explicitly ask to be
  blocking. Nothing in the protocol may require a round-trip to complete a local action.
- A source being down, or answering empty or partial results, must never make reader-hub unusable,
  lose a change, or wipe documents and their reading state.
- Behaviour must not depend on the source. Finishing a book and finishing an article do the same
  thing; what happens next is decided by library definitions only.
- A position must never be applied where it could land in the wrong chapter.
- The document open on a device must never be deleted from under the reader.
- One user's data or upstream credentials must never be visible to another user.

## Constraints

- Deployed on srv-1 (NixOS) through `Crocmagnon/nixos-config`, like the other services: a NixOS
  module, secrets through agenix, state backed up by restic, failures reported to healthchecks.
- Go, following the Go layout rules (`cmd/`, `internal/domain/`, `internal/adapters/`, ports
  declared by the domain, strongly typed domain types).
- **License: AGPL-3.0** (Gabriel's decision). It lets reader-hub reuse Readeck's code (AGPL-3.0-only),
  and the later Kobo client reuse KOReader's (AGPL-3.0).
- SQLite through **`modernc.org/sqlite`** (pure Go, no cgo): plain cross-compilation and static
  binaries. Slower than the C driver, which does not matter at this scale.
- Identity: Authelia (OIDC) is the identity provider for every web login on srv-1. reader-hub's
  user records keep a slot for the OIDC subject so that the stage C web UI can use it.
- The two clients use different rendering engines (KOReader's crengine, CrossPoint's own). The
  position format must be one both can produce and apply themselves (see "Positions").

## Approaches considered

### Overall shape

- **Hub in front of the existing services (picked for now).** A new API server; BookOrbit,
  Readeck and Miniflux keep their own UIs and stay maintained by others. Least to build, and the
  effort goes where it is missing: sync and the device clients.
- **One app with its own UI for everything (stage B, later).** Uniform down to the web, but it means
  redoing the screens of three services. Reached gradually from the hub.
- **Fork Readeck and add books.** One tool, solid base, but a fork to maintain. Rejected.

### Books store

- calibre-web's library read directly: least work, but calibre-web's UI is the reason to move.
- reader-hub managing books itself: too much to rebuild now.
- **BookOrbit as the books store (picked).** It has scoped API keys (read or read-write, per
  library), an OpenAPI reference, a NixOS module in nixpkgs, and a better UI. It is in
  nixos-unstable only (3.9.0, with its module), not in nixos-26.05: nixos-config takes it from its
  `nixpkgs-unstable` input. Its API was read in the source at v3.9.0 and compared with v3.10.0 (see
  "BookOrbit").

### Server architecture

- **A. Local mirror plus outbound queue (picked).** reader-hub copies the sources' catalogues into
  its own database, caches files, serves devices from there, and sends state changes back to
  sources through a queue with retries. Fast, filters computed locally, devices served during
  source outages. Cost: keeping the mirror consistent.
- **B. Live relay.** Every device request forwarded to the sources. Shorter to write, but merging
  and filtering several sources is slow, file bytes change (Readeck rebuilds its EPUB on every
  download), and one source down blocks everything. Rejected.
- **C. Events only.** React to source webhooks. Not every source has them and a lost event is a
  missed change. Kept as a later optimisation of A, not a base.

### Where libraries are managed

- **Configuration file (picked for now)**, declared in nixos-config. No UI to build.
- From the devices: built twice, and probably not a good experience. Deferred until a need shows.
- Small web page (stage C): expected soon after.

### What a device keeps offline

- **Everything each library contains (picked).** The library definition is the only knob.
- Per-library download rules, or download on demand: extra rules with no need yet. Rejected.

### Compatibility with stock clients

- OPDS and KOSync endpoints as a bridge until the clients exist: rejected after review (see
  Non-goals). Stock KOReader applies only an xpointer and reopens a book at its start when given an
  invalid one, KOSync carries no "finished", no client time and no base revision, and both stock
  clients compute percentages differently. Each needed its own workaround.

## Design

### Concepts

- **User**: owns devices, libraries, reading state and upstream credentials. Declared in
  configuration (name, optional OIDC subject for later). Every row in the database belongs to one
  user.
- **Source connection**: one user's access to one source (BookOrbit API key, Readeck token,
  Miniflux token). In the first version, credentials come from files referenced by the
  configuration (agenix secrets), not from the database.
- **Document**: one book, one Readeck bookmark or one Miniflux entry, as seen by one user.
  reader-hub gives it a stable ID and keeps its source reference (source + upstream ID), its
  metadata (title, authors, tags or labels, series, language, date added, source-specific fields
  such as Miniflux feed and category), a cover, its current file, and its file versions.
- **Library**: a per-user saved view with a stable ID. A list of sources, filters, a sort order, and
  an optional maximum number of documents.
- **Reading state**: one per document (a document already belongs to one user): a reading cycle
  number, a status (unread, reading, read) and a position. The position has a server revision and
  records its last write (writer: a device, a source, later a web session; and the write's ID).
- **Device**: a user's e-reader, with its own token and client type.
- **IDs are deterministic** where they can be: a document's ID derives from (user, source, upstream
  ID), so it survives a rebuild of the database. *(Raised in review.)*

### Files, versions and document identity

- A document has exactly one current file: **EPUB only** in the first version, the one format both
  clients read well (CrossPoint does not render PDF). A book with an EPUB among several formats uses
  the EPUB, provided it is the book's primary file in BookOrbit (see "BookOrbit"); a book without one
  (today's 8 PDFs) is not a document. *(Designer's call.)*
- reader-hub keeps the file of the current version; a fetched file whose content signature equals
  the current version's is discarded (see below), so the stored bytes, and their sha256, do not churn
  with every download. Sources:
  - Books: the EPUB BookOrbit serves, fetched again when BookOrbit reports a change.
  - Readeck: `GET /api/bookmarks/{id}/article.epub`, fetched again when Readeck reports a change that
    is not reader-hub's own echo. Readeck cannot re-extract an article (it has to be deleted and
    saved again, which makes a new bookmark), and its EPUB does not carry the labels, so in practice
    an article's file rarely changes. (Verified: Readeck's converter writes only the title, the site
    name as creator and the language into the OPF, `internal/bookmarks/converter/epub.go:65-67`. The
    labels KOReader shows today come from `readeck.koplugin`, which copies the API's `labels` into
    KOReader's own metadata for the file, `readeck/storage/metadata.lua`. reader-hub's clients will
    do the same from the manifest.) The article's XHTML, however, does carry the title, description,
    authors, date, reading time and highlights made in Readeck (`x-epub.templ`), so those changes do
    make a new version; positions survive it (see "Across versions"). The XHTML also embeds the
    bookmark's own ID (in the site icon's file name), so the same page saved again never has the
    same signature. A bookmark is a document only once `loaded` **and** `has_article` (extraction can
    finish in error, and photos and videos have no article). *(Raised in review.)*
  - Miniflux has no EPUB export: reader-hub builds the EPUB from the entry's content once, **with
    Readeck's EPUB rendering**, so articles from both sources look the same (Gabriel likes Readeck's
    rendering). Readeck's `pkg/epub` (about 250 lines) and its article converter
    (`internal/bookmarks/converter/epub.go`, with `epub.css`) are **copied** and adapted, with their
    license notice, rather than importing the whole Readeck module and its dependency graph.
- **A fetched file becomes a new version only if its content changed**: its **content signature**,
  the ordered list of the spine's documents with the hash of each, differs from the current
  version's. Versions are identified by the sha256 of the file. Metadata changes travel in the
  manifest, not in the file: a tag added to a hundred books in BookOrbit must not make the devices
  download a hundred files. *(Gabriel's decision, after review.)* Readeck bumps its `updated` time on
  every write, including the progress reader-hub pushes, and rebuilds its EPUB with the current
  time; the signature rule is what keeps that from creating versions.
- **Retention**: reader-hub keeps the bytes of the current version and the signatures (a few hashes,
  not the bytes) of every older version, to translate positions. *(Simplified after review.)*
- What changes in practice (verified in BookOrbit's `file-write/formats/epub`): BookOrbit rewrites the
  OPF, replaces the cover image, and may patch the image reference in an existing cover document. It
  does not add spine items. A metadata edit therefore produces no new version, or at worst one that
  changes the cover page only.

### Positions

- **The format is ours, and both clients produce and apply it themselves.** A position is: a
  **format version** (the definition will only be validated on CrossPoint later), the file version,
  the **spine index**, and the **fraction of that spine document's text** before the position (0 to
  1). *(Designer's call, replacing an earlier server-side conversion between
  xpointers and character offsets: with no stock clients to serve, there is nothing to convert.)*
  - Each engine computes the fraction on its own text, following the normative definition below;
    residual differences between engines stay within a few lines, never a chapter. The test EPUBs fix
    the tolerance. For articles, which are a single spine document, it
    is the fraction of the article.
  - **Normative definition, prototyped first** *(raised in review)*: what counts as text (whitespace
    collapsed, hidden elements skipped, one separator per block, counted in Unicode code points) is
    written down, with test EPUBs and their expected fractions, and checked on both engines before
    the format is frozen. It is not native to crengine, which exposes neither a text offset inside a
    fragment nor the reverse: the Kobo client produces it from the length of the text between the
    fragment's start and the position (`getTextFromXPointers`) and applies it by bisection over page
    xpointers. CrossPoint already keeps a per-page text offset in code points. A stage B web reader
    must reproduce the same definition.
  - Positions compare as (spine index, fraction), which gives "furthest" a real meaning, unlike
    page-based percentages that depend on fonts and screen.
  - The overall percentage shown to the user and pushed to sources is derived from it with the
    spine documents' text lengths, which reader-hub computes once per version.
- **Exact native locator, as a cache.** Next to the position, reader-hub keeps the last native
  locator a client sent (an xpointer from the Kobo client, CrossPoint's own position from the X4 Pro
  client), with its client type and version. It is served back to a client of the same type holding
  the same version as long as the position has not moved since, so Kobo to Kobo resumes on the exact
  word. It is a cache, never reconciled.
- **Across versions.** A position names a spine document. In another version, that document is found
  again by its hash; failing that, by the same href or index when the spine has the same structure
  (an article whose highlights changed, a book whose chapter was corrected); the fraction carries
  over unchanged. Only when neither works does the position fall back to the overall percentage.
  *(Raised in review.)*
- **Approximate positions.** Three paths can only produce a position from a percentage: that
  fallback across versions, the import, and progress coming from a source. Such a position is
  **marked approximate**, and the anti-goal "never the wrong chapter" is relaxed for it: a client
  applies it as a best effort and may show that the position is approximate.
- *(Designer's call, slice 3, replacing positions in both versions in the manifest:)* the manifest
  gives the position **in the current version only**, and the server translates the other way: a
  device update whose position names an older version is translated into the current one on
  arrival (by the rules above), and when a new version is adopted the stored state is translated
  into it without a new revision. **A client applies a manifest position only to the file version
  it names**: while it still holds an older version (the document is open, or the new file is not
  downloaded yet), it keeps its own position and sends it as usual. Applying a position to another
  version could land in the wrong chapter. A device never replaces the file of the document open on
  screen: the switch happens once it is closed, and the client then applies the manifest's position.
  Giving positions in the held version too is deferred until a client needs it.

### Reading state and reconciliation

- Status and position are separate fields, reconciled field by field. *(Designer's call: a device
  reporting "read" must not be undone by another device's older position.)*
- **Reading cycles** *(raised in review)*: marking a document unread starts a new cycle (the cycle
  number is incremented, the status set to unread and the position reset to the start, in one
  write). Updates carry the cycle they were made in, and updates from an earlier cycle are ignored.
  An offline device's old 60 % cannot undo a fresh "unread" made elsewhere.
  - **The server numbers cycles; the device names them.** A device cannot know the next number, so
    its "unread" carries a token the device generates, and later updates refer to their cycle by
    that token until the device has learned the number. The server keeps the token → cycle mapping,
    so updates made after the "unread" are recognised even when the answer to the sync that carried
    it was lost. *(Raised in review.)*
  - A device adopts a new cycle when it applies a manifest whose cycle is newer than its own, which
    also resets its local position.
  - An "unread" whose base cycle is already outdated (another device already started a new cycle) is
    absorbed into that cycle instead of opening another one, so two concurrent "unread" make one
    cycle and neither device's new reading is discarded.
  - Within one device's queue, updates are applied in order, and only the last one per field counts
    **within a cycle**: an "unread" followed by "read" keeps both, in order.
- **"Reading"** is not sent by anyone: it follows from the first position past the start on an
  unread document.
- **Finished** means the device reached the end of the document, or the user marked it finished. The
  device sends that status change explicitly.
- **Status** needs no revision: a device only ever sends "read" (within a cycle) or "unread" (which
  opens a cycle), so the latest arrival at the server wins. *(Simplified after review.)*
- **Position: ordering does not rely on device clocks** (Gabriel's decision, after research: no
  mature sync system orders by a client's wall clock; CouchDB, Automerge, Replicache, CloudKit and
  even KOReader's own KOSync server do not). The position has a server revision, bumped on every
  accepted write. Every device update carries:
  - its **base revision**: the revision of the position the device last **adopted**, meaning its
    local position was actually replaced by the manifest's, or the reader declined the jump. A
    manifest position the device did not apply, because it still had a queued update or because the
    document is open and the reader has not been offered the jump yet, does not advance its base.
    *(Raised in review: otherwise a stale 33 % could overwrite an 80 % the reader never saw.)*
  - the **ID of its own previous position write** for that document, if any. When it equals the
    position's last write, the update is a continuation of the device's own writing (answer lost, a
    change made while a sync was in flight) and is treated as current. A device restored from an old
    backup cites an older write, so it does not get to overwrite a newer position it once wrote.
    *(Raised in review.)*
  - **Current** (base equals the current revision, or continuation): applied, forward or backward
    (re-reading a passage, restarting a book).
  - **Otherwise**, a true concurrent change: **the furthest wins**.
- **Server restored from a backup**: revisions go back in time. A device that receives a revision
  lower than its base, or equal to it but for another write ID, has no valid base any more: it
  resends its local position, if the document was read on it, with base revision 0. That is a
  concurrent change, so the furthest wins, and the device then adopts the server's answer.
  *(Raised in review; it was resent as a current update, which could replace a further position
  written by another device since the restore: reader-kobo issue 255.)*
  - Exception: when the restored server is in an earlier cycle than the device, the device's
    position is resent as a current update, since positions of two cycles do not compare. The
    earlier cycle is enough to show the restore, whether the server's revision is lower than the
    device's base, equal to it or higher. This too only holds if the document was read on the
    device in its current cycle: one marked read without being opened since that cycle began has
    no position to send, only its "read" goes, and the device takes the server's position. (A
    document marked unread on the device and not read since takes the server's position too, once
    the server had taken that "unread" before the restore; one still queued or refused follows
    "Refused changes".) Known gap: while the document is open or its file missing, a device may
    still cite its own cycle, which the server refuses; the position goes with the next page read
    there.
  - **Refused changes**: the server refuses an update made in a cycle it has not reached, and
    ignores that update's ID from then on. So a status change of a later cycle than the reply's is
    sent again, under a new ID, in the server's cycle, and so is whatever cites the token of a
    refused "unread", in order. With two "unread" queued, the server takes the second, which cites a
    token it does not know, as already done and answers its token with the current cycle: when both
    are sent again, that number is not adopted. After a refusal, a page turned replaces the last
    unsent position citing the same token.
  - **A lost "read"**: a restore can lose a "read" without moving any revision. A device that holds
    a document as read, with no status change of it queued or in flight, and receives it not read,
    in its own cycle or an earlier one, sends one "read" again, once, in the server's cycle and under
    a new ID. A later cycle on the server is another reading, and gets nothing. A token the server
    numbers resets the status the device holds to unread, so that the "read" made before that
    "unread" is not sent again.
  - **An "unread" the server never took**: the server answers the token of every "unread" it took,
    now or before. One it does not answer, although its cycle has caught up with the one the
    "unread" was made in (a refusal whose reply was lost, then an "unread" made elsewhere), is not
    sent again: it would open one more cycle and erase what was read elsewhere. The device forgets
    its token, only once it has adopted the document (before that, a later "unread" would have no
    cycle to cite), and joins the server's cycle. The reading made elsewhere is kept, the pages
    turned afterwards reach the server, nothing is sent again and again, and a "read" made after
    that "unread" is sent again in the server's cycle. A position already queued under the token is
    not sent again.
  - Accepted:
    - a passage re-read further back just before the restore may give way to the further position
      of the backup;
    - an "unread" made elsewhere after the restore, which lands on the same cycle number as the
      device's, is erased by the "read" sent again;
    - if the other device had moved forward in that cycle before the "unread" the server never
      took, and has done nothing since, that reset does not happen;
    - with two "unread" of one book in a sync whose reply is lost, then a cycle opened elsewhere,
      the page read next on this device is lost;
    - a document being read but still at its very start, or opened there with no page turned then
      marked read, counts as read there: its position 0 may replace the one of a server restored
      in an earlier cycle.
  - Not detected: a restored server, in the device's cycle or a later one, that has already reached
    or passed the device's revision when the device sees it again. Passed, its position is adopted
    like any newer one, even if less far; reached, an update written offline passes for a current
    one. Writes coming from a source have no write ID, so two of them at the same revision look the
    same. Detecting these would need more in the protocol, such as an identifier that changes with
    each restore.
- Device updates also carry the device's wall-clock time, stored for information only. Trusting it
  for true conflicts (re-anchored per boot once NTP corrects the clock) is a possible later
  refinement that would not change the stored data.
- **Only the server evaluates library filters.** Devices receive library definitions for display,
  never to compute membership. A book finished offline in an "unread" library stays on the device
  until the next sync. This follows from "the device always reflects the libraries as defined on
  the server".

#### State coming from sources

Sources timestamp a whole record (Readeck `updated`, Miniflux `changed_at`), not each field, and a
record also changes for reasons unrelated to reading (a new Readeck label). So:

- reader-hub keeps, per document, the **last raw values seen upstream, in the source's own
  vocabulary** (Readeck: `read_progress` and `is_archived`; Miniflux: `status`; BookOrbit: its own
  fields). An inbound record produces a state update only for the fields whose raw value differs
  from the last one seen (and from any pending push, see "Echoes"), and only for the fields that source carries (Miniflux has no "reading":
  an entry left `unread` while reading is not a change). *(Raised in review: comparing in
  reader-hub's vocabulary made Miniflux reset reading documents and made unarchiving in Readeck
  invisible.)*
- **First sight** *(raised in review)*: when reader-hub first sees a record (initial import, new
  document), it adopts the raw values as confirmed and derives its state from them **without pushing
  anything back**. A normalisation push to the same source happens only when reader-hub's state
  changes later.
- **Echoes** *(raised in review)*: per document and source, reader-hub keeps two raw values: the
  **last confirmed** upstream value and the **pending push**, if any. Only an inbound raw value that
  differs from both is an upstream change; an inbound value equal to the pending push promotes it to
  confirmed. A push that fails therefore never makes the old upstream
  value look like a new change, and a push whose acknowledgement was lost is still recognised when
  it comes back. The outbound queue stores "document to push", and the payload is computed from the
  current state when it is sent, so a stale payload never undoes a newer change. Each adapter is
  tested for echo stability: a pushed value read back produces no update.
- Source changes enter dated at poll time, never with the source's own timestamp (another
  machine's clock, record-level only).
- **Progress from a source: the furthest wins, always** (Gabriel's decision, after review). Readeck's
  web UI cannot resume at a percentage: it reopens an article at the top and its first scroll writes
  about 3 %, which must not pull the devices back. Going backward on the web therefore does not
  propagate. Upstream progress is converted to a position through the spine's text lengths; for an
  article, a single spine document, that is simply the fraction.
- **Only explicit gestures change status from a source** (Gabriel's decision, after review: values a
  source derives on its own were being taken for the reader's intent):
  - **Readeck**: **only archiving means read** (Gabriel's decision): reaching the bottom of a page on
    the web does not mean it was read, so `read_progress` reaching 100 is only progress. Unarchiving,
    or Readeck's "Mark as unread" (`read_progress` from 100 to 0), means unread (new cycle). A
    `read_progress` going from 1–99 to 0 is a web reader scrolling back to the top, and is ignored:
    Readeck's scroll tracker posts rounded values, so a short scroll in a long article or a return
    to the top writes 0.
  - **Miniflux**: `read` and `unread` are both explicit gestures (Gabriel's decision). Miniflux marks
    an entry read as soon as it is opened on the web (`mark_read_on_view`), and that setting stays
    on: opening an entry on the web counts as reading it, and the entry leaves the devices' "unread"
    libraries. Going from `read` back to `unread` means unread (new cycle).
  - **BookOrbit**: only statuses whose `source` is `manual` count. BookOrbit derives `read` on its own
    once pushed progress reaches its library's "finished" threshold (98 % by default), which a book
    with 3 % of appendices would hit before the reader finishes it; such derived statuses are
    ignored. Conversely, while a document is reading, the progress reader-hub pushes stays below
    that threshold, so that BookOrbit's own view does not flip to read either.

### Replication with the sources

Outbound: every state change bound for a source goes into a durable per-source queue, retried until
the source accepts it. Devices never wait for this. The queue keeps **only the latest state per
document**, and each cycle **polls the source before pushing to it**, so a change made upstream but
not yet seen is reconciled first. Mapping:

| reader-hub | Readeck | Miniflux | BookOrbit |
| --- | --- | --- | --- |
| read | `read_progress` 100 **and** archived | entry `read` | read status |
| reading, with position | `read_progress` clamped to 1–99, unarchived | entry `unread` | progress / reading status |
| unread | `read_progress` 0, unarchived | entry `unread` | unread status |

(Readeck derives its own "read" from `read_progress`: 0 unread, 1–99 reading, 100 read; archiving is
separate. Verified in `internal/bookmarks/filters.go`. The clamp keeps 99.6 % from being rounded into
"read" and the unarchive keeps a reopened article from being read back as read.) A push to Readeck
sends only the fields that changed, plus an empty `read_anchor`, so its web UI does not resume at a
stale anchor.

Readeck's web UI restores its position only from `read_anchor` (a CSS selector), never from the
percentage. Pushing a `read_anchor` along with the percentage would let a web reading resume where
the devices stopped; it is a later improvement, not needed for correctness since the furthest-wins
rule ignores the web's 3 %.

Inbound: reader-hub polls each source for changes:

- Readeck: `GET /api/bookmarks/sync?since=…` returns the IDs, times and kinds (updated or deleted) of
  bookmarks changed since a date, deletions included (Readeck keeps a log of removed bookmarks); the
  bookmarks' data takes a second call. The `since` value is the
  latest time Readeck itself returned, never reader-hub's own clock, minus a few seconds of overlap;
  records seen again are ignored as unchanged.
- Miniflux: entry listing filtered by change time (the builder confirms the exact parameter).
- BookOrbit: see "BookOrbit" below.

Webhooks can replace polling later where a source offers them.

#### BookOrbit

Read in BookOrbit's source at v3.9.0 (paths under `server/src/`); v3.10.0 does not change any of it.

- **Access**: one BookOrbit API key per reader-hub user, read-write, with the `LibraryDownload`
  permission; a key acts as its owner, so reading state is that user's. Keys expire after 90 days
  by default: create them without expiry (unless the admin caps it) and treat a 401 as an alert.
- **Catalogue**: `POST /api/v1/books/query` (every library the key may see; 200 per page, sorted by
  `addedAt` with `id` as BookOrbit's own tie-breaker) returns cards with title, authors, series and
  index, language, genres, tags, `addedAt`, `updatedAt`, `coverVersion`, the user's `readStatus`
  (with its `source`, `auto` or `manual`: confirmed on the card), `readingProgress` (the **primary
  file's** only) and file references (`id`, `format`, `role`, `sizeBytes`; the primary file has role
  `primary`). The detail (`GET /books/:id`) adds the description and, per file, `fileHash` and
  `contentVersion`; reader-hub does not use it. **A book is a document only when its primary file is
  an EPUB** *(designer's call, slice 3: the card's progress is the primary file's, so a secondary
  EPUB would echo another file's progress; BookOrbit's default format priority puts EPUB first)*.
  Labels are BookOrbit's tags (calibre-web's tags import as tags; genres come from metadata
  providers). Covers come from `GET /books/:id/cover`, keyed by `coverVersion` (not used yet: devices
  read the cover inside the EPUB).
- **Change detection**: no "changed since" filter, no webhook. The catalogue's `updatedAt` does not
  move when a file's content is replaced, nor on a status or progress change. *(Designer's call,
  slice 3, replacing "first pages by `updatedAt` plus a periodic full comparison with each book's
  `contentVersion`":)* every poll lists the **whole catalogue** (one request per 200 books), which is
  at once the change listing, the source of each book's data and the full comparison, deletions and
  merges included; status-only changes are therefore seen at the next poll. The file marker is the
  card's primary file `id:sizeBytes`: a change makes reader-hub fetch the file again, and the
  content-signature rule decides whether it is a new version. A file replaced by one of exactly the
  same size is missed until its size changes (the detail's `contentVersion` is the upgrade path, one
  request per book). A listing is refused when its `total` changes between pages or its distinct IDs
  differ from it: a deletion while paging shifts the offsets. Socket.IO events
  (`book:progress-changed`, `book:missing`…) could shorten the delay later.
- **Download**: `GET /books/files/:fileId/download` streams the stored file as is. BookOrbit
  rewrites the library file itself on metadata edits only when the library's `file_write_enabled`
  setting is on (off by default, and off on srv-1); the content-signature rule absorbs both cases.
- **Reading state**: statuses are **per user and per book** (`user_book_status`); progress is per
  user and per file, a percentage 0–100 stored as a float32 (reader-hub compares it rounded to one
  decimal). Statuses are `unread`, `want_to_read`, `reading`, `on_hold`, `rereading`, `read`,
  `skimmed`, `abandoned`; a status set by hand is `manual`. **A manual status does not stop BookOrbit
  from deriving one from progress** (checked at v3.9.0: every progress write goes through the
  reading-attempt path, which projects an `auto` status over a manual one; the guard of the older
  path is unreachable), with one exception: after a completed read, progress changes nothing unless
  it went at least 10 points backward, so a manual `unread` set after a completed read survives
  later progress. Inbound mapping *(designer's call)*, for manual statuses only: `read`, `skimmed`
  and `abandoned` → read; `unread`, `want_to_read` → unread (from read, or from progress above 0;
  not on a book never started, where it would open a useless cycle); the others do not change
  reader-hub's status. Changes to state are read from the catalogue cards.
- **Writing**: progress through `PUT /reading-progress` (`{writes: [{fileId, percentage}]}`, up to
  25 per call), clamped to 97 % while reading so that BookOrbit does not derive "read" at its default
  98 % threshold (a library can lower it: check it on deployment). `editedAt` is left out, which
  avoids `superseded` answers. A write without `text.cfi` or `koreader` clears them on BookOrbit's
  side: BookOrbit's web reader loses its own precise resume point, an accepted cost (sending the
  Kobo client's xpointer in `koreader` waits for the native locator cache). Status through
  `PATCH /books/:id/status`: reader-hub writes "read" and "unread", and for "reading" only progress,
  **except** when the confirmed status is a manual `read` or `unread`: after the progress, it sends
  `reading` *(designer's call, slice 3)*, otherwise a re-read after a completed read would keep the
  manual `unread` and the progress push would never be confirmed. On a book read before, BookOrbit
  turns that `reading` into a manual `rereading`, read back as progress. Progress goes first, so that
  a failure between the two calls never shows the old percentage under a new status. A progress
  write may trigger BookOrbit's own Hardcover or StoryGraph sync if the user enabled it there.
- **IDs**: book and file IDs are integers that change when books are merged or deduplicated in
  BookOrbit. BookOrbit resolves merged IDs through aliases on some routes (`@ResolvesMergedBook`);
  reader-hub does not rely on it. A merge keeps the target book's ID and moves the source book's
  files to it with their IDs; the source book disappears. reader-hub sees it as the deletion of the
  merged-away book (its reader-hub state is not carried over, see "Deleted upstream").

**Deleted upstream** *(raised in review)*: when a source deletes a record (Miniflux purges read
entries, a book is removed from BookOrbit), the document is **soft-deleted**: it leaves every
library, its queued outbound changes are dropped, and its reading state is kept. A device update
aimed at it is ignored, without failing the sync. A periodic full comparison with each source
catches deletions an incremental poll could miss, but **refuses to delete more than a set share of a
source's documents at once** and raises an alert instead: an empty or partial answer must never wipe
a library. A device update aimed at a soft-deleted document is applied to its kept state, not
dropped, so reading done offline during a BookOrbit merge survives. When a book appears with the same
content signature as a soft-deleted book of the same user (a merge in BookOrbit), it is **carried
over**: it takes the old document's reading state. The check runs both when a document appears and
when one is deleted, since a merge can show the new book before the full comparison removes the old
one. *(Not built in slice 3: BookOrbit merges are rare, and the target book keeps its ID, so only
the reader-hub state of the merged-away book is lost.)* Articles are not carried over: Readeck embeds the bookmark ID in the article, so a page saved
again never matches. *(Raised in review.)*

### Libraries

- Declared per user in the configuration, produced by the NixOS module, each with a **stable ID**.
  Each library has a name, one or more sources, filters, a **sort order**, and an optional
  **maximum count**.
- Filters work on the unified document fields where possible (tags or labels, author, series,
  status, date added, language) plus source-specific ones (Miniflux feed and category, Readeck
  favourite). In a filter, **"unread" means "not read yet": documents being read
  included**, so a document in progress never leaves a library just because it was opened.
  *(Gabriel's decision, after review.)*
- **Sort order** (Gabriel's decision): a list of keys, each with a direction: title, author, series
  and position in the series, date added, last read, progress. The server sends each document's
  **rank** in each library, and devices display that order; collation (accents, articles, series
  numbers) is implemented once, on the server. Re-sorting on the device after an offline read
  ("last read" first) is a later improvement: with several keys, a device cannot re-sort correctly
  from ranks alone. *(Simplified after review.)* "Last read" on the server is the time the server
  received the update, since device clocks are not trusted.
- **Maximum count** (Gabriel's decision): applied by the server after filters and sort. The library
  holds only the first N documents, for example "Miniflux, unread, newest first, 50 at most". It is
  also the answer to a source that would otherwise fill a device. **Documents being read are kept
  beyond the maximum** (Gabriel's decision, after review): a library holds its first N documents,
  plus any other document that passes its filters and is being read. Newer entries never push out
  the article you are reading; it still leaves once it no longer passes the filters, for example
  once it is read, from this device or another.
- Example: "Readeck tech + Miniflux tech, unread", "Books", "Lupin, unread".
- reader-hub computes each library's membership. Filtering inside a library on the device (by
  author, tag, series) uses the metadata the device already holds.

### Device protocol

- **Pairing (first version)**: a server CLI command issues a device token for a user and a client
  type. A device authorization flow comes with the stage C web UI. *(Designer's call: the first
  version has no web page to approve a device on.)*
- **One sync request** (Gabriel's decision). The device sends its outbound queue, which may be
  empty, and the version of the file it holds for each document. The server applies the queued
  updates first, then answers with **the complete manifest** of what the device must hold: library
  definitions, and for every document of every library its ID, current file version, metadata,
  library membership and reading state, the result of the reconciliation included. One round trip
  suits the devices' slow, short-lived Wi-Fi, and the device never sees a state the server has not
  reconciled yet.
- **The device reconciles against the manifest** (Gabriel's decision, simplifying an earlier
  cursor-based delta design). It first checks that the manifest is complete (an end marker and a
  document count), so that a reply cut by a Wi-Fi drop never looks like a mass removal. *(Raised in
  review.)* Then it downloads what it lacks or holds in an older version, deletes what
  is no longer listed (**never the document currently open**, which is deleted once closed), and
  updates metadata and states, except fields it still has queued updates for. No cursor, no
  pagination, no record of deletions to keep: a document pushed out of a library by its maximum
  count, or by a configuration change, simply stops being listed. At this scale (a few hundred
  documents, Miniflux capped by its maximum count) a full manifest is small; deltas can come later
  if the volume ever requires them.
- **Groups and series (additive fields).** The manifest lists `groups` (`id`, `name`) right after
  `libraries`: the groups at least one collection belongs to. A library carries `group` (the group
  ID, `""` for none), and a document `series` and `series_index` (`""` and `0` for none). Generated
  collections are ordinary library entries whose ID is `<group id>:<value>`, so a device that
  ignores the new fields lists them flat. See `docs/superpowers/specs/2026-11-30-collection-groups-design.md`.
- **Idempotent.** Each update carries a random ID generated by the device. The server remembers the
  IDs it has applied (for a while) and skips them, so replaying a queue after a lost answer has no
  effect, and a device restored from a backup cannot collide with its own past updates. *(Replaces
  per-device sequence numbers, whose renumbering after a restore was fragile; raised in review.)*
  The device drops an update from its queue only once it has the answer.
- **Positions in the manifest** are given in the current version only, and a client applies one only
  to the file version it names (see "Positions"). A position update may name an older version: the
  server translates it.
- **Files and covers** are separate downloads, after the sync answer. They can run in the background
  and resume.
- The protocol is designed for two offline-first clients that keep their own outbound queue: no call
  requires a previous call to have succeeded in the same session.

### One-time import of the existing state

Gabriel's decision: everything existing is imported once, when moving to reader-hub.

- **Read status** from calibre-web (table `book_read_link`, `read_status = 1`, in `app.db`, joined to
  calibre's `metadata.db` for each book's title and authors) goes **directly into BookOrbit**, as
  manual "read" statuses, through its API. reader-hub then reads it like any other BookOrbit status.
  *(Simplified after review.)*
- **Positions** from crosspoint-sync (about 40 books today, `GET /api/v1/progress`, `x-auth-user` /
  `x-auth-key`) are keyed by the KOReader partial MD5 of the calibre-web files and hold an xpointer
  plus a page-based percentage. Each is matched to a reader-hub document:
  1. by content: the import computes the content signature of each calibre-web file and matches the
     reader-hub document with the same signature (BookOrbit's rewrites touch the OPF and cover only;
     if calibre-web embedded metadata into its downloads, the file on disk is what counts);
  2. otherwise by title and set of authors (case and whitespace folded);
  3. anything left unmatched or ambiguous is listed in the import report, never guessed.
- A matched position is stored as the Kobo client's **native locator** (the xpointer as is), with a
  coarse canonical position: the spine index from the xpointer's `DocFragment[N]` and a fraction
  estimated from the percentage, bounded to that spine document. No server-side xpointer
  resolution. *(Simplified after review.)*
- The import is a CLI command, idempotent, with a dry-run mode that prints the report. It only fills
  documents that have no reading state in reader-hub yet, so it never overwrites anything newer.
- It runs after the books have moved from calibre-web to BookOrbit. BookOrbit has no migration
  adapter for plain calibre-web (only Calibre-Web Automated, BookLore, Grimmory, Audiobookshelf);
  how the books themselves move is outside this design.

### Deployment

- A NixOS module in nixos-config: service, state directory, configuration (users, source
  connections, libraries), agenix secrets for upstream credentials, healthchecks, restic backup of
  the state directory.
- Optional `adobe` section, for importing Adobe-protected books (`2026-12-01-adobe-import-design.md`):

  ```json
  "adobe": {"device_file": "adobe-device", "activation_file": "adobe-activation", "device_key_file": "adobe-devicesalt"}
  ```

  The three files (libgourou's `device.xml`, `activation.xml` and `devicesalt`) are required
  together and resolve like `token_file`. `serve` copies them once into `<state_dir>/adobe/` and the
  tools use that working copy from then on (libgourou writes to `activation.xml`); when the
  configured files differ from it, the copy wins and a warning is logged. To switch activation,
  delete `<state_dir>/adobe/`. The service needs `acsmdownloader` and `adept_remove` on its `PATH`.
- The device API must be reachable outside the tailnet, like the current KOSync and OPDS endpoints:
  public, token-authenticated, exposed through Caddy.

### Transition

With no compatibility endpoints, reader-hub is useful to a device only once its client exists. Until
then each device keeps its current setup (KOReader with its plugins, CrossPoint with OPDS and KOSync
against BookOrbit or crosspoint-sync), and the two devices share progress as they do today. Once the
Kobo client exists and the X4 Pro client does not, the two devices no longer share precise
progress. This gap is accepted (Gabriel's decision); it argues for not letting the X4 Pro client lag
far behind the Kobo one. Pointing a stock X4 Pro at BookOrbit's own KOSync endpoint as a bridge was
considered and rejected: it would make the X4 Pro a stale writer behind a source, able to undo a new
reading cycle started on the Kobo. *(Raised in review.)*

### First slice

The first implementation slice (Gabriel's decision) is **Readeck only**, one library, the sync
request and the NixOS module, together with a minimal Kobo client designed separately. It keeps
what is needed for correctness: reading cycles, the position's base revision and continuation,
confirmed/pending echoes, explicit-gesture rules for Readeck, first-sight adoption, the full
manifest with its end marker, update IDs. It defers, without changing the design:

- file versions beyond the first, older signatures, spine correspondence and approximate fallback:
  a Readeck article is kept as first fetched (highlights made in Readeck then do not reach the
  devices until versions arrive, with BookOrbit at the latest);
- per-spine text lengths (an article is one spine document: percentage equals fraction);
- the native locator cache (one Kobo, one client type);
- maximum count and device-side re-sorting;
- carry-over, the periodic full comparison (Readeck's sync route reports deletions), the device's
  wall-clock time;
- BookOrbit and Miniflux adapters, and the import.

### Stage B and multi-user precautions *(raised in review)*

- A write records a generic **writer** (device, source, later a web session), not a device only.
- The libraries declared in configuration are imported into tables with stable IDs, so that the
  stage C web page edits them without a migration.
- Files are stored by content (sha256): documents are per user, bytes are shared.

## Risks to keep in mind

- **BookOrbit has no change feed.** reader-hub lists the whole catalogue at every poll, so changes
  reach the devices within one poll; but a file replaced by one of exactly the same size is seen only
  when its size next changes (the file marker is `id:sizeBytes`).
- **Fraction drift between engines.** The two engines compute a spine document's text differently
  (whitespace, hidden elements). The fraction stays within the right chapter by construction, but a
  long chapter could show a visible offset between devices; the native locator cache covers the
  same-device case.
- **Miniflux volume.** With "everything a library contains" kept offline, a loose Miniflux filter can
  fill a device. The library's filter and maximum count are the answer.

## Left to the builder

- Database schema, API shape and payload format.
- Polling intervals and retry and backoff policy for the outbound queues.
- How Readeck's converter is adapted to Miniflux entries (fields, images through Miniflux).
- Exact Miniflux routes, from its API reference; BookOrbit's payload details from its OpenAPI
  (`SWAGGER_ENABLED=true`), and whether its `fileHash` is a full or partial hash (not needed: the
  content signature decides).
- The share of a source's documents above which a full comparison refuses to delete.
- Configuration file format produced by the NixOS module.
- Tests, on the model of readlist-tagger: adapters against `httptest` servers (including echo
  stability), domain tests for reconciliation (cycles, base revisions, furthest wins), library
  membership and position translation across versions.
