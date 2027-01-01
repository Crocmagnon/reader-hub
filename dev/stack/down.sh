#!/usr/bin/env bash
# Stops the local stack and removes run/, or $STACK_RUN.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
run=$here/run
[[ -z ${STACK_RUN:-} ]] || run=$(realpath -m -- "$STACK_RUN")
[[ -e $run ]] || exit 0
if [[ ! -f $run/env ]]; then
	echo "$run has no env file: not a stack, nothing removed" >&2
	exit 1
fi
# Whether pid is one of the stack's processes: every one of them names the stack's directory in its
# command line, except Miniflux, which only names its binary under dev/stack/.cache/. A recycled PID
# that is not ours is left alone.
ours() { [[ -r /proc/$1/cmdline ]] && tr '\0' ' ' <"/proc/$1/cmdline" | grep -qF -e dev/stack/ -e "$run/"; }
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
	containers() { docker ps -aq --filter "label=stack=$run/" || true; }
	# docker rm fails on a container that --rm is already removing: what counts is that none is left.
	for _ in {1..50}; do
		ids=$(containers)
		[[ -n $ids ]] || break
		xargs docker rm -f <<<"$ids" >/dev/null 2>&1 || true
		sleep 0.2
	done
	if [[ -n $(containers) ]]; then
		echo "containers of $run are still there: run down.sh again" >&2
		exit 1
	fi
fi
python3 "$here/stack.py" release-ports
rm -rf "$run"
echo "Stack down"
