# Test Environment

Facts about this machine and CI that tests depend on and that nothing in the repo reveals. Verified 2026-12-04; when one stops holding, re-check it with the command beside it and correct this file.

## Databases

Two containers already cover both engines. Start no others.

| Container | Engine | Address | Credentials |
| --- | --- | --- | --- |
| `odh-pg` | PostgreSQL 16 | `127.0.0.1:5611` | user `odh`, password `odh`, database `odh`; local and 127.0.0.1 are trusted |
| `odh-my` | MySQL 8.4 | `127.0.0.1:5612` | `root` / `root`, database `odh` |

Both run with `--network host`, so the ports are not the defaults. Port 5432 belongs to a host-installed PostgreSQL 16 whose password we do not hold, and 3306 is not listening.

```sh
export ODH_TEST_POSTGRES_DSN='postgres://odh:odh@127.0.0.1:5611/odh?sslmode=disable'
export ODH_TEST_MYSQL_DSN='root:root@tcp(127.0.0.1:5612)/odh?parseTime=true&loc=UTC&multiStatements=true'
export ODH_TEST_REQUIRE_DB=1   # turns skips into failures
go test -count=1 ./internal/store/... ./tests/seamD   # green on both engines, about 61 s
```

Without those variables the database-backed tests skip and `bash scripts/check.sh` is green in about 23 s. With them, budget minutes.

## Containers

`docker` is installed; `podman` is not. The daemon sets `bridge: none` and `iptables: false`, so the default bridge network has no connectivity and no DNS:

- a container that needs the network - an image build step, `dnf install`, `apt-get` - runs with `--network host`;
- a container that verifies something runs with `--network none`.

Image pulls work through the daemon's configured registry mirrors. Real `sudo` and `visudo` come from a container:

```sh
docker run --rm --network host -v /tmp/probe.txt:/probe.txt:ro rockylinux:9 \
  sh -c 'dnf install -y -q sudo >/dev/null 2>&1; visudo -c -f /probe.txt'
```

The host itself is RHEL 8.10 and carries `sudo` and `visudo`, and it is still not a bounded substrate: a T0 self-check runs in a container and its record states that container behaviour is not the admitted operating system's behaviour.

## Shared-machine hazards

`tests/seamB` `TestTheAgentReportsTypedRefusalsThatTheManagerDecides` fails whenever some other process on this machine answers Patroni REST on `127.0.0.1:8008`. It fails identically on a clean checkout and passes when the port is free, so it is the environment and not the change under test:

```sh
ss -ltnp | grep 8008   # occupied -> wait and re-run; do not edit the test
```

Two or more database-backed runs at the same time contend on MySQL's global migration lock. `cannot serialize the schema migration: context deadline exceeded` is that contention, not a defect: re-run, and prefer one database-backed run at a time when a result has to be trusted.```

## Tools

- `protoc`, `protoc-gen-go` and `protoc-gen-go-grpc` are on `PATH` under `~/.local/bin`. The repo has no protoc script and no proto drift test, so a change to `contracts/agent/v1/agent.proto` regenerates `agent.gen.go` and `agent_grpc.gen.go` by hand.
- `cosign`, `syft` and `trivy` are not installed, and a container cannot install packages without `--network host`.

## CI

`.github/workflows/check.yml` runs two jobs on `ubuntu-24.04`:

- `gates` - `bash scripts/check.sh comments adr worktrees`;
- `go` - `bash scripts/check.sh`, then `go test -count=1 -v ./tests/seamD ./tests/t0`, with PostgreSQL 16 and MySQL 8.4 service containers and `ODH_TEST_REQUIRE_DB=1`.

Docker is available on the runners. A gate that needs a container fails loudly when the container cannot be built or run; it never skips.
