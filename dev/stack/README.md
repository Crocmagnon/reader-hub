# Local stack

Real sources and reader-hub on local ports, for clients' integration tests and manual runs.
Run by hand, not in CI.

```sh
dev/stack/up.sh     # starts everything, writes dev/stack/run/env
dev/stack/down.sh   # stops everything, removes dev/stack/run/
```

Needs `bash`, `curl`, `docker`, `go` and `python3` (standard library only). Linux amd64.

## What `up.sh` starts

- The articles of `articles/` (written for the tests) and their RSS feed, served by
  `python3 -m http.server` from `run/www/`: a copy of `articles/` plus `feed.xml`, rendered from
  `feed.xml.tmpl` (one item per article, its body inline, `sky.png` by absolute URL).
- Readeck: a pinned release (version and SHA-256 at the top of `up.sh`), downloaded once into
  `.cache/`. A throwaway user and password are generated per run; an API token is obtained
  through Readeck's OAuth device flow; the articles are added as bookmarks. `readeck.toml.tmpl`
  clears `[extractor] denied_ips` so Readeck fetches pages from 127.0.0.1.
- Miniflux: a pinned release (version and SHA-256 at the top of `up.sh`), downloaded once into
  `.cache/`, on PostgreSQL in a Docker container (`postgres:18-alpine`, data on a tmpfs,
  labelled `stack=<this directory>/` so `down.sh` removes only this stack's container). A
  throwaway admin `dev` and its password are generated per run, then an API key, a category
  `tech` and a feed on the articles' `feed.xml`. Its `BASE_URL` says `localhost` while
  reader-hub dials `127.0.0.1`, with the media proxy on for every image: entries' image URLs
  point at the public URL, as in production, and reader-hub's `public_url` maps them back.
- reader-hub, built from this working tree: user `dev`, libraries `readeck` (Readeck, not
  read) and `flux` (Miniflux, not read, newest first, at most 2), `serve`, and a loop running `reader-hub poll` every 2 seconds in place of the systemd
  timer. A first `poll` imports the articles before `up.sh` returns; a device `dev` (client
  `kobo`) is registered.

Every port is picked free at startup. `up.sh` refuses to start while `run/` exists; logs are
in `run/*.log` while the stack runs.

## `run/env`

Shell-sourceable `KEY=value` lines: `ARTICLES_URL`, `READECK_URL`, `READECK_USER`,
`READECK_PASSWORD`, `READECK_TOKEN`, `MINIFLUX_URL`, `MINIFLUX_USER`, `MINIFLUX_PASSWORD`,
`MINIFLUX_TOKEN`, `READER_HUB_URL`, `READER_HUB_TOKEN` (the device's) and the `*_PID` of each
process (`POSTGRES_PID` is the attached `docker run`). `up.sh` also prints the `[reader-hub]` section of a Kobo
`Settings.toml`.

## Driving the sources

`stack.py` is both a library (`import stack`) and a CLI reading `run/env`:

```sh
dev/stack/stack.py readeck add "$ARTICLES_URL/orchard.html?copy=2"   # a new bookmark each URL
dev/stack/stack.py readeck archive <id>
dev/stack/stack.py readeck progress <id> 60
dev/stack/stack.py readeck get <id>
dev/stack/stack.py miniflux entries        # id, status, title
dev/stack/stack.py miniflux read <id>
dev/stack/stack.py miniflux unread <id>
dev/stack/stack.py miniflux flush          # deletes the read entries (flush history)
dev/stack/stack.py miniflux refresh        # refreshes every feed
dev/stack/stack.py hub count
```

Source changes reach reader-hub at the next poll, within about 2 seconds.

## Adding a source

Each source is one block in `up.sh` (serve or download it, create its credentials, seed it,
record its URL and token in `run/env`) plus its section in the reader-hub configuration and its
helpers in `stack.py`.
