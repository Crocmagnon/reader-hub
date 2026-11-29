#!/usr/bin/env bash
# Starts the local stack (real sources + reader-hub) and writes run/env. See README.md.
set -euo pipefail
umask 077 # run/ holds throwaway credentials

READECK_VERSION=0.23.6
# From codeberg.org/readeck/readeck/releases/download/0.23.6/readeck-0.23.6-linux-amd64.sha256
READECK_SHA256=247d8f8c8423c7103df3838660ca2e2405f9ed961391c5318286b25935cca038
POLL_EVERY=2 # seconds between reader-hub poll cycles (systemd's timer in production)

here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
cache=$here/.cache
run=$here/run
env=$run/env
stack() { python3 "$here/stack.py" "$@"; }
free_port() { python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }
secret() { python3 -c 'import secrets; print(secrets.token_urlsafe(24))'; }
record() { echo "$1=$2" >>"$env"; }
# Runs a command in the background, logging to run/<name>.log, and records its PID.
start() {
	local name=$1
	shift
	"$@" </dev/null >"$run/$name.log" 2>&1 &
	record "${name^^}_PID" $!
}

if [[ -e $run ]]; then
	echo "$run exists: the stack is running or was not stopped; run $here/down.sh first" >&2
	exit 1
fi
mkdir -p "$cache" "$run"
on_error() {
	echo "up.sh failed; last log lines:" >&2
	tail -n 20 "$run"/*.log >&2 || true
	"$here/down.sh"
}
trap on_error ERR
trap 'on_error; exit 1' INT TERM

# --- Test articles, served locally for the sources to fetch.
articles_port=$(free_port)
start articles python3 -m http.server --bind 127.0.0.1 --directory "$here/articles" "$articles_port"
ARTICLES_URL=http://127.0.0.1:$articles_port
record ARTICLES_URL "$ARTICLES_URL"
stack wait-url "$ARTICLES_URL/"

# --- Readeck: one user, an API token, the articles as bookmarks.
readeck=$cache/readeck-$READECK_VERSION
if [[ ! -x $readeck ]]; then
	curl -fsSL --max-time 300 -o "$readeck.part" \
		"https://codeberg.org/readeck/readeck/releases/download/$READECK_VERSION/readeck-$READECK_VERSION-linux-amd64"
	echo "$READECK_SHA256  $readeck.part" | sha256sum -c --quiet
	chmod +x "$readeck.part"
	mv "$readeck.part" "$readeck"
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

# --- reader-hub, built from this working tree.
(cd "$repo" && go build -o "$run/reader-hub" ./cmd/reader-hub)
hub_port=$(free_port)
echo "$READECK_TOKEN" >"$run/readeck-token"
cat >"$run/config.json" <<EOF
{
  "listen": "127.0.0.1:$hub_port",
  "state_dir": "$run/hub-state",
  "users": [{
    "id": "dev",
    "readeck": {"url": "$READECK_URL", "token_file": "$run/readeck-token"},
    "libraries": [{"id": "readeck", "name": "Readeck", "sources": ["readeck"], "status": "not_read",
      "sort": [{"field": "added", "desc": true}]}]
  }]
}
EOF
export READER_HUB_CONFIG=$run/config.json
"$run/reader-hub" poll 2>"$run/first-poll.log" # the first import, before the timer loop
start reader_hub "$run/reader-hub" serve
start poller bash -c "while :; do '$run/reader-hub' poll; sleep $POLL_EVERY; done"
READER_HUB_URL=http://127.0.0.1:$hub_port
record READER_HUB_URL "$READER_HUB_URL"
READER_HUB_TOKEN=$("$run/reader-hub" device-add --user dev --name dev --client kobo 2>/dev/null)
record READER_HUB_TOKEN "$READER_HUB_TOKEN"
stack wait-url "$READER_HUB_URL/"
count=$(stack hub count)
if [[ $count != "${#articles[@]}" ]]; then
	echo "reader-hub lists $count documents, expected ${#articles[@]}" >&2
	false
fi

trap - ERR INT TERM
echo "Stack up; environment in $env"
echo
echo "# Settings.toml"
echo "[reader-hub]"
echo "url = \"$READER_HUB_URL\""
echo "token = \"$READER_HUB_TOKEN\""
