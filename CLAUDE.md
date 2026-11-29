# CLAUDE.md

## Commands

```sh
go test ./...
go vet ./...
nix build   # only sees git-tracked files: `git add` new files first
```

## Layout

- `cmd/reader-hub/`: the entry point. It reads the configuration, builds the adapters and hands
  them to the domain.
- `internal/domain/`: business code (sub-packages if needed). It never imports an adapter: it
  declares the ports it needs (interfaces) and receives the adapters.
- `internal/adapters/`: everything that talks to the outside world (API clients, databases,
  files, CLIs). Adapters never import each other.
- Functions the domain calls (its ports, implemented by adapters) only take and return domain
  types or plain values. Constructors and setup called only by `cmd/` may take adapter-specific
  types.
- Domain types are strongly typed so that invalid states do not compile where possible: named
  types for identifiers, structs with unexported fields that only a validating constructor builds.
- SQLite through `modernc.org/sqlite` only (no cgo); no other third-party dependency.

## Design

`docs/superpowers/specs/2026-11-28-reader-hub-design.md` (spec) and
`docs/superpowers/plans/2026-11-29-first-slice-readeck.md` (plan of the first slice).
