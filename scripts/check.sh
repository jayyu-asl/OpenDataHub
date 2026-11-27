#!/usr/bin/env bash
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

fail() {
	printf '\n✗ %s\n' "$1" >&2
	exit 1
}

run_comments() {
	echo '== comment ratchet'
	node scripts/check-comments.mjs ||
		fail 'comments are not allowed in code: delete the new ones; tighten the baseline with node scripts/check-comments.mjs --prune'
}

run_adr() {
	echo '== ADR dates'
	bash scripts/check-adr-dates.sh ||
		fail 'ADR date is wrong: a new ADR carries today (date +%F), an existing one matches its first commit'
	echo '== ADR status and references'
	bash scripts/check-adr.sh ||
		fail 'ADR status line or reference is invalid: one of the four statuses, exactly one per file, every ADR-NNNN resolves'
}

steps=("$@")
if [ ${#steps[@]} -eq 0 ]; then
	steps=(comments adr)
fi

for step in "${steps[@]}"; do
	case "$step" in
	comments) run_comments ;;
	adr) run_adr ;;
	*) fail "unknown gate: $step (available: comments adr)" ;;
	esac
done
