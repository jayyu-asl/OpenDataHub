#!/usr/bin/env bash
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

shopt -s nullglob

fail=0
today="$(date +%F)"

for f in docs/adr/*.md; do
	stated="$(grep -m1 -oE '^- Date: [0-9]{4}-[0-9]{2}-[0-9]{2}$' "$f" | sed 's/^- Date: *//' || true)"
	if [ -z "$stated" ]; then
		echo "missing date line: $f" >&2
		fail=1
		continue
	fi
	first="$(git log --diff-filter=A --date=short --format=%ad -- "$f" | tail -1)"
	if [ -z "$first" ]; then
		if [ "$stated" != "$today" ]; then
			echo "a new ADR carries today's date: $f says $stated, today is $today (take it from date +%F)" >&2
			fail=1
		fi
		continue
	fi
	if [ "$stated" != "$first" ]; then
		echo "date does not match the first commit: $f says $stated, the first commit is $first (changing the header is changing the record; confirm the decision date first)" >&2
		fail=1
	fi
done

exit "$fail"
