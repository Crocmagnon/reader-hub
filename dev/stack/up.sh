#!/usr/bin/env bash
# Starts the local stack (real sources + reader-hub) and writes run/env, or $STACK_RUN/env. See
# README.md.
set -euo pipefail
umask 077 # run/ holds throwaway credentials

READECK_VERSION=0.23.6
# From codeberg.org/readeck/readeck/releases/download/0.23.6/readeck-0.23.6-linux-amd64.sha256
READECK_SHA256=247d8f8c8423c7103df3838660ca2e2405f9ed961391c5318286b25935cca038
MINIFLUX_VERSION=2.3.5
# From github.com/miniflux/v2/releases/download/2.3.5/miniflux-linux-amd64.sha256
MINIFLUX_SHA256=19cddcf53c9a052ee5c1855b4204b53719f89a51143f69f1a264388e98e08cfd
BOOKORBIT_VERSION=3.9.0
# BookOrbit's compose image (postgres:18 with pgvector), shared by Miniflux and BookOrbit.
POSTGRES_IMAGE=pgvector/pgvector:pg18
POLL_EVERY=2 # seconds between reader-hub poll cycles (systemd's timer in production)

here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
cache=$here/.cache
run=$here/run
# Absolute for docker -v, and spelled the same as in down.sh, which finds the stack's processes and
# containers by this path.
if [[ -n ${STACK_RUN:-} ]]; then
	run=$(realpath -m -- "$STACK_RUN")
	export STACK_RUN=$run
fi
env=$run/env
stack() { python3 "$here/stack.py" "$@"; }
free_port() { python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }
# A letter first: a secret starting with - was once read as an option (BookOrbit's node: bad option).
secret() { python3 -c 'import secrets; print("s" + secrets.token_urlsafe(24))'; }
record() { echo "$1=$2" >>"$env"; }
# Runs a command in the background, logging to run/<name>.log, and records its PID.
start() {
	local name=$1
	shift
	"$@" </dev/null >"$run/$name.log" 2>&1 &
	record "${name^^}_PID" $!
}

if [[ -e $run ]]; then
	echo "$run exists: the stack is running or was not stopped; run ${STACK_RUN:+STACK_RUN=$run }$here/down.sh first" >&2
	exit 1
