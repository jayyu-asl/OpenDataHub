# Container substrate

The container gates are the component-container tier (`internal/adapter/zookeeper`, `internal/adapter/conformance`) and the host-side container tier (`internal/delivery`, `internal/privilege`, `tests/t0`). They run on an explicit floor, share one base layer per floor, and leave nothing behind.

## Floors

A floor is the operating-system major a gate proves: `el8` or `el9`. It is a parameter of the run, not a property of the gate:

| Variable | Values | Default |
| --- | --- | --- |
| `ODH_TEST_FLOOR` | `el8`, `el9` | `el9` |

`containertest.FloorFromEnv` reads it and refuses any other value. Every container gate builds its image on the floor the run names, and a T0 record describes one run on one floor: `docs/r1/t0/<CASE>.<floor>.md`. A result on one floor never stands for the other.

## The base layer

`containertest.Base` builds `odh-base-<floor>` from `rockylinux:<major>` plus the union of the packages the gates install, and cleans the metadata:

```
sudo iproute java-17-openjdk-headless nmap-ncat tar gzip procps-ng
rpm-build rpm-sign createrepo_c gnupg2 util-linux systemd
```

Every gate's image is `FROM` that base layer, so a daemon pays one `dnf install` per floor instead of five, and the ZooKeeper gates that shared a byte-identical definition now share `containertest.ZooKeeperImage`. The tag is memoized per test process, so one run builds one base layer per floor even when its cases run concurrently; the Docker layer cache makes the following packages' builds a `COPY`.

Two rules keep the base layer honest:

- `systemd` stays in the base layer because the account-declaration gate runs `systemd-sysusers`, which ships in that package on both floors.
- The privilege gate (`tests/t0` PRIV-B) removes `/usr/bin/systemctl` in its own image layer. Its claim is that the emitted agent list admits the entry and the control then fails on a host without the binary; that removal is the fixture the claim needs, and it must not move into the base layer or be dropped as dead weight.

## Per-run tag and label

Every image, container and network a gate creates carries `odh-test=<run tag>`. `containertest.Build` labels the image it builds; a gate that starts a container or creates a network passes `--label containertest.RunLabel()`. The tag is drawn once per test process, so two runs never collide even on one daemon.

## Prune

A run removes its own containers and networks, but a killed or interrupted run does not. One run's residue is removable by label:

```sh
docker ps -aq --filter label=odh-test | xargs -r docker rm -f
docker network ls -q --filter label=odh-test | xargs -r docker network rm
docker images -q --filter label=odh-test | xargs -r docker image rm
```

Drop the label filter's value to remove every run's residue rather than one run's; containers go first because a network with a container attached cannot be removed. The build cache carries no label of its own, so the cache residue is pruned by age:

```sh
docker builder prune -f --filter until=24h
```

## Floor matrix

Every floor-sensitive container gate runs both floors in every run, a pull request included: the product is released on EL8 and EL9, so a floor-only break caught after merge is a release risk rather than a cheaper pipeline. The ZooKeeper gates follow the floor parameter like every other container gate — the component contract does not move with the floor, so the second floor proves the same contract on that floor's base — and `tests/t0` therefore records CORE-9P on both floors, each record naming the floor it ran on.

The cost is stated rather than hidden: one base layer per floor, cached by the daemon and by the Docker layer cache, and the `tests/t0` suite run twice, once per floor. The race job and `scripts/coverage.sh` stay on the default floor on purpose: they measure Go-level properties — data races and statement coverage — that the floor does not change, and running them twice would buy a second measurement of the same property at the price of a second suite.

| Gate | Pull request | `main` |
| --- | --- | --- |
| `internal/privilege`, `internal/delivery` | `el9` and `el8` | `el9` and `el8` |
| `tests/t0` | `el9` and `el8` | `el9` and `el8` |
| `internal/adapter/zookeeper`, `internal/adapter/conformance` | `el9` and `el8` | `el9` and `el8` |

`scripts/check.sh` runs the suite once, on the default floor; `.github/workflows/check.yml` adds the `el8` steps, and its matrix has one row per gate with both floors in every column. A full local gate therefore proves one floor, and a gate that is being changed on the other floor is run with `ODH_TEST_FLOOR=el8`.

## What a container still does not prove

Container behaviour is not the admitted operating system's behaviour: no systemd as PID 1, no kernel, no SELinux enforcement, no admitted host's sudo configuration. A container gate is an implementation self-check in every tier it serves, and no T0 record is a ledger row ([ADR-0016](adr/0016-t0-rows-prove-the-admission-decision-on-both-engines.md)).
