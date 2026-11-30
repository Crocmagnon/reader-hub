# External links: QR code and « Ajouter à Readeck » — short design and plan

> **For agentic workers:** subagent-driven, one PR per task merged into main before the next.
> Tasks 1 and 4 are in reader-hub; tasks 2 and 3 in reader-kobo (`~/Projects/github.com/Crocmagnon/reader-kobo`,
> PRs with `--repo Crocmagnon/reader-kobo`).

**Goal (Gabriel, 30/11):** in the reader, tapping an external link today writes it to Plato's
`external_urls_queue` file (« Queued … », meant for Plato's Wallabag article fetcher, unused here).
Replace that with a small menu, like KOReader: **« Afficher le QR code »** and **« Ajouter à
Readeck »**.

**Decisions:**
- The device only talks to reader-hub: « Ajouter à Readeck » is a request in the sync protocol;
  reader-hub creates the bookmark in the user's Readeck. Offline, the request waits in the device's
  queue and goes with the next sync, like reading updates.
- **No label** is added to the bookmark (Gabriel). The article then reaches the device through the
  normal Readeck poll and collections.
- QR code drawn on the device with the Rust crate `qrcode` (pure Rust, MIT/Apache, widely used; the
  only new dependency; pin the version, `default-features = false` if its image/svg features aren't
  needed). Rendered as a full-width square in a dismissable overlay with the URL printed under it.
- The `external_urls_queue` behaviour is removed from the reader-hub library context: when
  `[reader-hub]` is configured, tapping an external link opens the menu instead. Without
  `[reader-hub]`, Plato behaves as before (keep upstream behaviour; small hook).

**Global constraints:** reader-hub CLAUDE.md layout rules (domain ports, adapters independent);
protocol changes additive (old devices keep working, a new device against an old server must not
break: the server ignores unknown request fields; the device treats a missing reply field as
« not processed yet » and keeps the request queued); production DB at schema v7 — no migration
needed; reader-kobo: reader-hub code in `crates/core/src/reader_hub/` (domain/adapters split), the
smallest hooks into Plato.

## Task 1 (reader-hub): « save URL » in the sync protocol

- Wire: request gains `"saves": [{"id": "<client uuid>", "url": "https://…"}]` (optional); reply
  gains `"saves": [{"id": "…", "ok": true}]` or `{"id": "…", "ok": false, "error": "<French text>"}`
  for every request handled. A request absent from the reply was not handled (the device keeps it).
- Domain: a port `URLSaver` (`SaveURL(ctx, user, url string) error`) implemented by the Readeck
  adapter (`POST /api/bookmarks` with `{"url": …}`, no labels — check the body and success status
  against the Readeck 0.23.6 API used by the local stack, `dev/stack`; accept 202/201). The sync
  service handles saves before building the reply: http(s) URLs only (else `ok:false`
  « Lien non pris en charge »); a user without Readeck configured → `ok:false` « Readeck n'est pas
  configuré »; a Readeck error that looks permanent (4xx) → `ok:false` with a short message; a
  transient one (network, 5xx, timeout) → not in the reply, so the device retries next sync.
  `ponytail:` a reply lost after Readeck accepted means a retry may create a duplicate bookmark;
  acceptable.
- Tests: wire (absent field ⇒ no saves; reply shape), domain (ok, not configured, bad scheme,
  permanent vs transient), e2e against the fake Readeck in cmd/reader-hub tests (a save creates a
  bookmark there; a sync without `saves` is unchanged).
- Commit `feat: devices can save a link to Readeck`.

## Task 2 (reader-kobo): queue and send saves

- Domain: the client state gains a queue of pending saves `{id, url}` (persisted in the JSON state
  file, `#[serde(default)]`), `record_save(url)` generating a uuid-like id; the sync request carries
  them; on reply, entries present in reply `saves` are dropped; failures surface on the status line
  (« Ajout à Readeck refusé : … ») once. Old state files still load.
- Tests: queue persisted, sent, dropped on ack, kept when absent, failure message.
- Commit `feat(reader-hub): queue links to save to Readeck`.

## Task 3 (reader-kobo): link menu and QR code

- In the reader, an external http(s) link tap opens a small menu (Plato's existing menu/popup view)
  with « Afficher le QR code » and « Ajouter à Readeck » when `[reader-hub]` is configured;
  otherwise the upstream « Queued » behaviour is unchanged.
- « Ajouter à Readeck » calls Task 2's `record_save` and shows a notification « Ajouté, envoi à la
  prochaine synchronisation » (or triggers a sync if online — reuse the existing sync command).
- « Afficher le QR code »: overlay with the QR (crate `qrcode`, error correction M, module size so
  the code fits the width with a quiet zone), the URL under it, dismissed by a tap.
- Emulator check with a screenshot of the menu and of the QR (`tools/emu`), and a test that the
  QR matrix for a known URL has the expected size.
- Commit `feat(reader): link menu with QR code and « Ajouter à Readeck »`.

## Task 4: deploy and install

reader-hub on srv-1 (no migration; nixos-config PR merged by the controller; check a sync without
saves is unchanged and one save from a test device creates a bookmark — then delete that test
bookmark in Readeck through the API), then build and install reader-kobo on the Kobo
(`tools/kobo-build.sh`, copy `dist/plato`, keep `plato.prev`), Kobo must be mounted.