fi
mkdir -p "$cache" "$run"
: >"$env" # down.sh only removes a directory that holds it
on_error() {
	trap '' INT TERM # inherited by down.sh: a second Ctrl-C must not cut the cleanup short
	echo "up.sh failed; last log lines:" >&2
	tail -n 20 "$run"/*.log >&2 || true
	rm -f "$cache"/*".$$.part"
	"$here/down.sh"
}
# EXIT, not ERR: an ERR trap does not run when set -e exits from inside a function such as stack().
trap on_error EXIT
trap 'exit 1' INT TERM

# --- Test articles and their RSS feed, served locally for the sources to fetch: a copy of
# articles/ plus feed.xml, from run/www/.
articles_port=$(free_port)
ARTICLES_URL=http://127.0.0.1:$articles_port
cp -r "$here/articles" "$run/www"
stack feed "$here/feed.xml.tmpl" "$here/articles" "$ARTICLES_URL" >"$run/www/feed.xml"
start articles python3 -m http.server --bind 127.0.0.1 --directory "$run/www" "$articles_port"
record ARTICLES_URL "$ARTICLES_URL"
stack wait-url "$ARTICLES_URL/"

# --- Readeck: one user, an API token, the articles as bookmarks.
readeck=$cache/readeck-$READECK_VERSION
if [[ ! -x $readeck ]]; then
	part=$readeck.$$.part # another stack may be downloading it too
	curl -fsSL --max-time 300 -o "$part" \
		"https://codeberg.org/readeck/readeck/releases/download/$READECK_VERSION/readeck-$READECK_VERSION-linux-amd64"
	echo "$READECK_SHA256  $part" | sha256sum -c --quiet
	chmod +x "$part"
	mv "$part" "$readeck"
fi
readeck_port=$(free_port)
mkdir -p "$run/readeck"
sed -e "s|@SECRET_KEY@|$(secret)|" -e "s|@DATA_DIR@|$run/readeck|" -e "s|@PORT@|$readeck_port|" \
	"$here/readeck.toml.tmpl" >"$run/readeck.toml"
READECK_URL=http://127.0.0.1:$readeck_port
READECK_USER=dev
READECK_PASSWORD=$(secret)
record READECK_URL "$READECK_URL"
record READECK_USER "$READECK_USER"
record READECK_PASSWORD "$READECK_PASSWORD"
"$readeck" user -config "$run/readeck.toml" -u "$READECK_USER" -p "$READECK_PASSWORD" \
	-email dev@example.invalid -group admin >"$run/readeck-user.log" 2>&1
start readeck "$readeck" serve -config "$run/readeck.toml"
stack wait-url "$READECK_URL/api/info"
READECK_TOKEN=$(stack readeck token "$READECK_URL" "$READECK_USER" "$READECK_PASSWORD")
record READECK_TOKEN "$READECK_TOKEN"
articles=("$here"/articles/*.html)
for a in "${articles[@]}"; do
	stack readeck add "$ARTICLES_URL/$(basename "$a")" >/dev/null
done

# --- PostgreSQL (in Docker), for Miniflux and BookOrbit.
pg_port=$(free_port)
pg_password=$(secret)
pg_container=reader-hub-dev-pg-$pg_port
# PostgreSQL 18 images keep their data under /var/lib/postgresql/18/: the tmpfs is its parent.
# Attached: docker run forwards down.sh's SIGTERM, and --rm removes the container. The label puts
# $run/ in the command line, for down.sh's ours check (and its leftover-container sweep).
start postgres docker run --rm --name "$pg_container" --label "stack=$run/" \
	-p "127.0.0.1:$pg_port:5432" --tmpfs /var/lib/postgresql \
	-e POSTGRES_PASSWORD="$pg_password" "$POSTGRES_IMAGE"
# Over TCP: the image's init server listens on the socket only, then restarts.
for _ in {1..120}; do
	docker exec "$pg_container" pg_isready -q -h 127.0.0.1 2>/dev/null && break
	sleep 0.5
done
docker exec "$pg_container" pg_isready -q -h 127.0.0.1

# --- Miniflux: one user, an API key, the articles' feed.
miniflux=$cache/miniflux-$MINIFLUX_VERSION
if [[ ! -x $miniflux ]]; then
	part=$miniflux.$$.part # another stack may be downloading it too
	curl -fsSL --max-time 300 -o "$part" \
		"https://github.com/miniflux/v2/releases/download/$MINIFLUX_VERSION/miniflux-linux-amd64"
	echo "$MINIFLUX_SHA256  $part" | sha256sum -c --quiet
	chmod +x "$part"
	mv "$part" "$miniflux"
fi
miniflux_port=$(free_port)
MINIFLUX_URL=http://127.0.0.1:$miniflux_port
MINIFLUX_USER=dev
MINIFLUX_PASSWORD=$(secret)
record MINIFLUX_URL "$MINIFLUX_URL"
record MINIFLUX_USER "$MINIFLUX_USER"
record MINIFLUX_PASSWORD "$MINIFLUX_PASSWORD"
# BASE_URL says localhost while reader-hub dials 127.0.0.1, as on srv-1 (public URL vs local
# one): the media proxy URLs in entries are under BASE_URL, and public_url maps them back.
start miniflux env DATABASE_URL="postgres://postgres:$pg_password@127.0.0.1:$pg_port/postgres?sslmode=disable" \
	RUN_MIGRATIONS=1 CREATE_ADMIN=1 ADMIN_USERNAME="$MINIFLUX_USER" ADMIN_PASSWORD="$MINIFLUX_PASSWORD" \
	LISTEN_ADDR="127.0.0.1:$miniflux_port" BASE_URL="http://localhost:$miniflux_port/" \
	FETCHER_ALLOW_PRIVATE_NETWORKS=1 MEDIA_PROXY_MODE=all "$miniflux"
stack wait-url "$MINIFLUX_URL/healthcheck"
MINIFLUX_TOKEN=$(stack miniflux key "$MINIFLUX_URL" "$MINIFLUX_USER" "$MINIFLUX_PASSWORD")
record MINIFLUX_TOKEN "$MINIFLUX_TOKEN"
miniflux_api() { curl -fsS -H "X-Auth-Token: $MINIFLUX_TOKEN" -H 'Content-Type: application/json' "$@"; }
category_id=$(miniflux_api -d '{"title":"tech"}' "$MINIFLUX_URL/v1/categories" | python3 -c 'import json, sys; print(json.load(sys.stdin)["id"])')
miniflux_api -d "{\"feed_url\":\"$ARTICLES_URL/feed.xml\",\"category_id\":$category_id}" "$MINIFLUX_URL/v1/feeds" >/dev/null
for _ in {1..60}; do
	(($(stack miniflux entries | wc -l) == ${#articles[@]})) && break
	sleep 0.5
done
entries=$(stack miniflux entries | wc -l)
if ((entries != ${#articles[@]})); then
	echo "Miniflux lists $entries entries, expected ${#articles[@]}" >&2
	false
fi

# --- BookOrbit (in Docker): two EPUBs built from the articles, one folder per book (libraries
# default to book_per_folder, as on srv-1), the owner, a library on them, an API key.
mkdir -p "$run/books/three-stories" "$run/books/the-orchard"
stack epub "$run/books/three-stories/three-stories.epub" "Three Stories" "Reader Hub" en "${articles[@]}"
stack epub "$run/books/the-orchard/the-orchard.epub" "The Orchard" "Tomas Ferrand" fr "$here/articles/orchard.html"
docker exec "$pg_container" psql -q -U postgres -c 'CREATE DATABASE bookorbit'
bookorbit_port=$(free_port)
BOOKORBIT_URL=http://127.0.0.1:$bookorbit_port
BOOKORBIT_USER=dev
BOOKORBIT_PASSWORD=Dev1-$(secret) # BookOrbit wants an upper case letter, a lower case one and a digit
record BOOKORBIT_URL "$BOOKORBIT_URL"
record BOOKORBIT_USER "$BOOKORBIT_USER"
record BOOKORBIT_PASSWORD "$BOOKORBIT_PASSWORD"
setup_token=$(secret)
# Attached and labelled like PostgreSQL's. It migrates its database on start.
start bookorbit docker run --rm --name "reader-hub-dev-bookorbit-$bookorbit_port" --label "stack=$run/" \
	--network host -e HOST=127.0.0.1 -e PORT="$bookorbit_port" \
	-e POSTGRES_HOST=127.0.0.1 -e POSTGRES_PORT="$pg_port" -e POSTGRES_USER=postgres \
	-e POSTGRES_PASSWORD="$pg_password" -e POSTGRES_DB=bookorbit \
	-e JWT_SECRET="$(secret)" -e SETUP_BOOTSTRAP_TOKEN="$setup_token" -e APP_URL="$BOOKORBIT_URL" \
	-e PUID="$(id -u)" -e PGID="$(id -g)" -v "$run/books:/books" --tmpfs /data \
	"ghcr.io/bookorbit/bookorbit:$BOOKORBIT_VERSION"
for _ in {1..240}; do
	curl -fsS -o /dev/null "$BOOKORBIT_URL/api/v1/health" 2>/dev/null && break
	sleep 0.5
done
curl -fsS -o /dev/null "$BOOKORBIT_URL/api/v1/health"
BOOKORBIT_TOKEN=$(stack bookorbit seed "$BOOKORBIT_URL" "$setup_token" "$BOOKORBIT_USER" "$BOOKORBIT_PASSWORD")
record BOOKORBIT_TOKEN "$BOOKORBIT_TOKEN"
for _ in {1..120}; do # the library's first scan
	(($(stack bookorbit books | wc -l) == 2)) && break
	sleep 0.5
done
books=$(stack bookorbit books | wc -l)
if ((books != 2)); then
	echo "BookOrbit lists $books books, expected 2" >&2
	false
fi

# --- A fake GitHub, with FIRMWARE_RELEASE_DIR (X4 Pro) or KOBO_RELEASE_DIR only: that directory's
# image or package and SHA256SUMS as the fork's latest release, a static tree served from
# run/github/.
firmware_json=
if [[ -n ${FIRMWARE_RELEASE_DIR:-} || -n ${KOBO_RELEASE_DIR:-} ]]; then
	github_port=$(free_port)
	GITHUB_URL=http://127.0.0.1:$github_port
	sources=
	if [[ -n ${FIRMWARE_RELEASE_DIR:-} ]]; then
		stack github-release "$FIRMWARE_RELEASE_DIR" "$GITHUB_URL" "$run/github"
		sources+=", \"x4pro\": {\"repo\": \"Crocmagnon/reader-xteink\", \"tag_prefix\": \"xteink-\",
      \"asset\": \"reader-xteink-{version}-{board}.bin\"}"
	fi
	if [[ -n ${KOBO_RELEASE_DIR:-} ]]; then
		stack github-release "$KOBO_RELEASE_DIR" "$GITHUB_URL" "$run/github" kobo
		sources+=", \"kobo\": {\"repo\": \"Crocmagnon/reader-kobo\", \"tag_prefix\": \"kobo-\",
      \"asset\": \"reader-kobo-{version}-{board}.zip\", \"max_size\": \"64MiB\"}"
	fi
	start github python3 -m http.server --bind 127.0.0.1 --directory "$run/github" "$github_port"
	record GITHUB_URL "$GITHUB_URL"
	stack wait-url "$GITHUB_URL/"
	firmware_json="\"firmware\": {\"api_url\": \"$GITHUB_URL\"$sources},"
fi

# --- reader-hub, built from this working tree.
(cd "$repo" && go build -o "$run/reader-hub" ./cmd/reader-hub && go build -o "$run/devauth" ./dev/stack/devauth)
hub_port=$(free_port)
READER_HUB_URL=http://127.0.0.1:$hub_port

# --- devauth: the web UI's TLS front (a self-signed certificate) and its fake OIDC issuer, which
# logs the browser in as dev without asking. WEB_PORT pins its port, for a bookmark.
web_port=${WEB_PORT:-$(free_port)}
WEB_URL=https://localhost:$web_port
secret >"$run/oidc-client-secret" # devauth does not check it; serve wants one
start devauth "$run/devauth" -listen "127.0.0.1:$web_port" -url "$WEB_URL" -backend "$READER_HUB_URL" \
	-login dev -cert "$run/web-cert.pem"
for _ in {1..40}; do
	curl -fsS -o /dev/null --cacert "$run/web-cert.pem" "$WEB_URL/oidc/.well-known/openid-configuration" 2>/dev/null && break
	sleep 0.25
done
curl -fsS -o /dev/null --cacert "$run/web-cert.pem" "$WEB_URL/oidc/.well-known/openid-configuration"
record WEB_URL "$WEB_URL"
record WEB_CERT "$run/web-cert.pem"

echo "$READECK_TOKEN" >"$run/readeck-token"
echo "$MINIFLUX_TOKEN" >"$run/miniflux-token"
echo "$BOOKORBIT_TOKEN" >"$run/bookorbit-token"
cat >"$run/config.json" <<EOF
{
  "listen": "127.0.0.1:$hub_port",
  "state_dir": "$run/hub-state",
  $firmware_json
  "web": {"url": "$WEB_URL", "device_url": "$WEB_URL",
    "oidc": {"issuer": "$WEB_URL/oidc", "client_id": "reader-hub", "client_secret_file": "$run/oidc-client-secret"}},
  "users": [{
    "id": "dev",
    "login": "dev",
    "readeck": {"url": "$READECK_URL", "token_file": "$run/readeck-token"},
    "miniflux": {"url": "$MINIFLUX_URL", "token_file": "$run/miniflux-token",
      "public_url": "http://localhost:$miniflux_port/"},
    "bookorbit": {"url": "$BOOKORBIT_URL", "token_file": "$run/bookorbit-token"},
    "libraries": [{"id": "readeck", "name": "Readeck", "sources": ["readeck"], "status": "not_read",
      "sort": [{"field": "added", "desc": true}]},
      {"id": "flux", "name": "Flux", "sources": ["miniflux"], "status": "not_read",
      "sort": [{"field": "added", "desc": true}], "max_count": 2},
      {"id": "livres", "name": "Livres", "sources": ["bookorbit"], "status": "not_read",
      "sort": [{"field": "title"}]}]
  }]
}
EOF
export READER_HUB_CONFIG=$run/config.json
"$run/reader-hub" poll 2>"$run/first-poll.log" # the first import, before the timer loop
# SSL_CERT_FILE: serve trusts devauth's certificate, to reach the issuer (the system's
# certificate directories still count).
start reader_hub env SSL_CERT_FILE="$run/web-cert.pem" "$run/reader-hub" serve
start poller bash -c "while :; do '$run/reader-hub' poll; sleep $POLL_EVERY; done"
record READER_HUB_URL "$READER_HUB_URL"
READER_HUB_TOKEN=$("$run/reader-hub" device-add --user dev --name dev --client kobo 2>/dev/null)
record READER_HUB_TOKEN "$READER_HUB_TOKEN"
stack wait-url "$READER_HUB_URL/"
count=$(stack hub count)
expected=$((${#articles[@]} + 2 + 2)) # Readeck's, Flux's max_count, BookOrbit's books
if [[ $count != "$expected" ]]; then
	echo "reader-hub lists $count documents, expected $expected" >&2
	false
fi

trap - EXIT INT TERM
echo "Stack up; environment in $env"
echo "Web UI: $WEB_URL/web/ (self-signed certificate: accept it once; logs in as dev)"
echo
echo "# Settings.toml"
echo "[reader-hub]"
echo "url = \"$READER_HUB_URL\""
echo "token = \"$READER_HUB_TOKEN\""
