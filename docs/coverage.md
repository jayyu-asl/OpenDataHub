# Coverage, including child processes

The tiers that build real binaries — the process seam, the foundation gates and the offline recovery
commands — run code the report could not see before. Those binaries are built with `go build -cover` and
started with `GOCOVERDIR`, and their counters merge with the test binaries' counters into one per-package
report.

## The command

```sh
bash scripts/with-test-db.sh bash scripts/coverage.sh
```

Name packages to narrow it, for example `bash scripts/with-test-db.sh bash scripts/coverage.sh ./tests/seamB
./tests/foundation`.

`scripts/coverage.sh` exports `ODH_COVERAGE_DIR`, runs `go test -cover` over the packages with
`-test.gocoverdir` pointing at one counter directory, merges the test-binary and child-process counters
with `go tool covdata merge`, writes `coverage.out` and prints the per-package percentage from the merged
data. Set `ODH_COVERAGE_DIR` yourself to keep the counters and the merged data; without it the script uses
a temporary directory and prints its path.

`ODH_COVERAGE_DIR` is what turns instrumentation on: `internal/coveragetest` adds `-cover` to a child build
only while it is set, and always hands the child a `GOCOVERDIR`. Outside the script the variable is unset,
so a gate run builds plain binaries and points `GOCOVERDIR` at a per-test temporary directory — the cost
and the behaviour of `scripts/check.sh` do not change. `tests/foundation`'s
`TestAVersionRunLeavesACoverageCounter` turns the variable on for itself, so the instrumented build and the
child hand-off are exercised on every gate run.

## What the report includes

- the test binary of every package, through `-test.gocoverdir`;
- the child binaries of `tests/seamB` (`cmd/controller`, `cmd/agent`, `tests/seamB/testcontroller`),
  `tests/recovery` and `tests/foundation` (`cmd/odh`, `cmd/controller`, `cmd/agent`), and the audit
  verification binaries `tests/seamA` builds;
- `internal/agentclient` at 76.8% against 48.0% from its own test binary alone, and `internal/app` at
  78.9% — the process seam is measured rather than invisible.

Two boundaries are recorded rather than papered over. `tests/t0` builds no Go binary: its child processes
are containers running stand-in packages and shell commands, and the Go code it drives
(`agentclient.Executor` and the Manager's process fixture) runs inside the test process, so there is no
`GOCOVERDIR` child to collect. A child killed by a signal — the process seam's restart cases do this —
exits without writing counters, so the report covers the runs that ended normally.

## Packages below 60% and their reason

Measured on the full run of the command above. The common reason is the measurement boundary: `go test
-cover` instruments the package under test, not the packages it imports, and a child binary instruments
only the code it links and runs. Most of these packages earn their real exercise through the API seam
(`tests/seamA`), the process seam, the T0 self-checks or a container, and those test binaries do not
attribute coverage back to them.

| package | coverage | reason |
|---|---|---|
| `internal/adapter/synthetic` | 5.0% | exercised through the adapter conformance suite in `tests/seamA`; its own test covers the skeleton |
| `internal/adapter/zookeeper` | 24.3% | exercised through `tests/seamA` and the T0 component self-checks; its own test is container-backed |
| `internal/agentcommand` | 21.6% | exercised through the process seam (`tests/seamB`) and the agent's run path; its own tests cover the package in isolation |
| `internal/auth` | 11.4% | exercised through the API seam in `tests/seamA`; the package test covers password handling only |
| `internal/bootstrap` | 13.2% | exercised through `tests/seamA`'s host bootstrap; the package tests cover key and preparation helpers |
| `internal/component` | 12.3% | exercised through `tests/seamA`'s component operations and the T0 component self-checks |
| `internal/containertest` | 34.9% | test-only helper of the container gates; not product code |
| `internal/coverage` | 43.2% | the privilege-coverage route is exercised through `tests/seamA`; its own tests cover the actuators and the deployment read |
| `internal/delivery` | 15.6% | exercised through `tests/seamA`'s offline install and the T0 delivery self-check; its own tests cover the install, payload and state helpers |
| `internal/handoff` | 6.1% | exercised through `tests/seamA`'s handoff packet; the package test covers one refusal |
| `internal/inventory` | 35.7% | exercised through `tests/seamA` and the T0 fixtures |
| `internal/operation` | 15.0% | exercised through `tests/seamA`'s operation lifecycle; the package test covers plan validation |
| `internal/privilegepreflight` | 16.8% | exercised through `tests/seamA`'s privilege preflight and the T0 self-checks |
| `internal/roleprep` | 7.4% | exercised through the T0 self-checks and `tests/seamA` |
| `internal/steprun` | 55.4% | measured by its own package tests; no seam test package imports it |

The report is not a gate: there is no coverage threshold, and this list is the input to choosing the next
investment, not a failure.
