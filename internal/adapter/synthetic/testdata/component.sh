#!/bin/sh
set -eu

verb="${1:-}"
instance="${2:-}"
root="$(cd -- "$(dirname -- "$0")/../.." && pwd)"
state="$root/state/$instance"
installed="$state/installed"
config="$state/config"
serving="$state/serving"
admitting="$state/admitting"

refuse() {
	printf '%s\n' "$1" >&2
	exit "$2"
}

case "$verb" in
install)
	mkdir -p "$state"
	: >"$installed"
	printf 'installed\n'
	;;
configure)
	if [ ! -f "$installed" ]; then
		refuse not_installed 3
	fi
	mkdir -p "$state"
	requested="$state/requested"
	cat >"$requested"
	if [ -f "$config" ] && cmp -s "$requested" "$config"; then
		rewrite=unchanged
	else
		mv "$requested" "$config"
		rewrite=rewritten
	fi
	printf 'configured %s %s\n' "$(cksum <"$config" | cut -d' ' -f1)" "$rewrite"
	;;
serve)
	if [ ! -f "$installed" ]; then
		refuse not_installed 3
	fi
	: >"$admitting"
	: >"$serving"
	printf 'serving\n'
	;;
observe)
	if [ -f "$installed" ] && [ -f "$serving" ]; then
		printf 'serving\n'
	else
		printf 'stopped\n'
	fi
	;;
drain)
	if [ ! -f "$installed" ]; then
		refuse not_installed 3
	fi
	rm -f "$admitting" "$serving"
	if [ -f "$serving" ]; then
		refuse still_serving 4
	fi
	if [ -f "$admitting" ]; then
		refuse still_admitting 5
	fi
	printf 'drained\n'
	;;
change)
	if [ ! -f "$config" ]; then
		refuse not_configured 6
	fi
	: >"$admitting"
	: >"$serving"
	printf 'serving\n'
	;;
adopt)
	if [ ! -f "$installed" ]; then
		refuse not_installed 3
	fi
	: >"$admitting"
	: >"$serving"
	printf 'serving\n'
	;;
offboard)
	rm -rf "$state"
	printf 'absent\n'
	;;
snapshot)
	printf 'snapshot %s\n' "$instance"
	;;
*)
	refuse unknown_verb 2
	;;
esac
