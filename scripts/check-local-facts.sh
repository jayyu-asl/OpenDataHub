#!/usr/bin/env bash
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

fail() {
	printf '\n✗ %s\n' "$1" >&2
	exit 1
}

patterns="$(mktemp)"
trap 'rm -f "$patterns"' EXIT

cat >"$patterns" <<'PATTERNS'
(^|[^0-9])10\.[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}
(^|[^0-9])172\.(1[6-9]|2[0-9]|3[01])\.[0-9]{1,3}\.[0-9]{1,3}
(^|[^0-9])192\.168\.[0-9]{1,3}\.[0-9]{1,3}
@(qq|163|126|gmail|outlook|hotmail|foxmail|sina|yeah|aliyun|icloud)\.
-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----
ghp_[A-Za-z0-9]{20,}
github_pat_[A-Za-z0-9_]{20,}
AKIA[A-Z0-9]{16}
xox[baprs]-[A-Za-z0-9-]{10,}
PATTERNS

if [ -f .local-facts ]; then
	grep -v '^[[:space:]]*\(#\|$\)' .local-facts >>"$patterns" || true
fi

ignored="$(git ls-files -z | git check-ignore -z --no-index --stdin | tr '\0' '\n' || true)"
[ -z "$ignored" ] ||
	fail "a tracked file is on the ignore list: it carries developer-only facts but a clone still gets it
$ignored
Untrack it: git rm --cached <path>"

status=0
hits="$(git grep -nI --full-name -E -f "$patterns" -- .)" || status=$?
[ "$status" -le 1 ] ||
	fail 'the local-facts patterns are not valid extended regular expressions: fix scripts/check-local-facts.sh or .local-facts'
[ "$status" -eq 1 ] || fail "a tracked file carries a local or personal fact:
$hits
Move the hostname, port, credential or machine detail out of the repository: reword the text, or keep it in a gitignored file such as docs/agents/test-environment.md. Add the pattern to .local-facts, not to a document. A mention that is general rather than a deployment's - an address range in a specification - takes a narrower rule in scripts/check-local-facts.sh, in the same change."
