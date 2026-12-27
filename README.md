# reader-hub

A sync server for e-readers: books, saved articles and RSS entries in one place, with the same
reading state (status and position) on every device and back in the services they come from.

License: AGPL-3.0.

## Why

Reading on an e-reader usually means one plugin or protocol per service: OPDS for the book
catalogue, KOSync for positions, a plugin for the read-it-later app, another for the feed reader.
Each carries only part of the picture (a catalogue with no reading state, a position with no
status), and most of them block the screen on Wi-Fi for every online action.

reader-hub is the single server the e-readers talk to. It keeps its own copy of everything a
device should hold, so devices read offline and sync when they can, and a source being down never
loses a change or wipes a document: changes bound for a source wait in a queue until it accepts
them. Finishing a book and finishing an article do the same thing, whatever the source.

## What it does

- **Collections**: named views that merge one or more sources, filtered by status, tags, authors
  or series, sorted, optionally capped. A device holds exactly what its collections contain.
  Collections can be grouped (a group is one entry on the device, holding its collections), and a
  group can generate one collection per tag, author or series.
- **Reading state** per document, uniform across sources: unread, reading or read, and a position.
  Synced between devices and replicated to the source.
- **Web UI** (OIDC login, works without JavaScript): devices, state of the sources and
  polling on demand, collections and groups (with a live preview when JavaScript is on), display
  order, Adobe book import.
- **Firmware updates**: the clients update over the air, reader-hub relaying their GitHub
  releases; the web UI shows the versions offered and can check for new ones at once.

**Languages.** The web UI is in English and French, picked from the browser's `Accept-Language`
(English when nothing matches). To add a language, copy
`internal/adapters/web/locales/en.json` to `<tag>.json` with a BCP 47 tag (`de`, `pt-BR`),
translate every value, and run `mise run test`: it checks that every key is there.

![Collections and their groups](docs/screenshots/collections.png)

![Editing a collection: filters on the left, live preview on the right](docs/screenshots/collection-form.png)

![Configuration: devices and the state of each source](docs/screenshots/configuration.png)

## Upstream connectors

reader-hub does not replace the services it reads from: each keeps doing what it does well,
reader-hub polls them and writes reading state back.

| Source | What it brings | What goes back |
|---|---|---|
| [Readeck](https://codeberg.org/readeck/readeck) | saved web articles, rendered as EPUB with their images | read (archived) or unread, reading progress |
| [Miniflux](https://miniflux.app) | RSS entries, rendered as EPUB with their images | read or unread |
| [BookOrbit](https://github.com/bookorbit/bookorbit) | EPUB books with their metadata, tags and series | status and progress |

Two more integrations serve specific features: GitHub releases (firmware for the clients) and
[libgourou](https://forge.soutade.fr/soutade/libgourou) (turns an Adobe `.acsm` into a book
uploaded to BookOrbit).

## Ecosystem

reader-hub only serves its own clients (no OPDS, no KOSync):

- [reader-kobo](https://github.com/Crocmagnon/reader-kobo): Kobo client, a fork of Plato;
- [reader-xteink](https://github.com/Crocmagnon/reader-xteink): Xteink X4 Pro client, a fork of
  CrossPoint Reader.

Both are offline-first: reading and changing a state never waits on the network. Design:
`docs/superpowers/specs/2026-11-28-reader-hub-design.md`; state of the ecosystem:
`docs/plans/ecosystem.md`.

## Development

```sh
mise install && prek install
mise run build   # also: mise run test, mise run lint
```

The Go version is read from `go.mod`. Commits run lint and tests through prek.

Local stack (real Readeck, Miniflux and BookOrbit, and reader-hub, for clients' integration tests
and the web UI): `dev/stack/README.md`. The screenshots above come from it.
