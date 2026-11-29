#!/usr/bin/env bash
# Stops the local stack and removes run/.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
run=$here/run
[[ -e $run ]] || exit 0
# Whether pid is one of the stack's processes: every one of them names a path under dev/stack/
# in its command line. A recycled PID that is not ours is left alone.
ours() { [[ -r /proc/$1/cmdline ]] && tr '\0' ' ' <"/proc/$1/cmdline" | grep -qF "$here/"; }
pids=$(grep '_PID=' "$run/env" 2>/dev/null | cut -d= -f2 || true)
mine=()
# The poller first (recorded last), so no cycle starts while the others stop.
for pid in $(tac <<<"$pids"); do
	if ours "$pid"; then
		mine+=("$pid")
		pkill -TERM -P "$pid" 2>/dev/null || true
		kill -TERM "$pid" 2>/dev/null || true
	fi
done
deadline=$((SECONDS + 10))
for pid in "${mine[@]}"; do
	while kill -0 "$pid" 2>/dev/null; do
		if ((SECONDS >= deadline)); then
			kill -KILL "$pid" 2>/dev/null || true
			break
		fi
		sleep 0.1
	done
done
# A container left behind by a docker run client that died without stopping it (killed above).
if command -v docker >/dev/null; then
	{ docker ps -aq --filter "label=stack=$here/" || true; } | xargs -r docker rm -f >/dev/null
fi
rm -rf "$run"
echo "Stack down"
