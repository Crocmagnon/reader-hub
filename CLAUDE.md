# CLAUDE.md

## Commands

```sh
mise install && prek install   # once: tools + git hooks
mise run build
mise run test
mise run lint
nix build   # only sees git-tracked files: `git add` new files first
```

The Go version comes from `go.mod` (mise reads it); do not pin it in `mise.toml`.

Local stack (real Readeck, Miniflux and BookOrbit with PostgreSQL in Docker, and reader-hub, for
clients' integration tests): `dev/stack/README.md`.

## Merging

The main session merges the PRs it opened without asking, never a subagent it spawned: after a
passing independent review on the PR's head (later commits that only change `state.md` keep
it), green CI and a conclusive real test (local stack or
production; a docs-only PR needs the review only),
`gh pr merge <n> --repo Crocmagnon/reader-hub --squash --match-head-commit <head sha>`,
where `<head sha>` is the reviewed SHA or, when commits came after it, the current head once
`git diff --no-renames --name-only <reviewed sha> <head sha>` lists only `state.md`.

Gabriel does not read this repository's code: a PR is validated by the independent review and that real
test. The report says exactly what was verified and what was not.

## Layout

- `cmd/reader-hub/`: the entry point. It reads the configuration, builds the adapters and hands
  them to the domain.
- `internal/domain/`: business code (sub-packages if needed). It never imports an adapter: it
  declares the ports it needs (interfaces) and receives the adapters.
- `internal/adapters/`: everything that talks to the outside world (API clients, databases,
  files, CLIs). Adapters never import each other.
- `internal/lib/`: reusable code that is neither domain nor adapter (e.g. `articlebook`, the
  article EPUB builder). It imports no adapter and not the domain; adapters and the domain may import it.
- Functions the domain calls (its ports, implemented by adapters) only take and return domain
  types or plain values. Constructors and setup called only by `cmd/` may take adapter-specific
  types.
- Domain types are strongly typed so that invalid states do not compile where possible: named
  types for identifiers, structs with unexported fields that only a validating constructor builds.
- SQLite through `modernc.org/sqlite` only (no cgo). No other third-party dependency, with two
  exceptions: `github.com/coreos/go-oidc/v3` and `golang.org/x/oauth2` for the web UI's OIDC login
  (with go-oidc's `go-jose`), because login security belongs to mature, reviewed code rather than a
  reimplementation; and `golang.org/x/text` for the web UI's language matching (see
  `docs/decisions/2026-12-19-i18n-x-text.md`).

## Design

`docs/superpowers/specs/2026-11-28-reader-hub-design.md` (spec),
`docs/superpowers/plans/2026-11-29-first-slice-readeck.md` (plan of the first slice),
`docs/superpowers/plans/2026-11-30-slice-2-miniflux.md` (plan of the second slice),
`docs/superpowers/specs/2026-11-30-web-ui-design.md` (stage C web UI spec),
`docs/superpowers/plans/2026-11-30-web-ui.md` (plan of the web UI) and
`docs/superpowers/plans/2026-11-30-slice-3-bookorbit.md` (plan of the third slice),
`docs/superpowers/specs/2026-11-30-collection-groups-design.md` (collection groups spec) and
`docs/superpowers/plans/2026-11-30-collection-groups.md` (plan of the collection groups slice) and
`docs/superpowers/plans/2026-11-30-status-checkboxes-random.md` (status checkboxes and random sort) and
`docs/superpowers/plans/2026-11-30-links-qr-readeck.md` (link menu: QR code and save to Readeck) and
`docs/superpowers/specs/2026-11-30-display-order-design.md` (display order spec) and
`docs/superpowers/plans/2026-11-30-display-order.md` (plan of the display order) and
`docs/superpowers/specs/2026-12-01-adobe-import-design.md` (Adobe import spec) and
`docs/superpowers/plans/2026-12-01-adobe-import.md` (plan of the Adobe import) and
`docs/superpowers/specs/2026-12-04-excluded-series-design.md` (excluded series spec) and
`docs/superpowers/plans/2026-12-04-excluded-series.md` (plan of the excluded series) and
`docs/plans/2026-12-19-i18n-design.md` (web UI translation spec) and
`docs/plans/2026-12-19-i18n-plan.md` (plan of the web UI translation) and
`docs/plans/2026-12-19-readeck-epub-design.md` (Readeck EPUB built by reader-hub spec) and
`docs/plans/2026-12-19-readeck-epub-plan.md` (its plan).

Vision and cross-repository tracking of the ecosystem (reader-hub, reader-kobo, reader-xteink,
BookOrbit): `docs/plans/ecosystem.md` is the vision document (open threads, standing decisions) and covers
what runs where, permissions and handoff; decisions taken on
Gabriel's behalf in `docs/plans/arbitrages.md`.
