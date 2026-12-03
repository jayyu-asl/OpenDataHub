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

run_worktrees() {
	echo '== worktree placement'
	local main allowed path bad=0
	main="$(git worktree list --porcelain | sed -n 's/^worktree //p' | head -1)"
	allowed="$main/.worktrees/"
	while IFS= read -r path; do
		[ -n "$path" ] || continue
		[ "$path" = "$main" ] && continue
		[ -d "$path" ] || continue
		case "$path/" in
		"$allowed"*) continue ;;
		esac
		printf 'linked worktree outside %s: %s\n' "$allowed" "$path" >&2
		bad=1
	done < <(git worktree list --porcelain | sed -n 's/^worktree //p')
	[ "$bad" -eq 0 ] ||
		fail "worktrees live under .worktrees/: git worktree remove <path>, then git worktree add .worktrees/<name> <branch>"
}

run_go() {
	echo '== go build'
	go build ./... ||
		fail 'go build failed: fix the build before running the gates again'
	echo '== go vet'
	go vet ./... ||
		fail 'go vet failed'
	echo '== go test'
	go test ./... ||
		fail 'go test failed: the contract is not green'
}

steps=("$@")
if [ ${#steps[@]} -eq 0 ]; then
	steps=(comments adr worktrees go)
fi

for step in "${steps[@]}"; do
	case "$step" in
	comments) run_comments ;;
	adr) run_adr ;;
	worktrees) run_worktrees ;;
	go) run_go ;;
	*) fail "unknown gate: $step (available: comments adr worktrees go)" ;;
	esac
done
