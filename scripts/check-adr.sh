#!/usr/bin/env bash
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

shopt -s nullglob

fail=0
sources=(docs/adr/ GLOSSARY.md PRD.md docs/agents/ AGENTS.md)

for f in docs/adr/*.md; do
	lines="$(grep -cE '^- Status:' "$f" || true)"
	if [ "$lines" != "1" ]; then
		printf 'exactly one status line required: %s (found %s)\n' "$f" "$lines" >&2
		fail=1
		continue
	fi
	status="$(grep -m1 '^- Status:' "$f" | sed 's/^- Status: *//')"
	value="${status%%(*}"
	value="${value%"${value##*[! ]}"}"
	if [ "$value" = "accepted" ] || [ "$value" = "deprecated" ] || [ "$value" = "partially superseded" ] ||
		printf '%s' "$value" | grep -qE '^superseded by ADR-[0-9]{4}$'; then
		:
	else
		printf 'status value not in the enum: %s → %s (allowed: accepted, deprecated, partially superseded, superseded by ADR-NNNN)\n' "$f" "$value" >&2
		fail=1
		continue
	fi
	if [ "$value" = "partially superseded" ] && ! printf '%s' "$status" | grep -qE 'ADR-[0-9]{4}'; then
		printf 'partially superseded must name the amending ADR in its parenthetical: %s\n' "$f" >&2
		fail=1
	fi
	if grep -qiE '\boverturns?\b' "$f"; then
		printf 'ADRs do not say "overturn": compare with "conflicts with ADR-NNNN decision M", and record an actual supersession in the status line (superseded by / partially superseded): %s\n' "$f" >&2
		grep -niE '\boverturns?\b' "$f" | sed 's/^/  /' >&2
		fail=1
	fi
done

refs=""
for source in "${sources[@]}"; do
	[ -e "$source" ] || continue
	refs+="$(grep -rhoE 'ADR-[0-9]{4}' "$source" || true)"$'\n'
done

for n in $(printf '%s' "$refs" | sed 's/ADR-//' | sort -u); do
	if ! compgen -G "docs/adr/${n}-*.md" >/dev/null; then
		printf 'reference to a missing ADR-%s:\n' "$n" >&2
		grep -rl "ADR-${n}" "${sources[@]}" 2>/dev/null | sed 's/^/  /' >&2
		fail=1
	fi
done

exit "$fail"
