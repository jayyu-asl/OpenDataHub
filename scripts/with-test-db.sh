#!/usr/bin/env bash
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

engine="${ODH_TEST_CONTAINER_ENGINE:-docker}"
suffix="$(od -An -tx1 -N4 /dev/urandom | tr -d ' \n')"
password="$(od -An -tx1 -N16 /dev/urandom | tr -d ' \n')"
network="odh-testdb-${suffix}"
postgres_name="odh-testdb-pg-${suffix}"
mysql_name="odh-testdb-my-${suffix}"

cleanup() {
	"$engine" rm -f "$postgres_name" "$mysql_name" >/dev/null 2>&1 || true
	"$engine" network rm "$network" >/dev/null 2>&1 || true
}
trap cleanup EXIT

"$engine" network create "$network" >/dev/null

"$engine" run -d --name "$postgres_name" --network "$network" -p 127.0.0.1::5432 \
	-e POSTGRES_USER=odh -e POSTGRES_PASSWORD="$password" -e POSTGRES_DB=odh \
	--tmpfs /var/lib/postgresql/data:rw,noexec,nosuid,size=1g \
	postgres:16-alpine -c fsync=off -c full_page_writes=off -c synchronous_commit=off >/dev/null

"$engine" run -d --name "$mysql_name" --network "$network" -p 127.0.0.1::3306 \
	-e MYSQL_ROOT_PASSWORD="$password" -e MYSQL_DATABASE=odh \
	--tmpfs /var/lib/mysql:rw,noexec,nosuid,size=2g \
	mysql:8.4 --skip-log-bin --innodb-flush-log-at-trx-commit=2 --sync-binlog=0 >/dev/null

postgres_port="$("$engine" port "$postgres_name" 5432/tcp | sed 's/.*://')"
mysql_port="$("$engine" port "$mysql_name" 3306/tcp | sed 's/.*://')"

waited=0
until "$engine" exec "$postgres_name" pg_isready -h 127.0.0.1 -p 5432 -U odh >/dev/null 2>&1; do
	waited=$((waited + 1))
	[ "$waited" -lt 180 ] || {
		printf 'the PostgreSQL container never became ready\n' >&2
		exit 1
	}
	sleep 1
done

waited=0
until "$engine" exec "$mysql_name" mysqladmin ping -h 127.0.0.1 -uroot "-p${password}" >/dev/null 2>&1; do
	waited=$((waited + 1))
	[ "$waited" -lt 240 ] || {
		printf 'the MySQL container never became ready\n' >&2
		exit 1
	}
	sleep 1
done

export ODH_TEST_POSTGRES_DSN="postgres://odh:${password}@127.0.0.1:${postgres_port}/odh?sslmode=disable"
export ODH_TEST_MYSQL_DSN="root:${password}@tcp(127.0.0.1:${mysql_port})/odh?parseTime=true&loc=UTC&multiStatements=true"
export ODH_TEST_REQUIRE_DB=1

count_lanes() {
	local network lanes=0
	while IFS= read -r network; do
		[ -n "$network" ] || continue
		if [ -n "$("$engine" ps --filter "network=$network" --filter status=running --format '{{.ID}}' | head -n 1)" ]; then
			lanes=$((lanes + 1))
		fi
	done < <("$engine" network ls --filter name=odh-testdb- --format '{{.Name}}')
	printf '%s' "$lanes"
}

cores="$(nproc 2>/dev/null || sysctl -n hw.ncpu 2>/dev/null || printf '1')"
lanes="$(count_lanes)"
previous=0
while [ "$lanes" -ne "$previous" ]; do
	previous="$lanes"
	sleep 2
	lanes="$(count_lanes)"
done

if [ "$lanes" -gt 1 ]; then
	share=$((cores / lanes))
	[ "$share" -ge 1 ] || share=1
	export GOFLAGS="${GOFLAGS:+$GOFLAGS }-p=${share} -parallel=${share}"
	printf 'sharing %s cores with %s lanes: %s-way\n' "$cores" "$lanes" "$share" >&2
fi

if [ "$#" -eq 0 ]; then
	set -- bash scripts/check.sh
fi

"$@"
