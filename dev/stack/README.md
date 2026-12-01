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
- PostgreSQL in a Docker container, shared by Miniflux and BookOrbit: `pgvector/pgvector:pg18`
  (BookOrbit's compose image, `postgres:18` with pgvector), data on a tmpfs, labelled
  `stack=<this directory>/` so `down.sh` removes only this stack's containers.
- Miniflux: a pinned release (version and SHA-256 at the top of `up.sh`), downloaded once into
  `.cache/`, on the shared PostgreSQL. A throwaway admin `dev` and its password are generated per
  run, then an API key, a category `tech` and a feed on the articles' `feed.xml`. Its
  `BASE_URL` says `localhost` while reader-hub dials `127.0.0.1`, with the media proxy on for
  every image: entries' image URLs point at the public URL, as in production, and reader-hub's
  `public_url` maps them back.
- BookOrbit: a pinned image (`ghcr.io/bookorbit/bookorbit`, version at the top of `up.sh`), in
  Docker on the host network, its database `bookorbit` on the shared PostgreSQL and its `/data`
  on a tmpfs. Two EPUBs built by `stack.py epub` from the articles, one folder per book under
  `run/books/` (mounted as `/books`; libraries default to one book per folder): *Three Stories*
  (the three articles as chapters, `en`) and *The Orchard* (one chapter, `fr`). Through the API:
  the owner `dev` with a throwaway password, a library `Livres` on `/books` (whose first scan
  imports both books) and an API key (`write`, `library_download`, never expires).
- reader-hub, built from this working tree: user `dev`, libraries `readeck` (Readeck, not
  read), `flux` (Miniflux, not read, newest first, at most 2) and `livres` (BookOrbit, not read,
  by title), `serve`, and a loop running `reader-hub poll` every 2 seconds in place of the systemd
  timer. A first `poll` imports the articles before `up.sh` returns; a device `dev` (client
  `kobo`) is registered.
- A fake GitHub, only with `FIRMWARE_RELEASE_DIR=<dir>` set: the directory's
  `reader-xteink-<version>-<board>.bin` and `SHA256SUMS` (`sha256sum` output) become the fork's
  latest release (tag `xteink-<version>`), a static tree written by `stack.py github-release` under
  `run/github/` and served by `python3 -m http.server`. reader-hub gets a `firmware` block with
  that `api_url`, so `GET /api/v1/firmware/latest?board=<board>` offers the `.bin`:

  ```sh
  d=$(mktemp -d); head -c 300000 /dev/urandom >"$d/reader-xteink-2099.1.1-x4pro.bin"
  (cd "$d" && sha256sum reader-xteink-*.bin >SHA256SUMS)
  FIRMWARE_RELEASE_DIR=$d dev/stack/up.sh
  ```

Every port is picked free at startup. `up.sh` refuses to start while `run/` exists; logs are
in `run/*.log` while the stack runs.

## `run/env`

Shell-sourceable `KEY=value` lines: `ARTICLES_URL`, `READECK_URL`, `READECK_USER`,
`READECK_PASSWORD`, `READECK_TOKEN`, `MINIFLUX_URL`, `MINIFLUX_USER`, `MINIFLUX_PASSWORD`,
`MINIFLUX_TOKEN`, `BOOKORBIT_URL`, `BOOKORBIT_USER`, `BOOKORBIT_PASSWORD`, `BOOKORBIT_TOKEN` (the
API key), `READER_HUB_URL`, `READER_HUB_TOKEN` (the device's), `GITHUB_URL` (with
`FIRMWARE_RELEASE_DIR`) and the `*_PID` of each process
(`POSTGRES_PID` and `BOOKORBIT_PID` are the attached `docker run`s). `up.sh` also prints the
`[reader-hub]` section of a Kobo `Settings.toml`.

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
dev/stack/stack.py bookorbit books        # id, status, read status, progress, title
dev/stack/stack.py bookorbit status <id> read   # or unread, reading…
dev/stack/stack.py bookorbit progress <id> 40   # percentage of the primary file
dev/stack/stack.py bookorbit scan          # rescans the libraries (as the owner: keys cannot)
dev/stack/stack.py hub count
dev/stack/stack.py hub group articles Articles readeck flux   # a group, as the web UI would make it
dev/stack/stack.py hub ungroup articles
dev/stack/stack.py epub out.epub "Title" "Author" en dev/stack/articles/orchard.html
```

Source changes reach reader-hub at the next poll, within about 2 seconds.

## Adding a source

Each source is one block in `up.sh` (serve or download it, create its credentials, seed it,
record its URL and token in `run/env`) plus its section in the reader-hub configuration and its
helpers in `stack.py`.
