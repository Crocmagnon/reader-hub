# reader-hub

A sync server for e-readers: keeps reading state (status and position) in step between devices and read-it-later sources, starting with Readeck.

Work in progress. Design: `docs/superpowers/specs/2026-11-28-reader-hub-design.md`.

License: AGPL-3.0.

## Development

```sh
mise install && prek install
mise run build   # also: mise run test, mise run lint
```

The Go version is read from `go.mod`. Commits run lint and tests through prek.

Local stack (real Readeck and reader-hub, for clients' integration tests): `dev/stack/README.md`.
