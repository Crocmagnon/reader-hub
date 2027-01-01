# Local stack

Real sources and reader-hub on local ports, for clients' integration tests and manual runs.
The clients' CI starts it for their end-to-end scenarios; this repository's CI runs those scenarios
too (`.github/workflows/client-scenarios.yml`), on changes that may break a client.

```sh
dev/stack/up.sh     # starts everything, writes dev/stack/run/env
dev/stack/down.sh   # stops everything, removes dev/stack/run/
```

Everything of one stack lives in one directory, `dev/stack/run` unless `STACK_RUN` names another
(a relative path is taken from the current directory; no spaces or quotes in it). Give the same
`STACK_RUN` to `up.sh`, `down.sh` and `stack.py`: stacks in different directories run side by side.
Only `.cache/` and the port reservations are shared. Below, `run/` is that directory.

```sh
STACK_RUN=/some/dir dev/stack/up.sh
STACK_RUN=/some/dir dev/stack/stack.py hub count
STACK_RUN=/some/dir dev/stack/down.sh   # refuses a directory without an env file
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
  `stack=<the stack's directory>/` so `down.sh` removes only this stack's containers.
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
- devauth (`devauth/`, built from this working tree), the web UI's front: TLS with a self-signed
  certificate generated per run (`run/web-cert.pem`, for `localhost`, `127.0.0.1` and `::1`), a
  reverse proxy to `serve`, and a fake OIDC issuer under `/oidc` that logs every visitor in as
  `dev` without asking (it checks neither client credentials nor PKCE). reader-hub's `web` section
  points at it, the user `dev` has the login `dev`, and `serve` runs with `SSL_CERT_FILE` on the
  certificate to reach the issuer. The device API stays on `READER_HUB_URL` in plain HTTP; it is
  also served through devauth.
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

  `KOBO_RELEASE_DIR=<dir>` does the same for reader-kobo: the directory's
  `reader-kobo-<version>-kobo.zip` and `SHA256SUMS` become `Crocmagnon/reader-kobo`'s latest release
  (tag `kobo-<version>`), offered on `?board=kobo`. Both can be set at once. The first check of
  each board answers 503 while reader-hub downloads the package: check again.

Every port is picked free at startup between 20000 and 32767 and reserved in
`~/.cache/reader-hub-stack-ports/`, shared by all the user's stacks, until `down.sh` (or until the
stack's directory is gone). devauth's is not with `WEB_PORT=<port>` (a stable URL to bookmark).
`up.sh` refuses to start while `run/` exists; logs are
in `run/*.log` while the stack runs.

## `run/env`

Shell-sourceable `KEY=value` lines: `ARTICLES_URL`, `READECK_URL`, `READECK_USER`,
`READECK_PASSWORD`, `READECK_TOKEN`, `MINIFLUX_URL`, `MINIFLUX_USER`, `MINIFLUX_PASSWORD`,
`MINIFLUX_TOKEN`, `BOOKORBIT_URL`, `BOOKORBIT_USER`, `BOOKORBIT_PASSWORD`, `BOOKORBIT_TOKEN` (the
API key), `READER_HUB_URL`, `READER_HUB_TOKEN` (the device's), `WEB_URL` (devauth's origin), `WEB_CERT`
(its certificate), `GITHUB_URL` (with
`FIRMWARE_RELEASE_DIR` or `KOBO_RELEASE_DIR`) and the `*_PID` of each process
(`POSTGRES_PID` and `BOOKORBIT_PID` are the attached `docker run`s). `up.sh` also prints the
`[reader-hub]` section of a Kobo `Settings.toml`.

## Web UI

`up.sh` prints the web UI's URL, `$WEB_URL/web/`. In a browser, accept the self-signed certificate:
the page then goes through the login on its own and lands logged in as `dev`, with no password.
Each run makes a new certificate, so the browser warns again after every `up.sh`. The page shown
after adding a device gives `WEB_URL` as the server's address (the configuration wants an https
`device_url`): a device or an emulator uses `READER_HUB_URL` instead. From a script:

```sh
. dev/stack/run/env
curl -s --cacert "$WEB_CERT" -c jar -b jar -L -o /dev/null "$WEB_URL/web/login"
curl -s --cacert "$WEB_CERT" -c jar -b jar "$WEB_URL/web/config"
```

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
