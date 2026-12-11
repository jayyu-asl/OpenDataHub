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

run_local_facts() {
	echo '== local facts'
	bash scripts/check-local-facts.sh ||
		fail 'a local or personal fact is in a tracked file: reword it, or move the fact outside the repository'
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

	echo '== worktree and branch state'
	local base head commit branch dead=0 merged unmerged
	base=main
	git rev-parse --verify --quiet "refs/heads/$base" >/dev/null ||
		base="$(git -C "$main" rev-parse --abbrev-ref HEAD 2>/dev/null || true)"
	[ -n "$base" ] && [ "$base" != HEAD ] || return 0
	head="$(git symbolic-ref --short -q HEAD || true)"
	while IFS= read -r path; do
		[ -n "$path" ] || continue
		[ "$path" = "$main" ] && continue
		[ -d "$path" ] || continue
		commit="$(git -C "$path" rev-parse --verify --quiet HEAD || true)"
		[ -n "$commit" ] || continue
		git merge-base --is-ancestor "$commit" "$base" 2>/dev/null || continue
		branch="$(git -C "$path" rev-parse --abbrev-ref HEAD 2>/dev/null || true)"
		printf 'linked worktree holds nothing %s does not: %s (%s)\n' "$base" "$path" "${branch:-detached}" >&2
		dead=1
	done < <(git worktree list --porcelain | sed -n 's/^worktree //p')
	[ "$dead" -eq 0 ] ||
		fail "a linked worktree holds nothing $base does not: git worktree remove <path>, and delete its branch if it has one"

	merged="$(git for-each-ref --merged "$base" --format='%(refname:short)' refs/heads |
		grep -vx -e "$base" -e "$head" || true)"
	[ -z "$merged" ] || printf 'branches already in %s, safe to delete: %s\n' "$base" "$(printf '%s ' $merged)"
	unmerged="$(git for-each-ref --no-merged "$base" --format='%(refname:short)' refs/heads |
		grep -vx -e "$base" -e "$head" || true)"
	[ -z "$unmerged" ] || printf 'branches not in %s yet: %s\n' "$base" "$(printf '%s ' $unmerged)"
}

run_go() {
	echo '== gofmt'
	unformatted="$(git ls-files -z --cached --others --exclude-standard -- '*.go' | xargs -0 -r gofmt -l)"
	[ -z "$unformatted" ] ||
		fail "gofmt wants to rewrite: ${unformatted//$'\n'/ }; run gofmt -w on those files"

	echo '== go build'
	go build ./... ||
		fail 'go build failed: fix the build before running the gates again'
	echo '== go vet'
	go vet ./... ||
		fail 'go vet failed'
	echo '== go test'
	go test -timeout 30m ./... ||
		fail 'go test failed: the contract is not green'
}

steps=("$@")
if [ ${#steps[@]} -eq 0 ]; then
	steps=(comments adr local-facts worktrees go)
fi

for step in "${steps[@]}"; do
	case "$step" in
	comments) run_comments ;;
	adr) run_adr ;;
	local-facts) run_local_facts ;;
	worktrees) run_worktrees ;;
	go) run_go ;;
	*) fail "unknown gate: $step (available: comments adr local-facts worktrees go)" ;;
	esac
done
