#!/usr/bin/env bash
# Stops the local stack and removes run/.
set -euo pipefail

run=$(cd "$(dirname "$0")" && pwd)/run
[[ -e $run ]] || exit 0
if [[ -f $run/env ]]; then
	pids=$(grep '_PID=' "$run/env" | cut -d= -f2)
	# The poller first, so no cycle starts while the others stop.
	for pid in $(tac <<<"$pids"); do
		pkill -TERM -P "$pid" 2>/dev/null || true
		kill -TERM "$pid" 2>/dev/null || true
	done
	for pid in $pids; do
		while kill -0 "$pid" 2>/dev/null; do sleep 0.1; done
	done
fi
rm -rf "$run"
echo "Stack down"
