#!/usr/bin/env bash
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

directory="${ODH_COVERAGE_DIR:-$(mktemp -d "${TMPDIR:-/tmp}/odh-coverage.XXXXXX")}"
counters="$directory/counters"
merged="$directory/merged"
profile="$directory/coverage.out"

mkdir -p "$counters" "$merged"

export ODH_COVERAGE_DIR="$counters"

packages=("$@")
if [ ${#packages[@]} -eq 0 ]; then
	packages=(./...)
fi

go test -count=1 -cover "${packages[@]}" -args -test.gocoverdir="$counters"

go tool covdata merge -i "$counters" -o "$merged"
go tool covdata textfmt -i "$merged" -o "$profile"

printf '\n== coverage by package, test binaries and child processes\n'
go tool covdata percent -i "$merged"
printf '\nprofile: %s\n' "$profile"
