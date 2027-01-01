#!/usr/bin/env bash
#
# Runs the tests of internal/api in parts that run at the same time.
#
# These tests mostly wait on timers and use little CPU. One after the other
# they take about 10 minutes with the race detector on a CI runner, and
# "go test" stops a package after 10 minutes. Each part is a process of its
# own, so tests in different parts share no memory.
#
# Usage: scripts/go-test-api-parts.sh [flags for "go test -c", such as -race]
#   API_TEST_PARTS   number of parts (default 8)

set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../internal/api"

parts="${API_TEST_PARTS:-8}"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

go test -c "$@" -o "$tmp/api.test" .
# A test is on the list as soon as it exists, so a new one cannot be missed.
"$tmp/api.test" -test.list '.*' > "$tmp/all"
total="$(wc -l < "$tmp/all")"
if [[ "$total" -eq 0 ]]; then
    echo "no tests found in internal/api" >&2
    exit 1
fi

# All parts together have to fit in the 16 GB of a CI runner. With the race
# detector they need more than 12, so Go collects its garbage earlier.
export GOMEMLIMIT="${GOMEMLIMIT:-1GiB}"

pids=()
for ((i = 0; i < parts; i++)); do
    # Every parts-th test, so that tests of one file, which often take about
    # the same time, go to different parts.
    names="$(awk -v n="$parts" -v i="$i" 'NR % n == i' "$tmp/all" | paste -sd'|')"
    [[ -n "$names" ]] || continue
    "$tmp/api.test" -test.timeout=10m -test.v -test.run "^(${names})\$" > "$tmp/$i.log" 2>&1 &
    pids[i]=$!
done

failed=0
for i in "${!pids[@]}"; do
    if ! wait "${pids[i]}"; then
        failed=1
        echo "=== part $i failed ==="
        # Without the output of the tests that passed, unless the whole part
        # stopped early.
        if grep -q '^--- FAIL' "$tmp/$i.log"; then
            awk '/^=== RUN/ { text = "" } { text = text $0 "\n" } /^--- FAIL/ { bad = 1 }
                 /^--- / { if ($2 == "FAIL:") printf "%s", text; text = "" }' "$tmp/$i.log"
        else
            tail -n 300 "$tmp/$i.log"
        fi
    fi
done

ran="$(cat "$tmp"/*.log | grep -cE '^--- (PASS|FAIL|SKIP): ' || true)"
echo "internal/api: $ran of $total tests ran, in ${#pids[@]} parts"
if [[ "$ran" -ne "$total" ]]; then
    failed=1
fi
exit "$failed"
