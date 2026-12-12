## Git hooks

Enable once per clone: `git config core.hooksPath .githooks`. `pre-commit` delegates to `scripts/check.sh` — comment ratchet and ADR gates for what is staged, worktree placement and local facts always — so you can run the same gates yourself with a clean index. `commit-msg` refuses an address that is not a noreply one, in the author or in a trailer. Before saying a change is done, run `scripts/check.sh`. CI runs the same gates on every push to `main` and every pull request: `.github/workflows/check.yml`.

The repository is public. `scripts/check-local-facts.sh` keeps hostnames, private addresses, credentials and personal details out of tracked files, and fails when an ignored developer-only file has been tracked anyway; `.local-facts` extends it with the patterns for this checkout. Add a pattern there instead of writing the fact into a document.

## Code comments

Code carries no comments (`.go`, `.rs`, `.ts`, `.tsx`, `.js`, `.jsx`, `.mjs`, `.cjs`, `.css`). `node scripts/check-comments.mjs` enforces the ratchet against `.comment-baseline.json`; the baseline only shrinks, via `--prune`. Decisions move to `docs/adr/`, shortcuts get an issue.

## Language

Repository artefacts — documentation, ADRs, issues, pull requests and commit messages — are written in English. The conversation around them stays in the user's language.

## Subagents

A write task goes to `worker`, a read-only review to `reviewer`. See `docs/agents/commands.md` for the two-axis review and the user-level agent definitions.

A subagent inherits `git config` and passes no `-c user.name`/`-c user.email`; `commit-msg` refuses an identity other than the configured one.

## Worktrees

Every worktree lives at `.worktrees/<name>/` inside the repo, created with `git worktree add .worktrees/<ticket> -b <branch> <base>`; `.gitignore` covers the directory. The managed allocator cannot do this: `worktree: true` puts its leaves beside the checkout and rejects a path inside it, so `/implement-spec` implementers and every other isolated lane create the worktree with that command and launch the child with `cwd` set to it and no `worktree` flag. Remove it with `git worktree remove .worktrees/<ticket>` once the lane is merged; the harness's `worktree.cleanup` only knows managed worktrees. `scripts/check.sh` fails when a linked worktree sits outside `.worktrees/`.

Shared notes for one run live at .worktrees/notes/<spec-name>/. The orchestrator creates the directory once, before the first dispatch, and hands every subagent the same absolute path; exploration notes and per-ticket notes then land in one place. .worktrees/ is ignored, so notes never reach a commit.

## Agent skills

### Issue tracker

Release specs and decision tickets live as GitHub issues in `jayyu-asl/OpenDataHub`, driven by the `gh` CLI. The consolidated product baseline is root `PRD.md`. See `docs/agents/issue-tracker.md`.

### Product and release planning

Before creating a version map or resolving its decisions, read `PRD.md` and follow its **Version maps and change control** section. Pin the accepted PRD revision and trace scope/acceptance to its requirement identifiers; use linked decision tickets for rationale and evidence.

Test every capability against `ODH-PROD-003` before designing it: the platform maintains components. A step that acts on a customer's business-owned object — a table's contents, a job or its schedule, a report, a business approval — is out of scope, however complete the feature looks. Record the boundary in the decision ticket; do not design the feature around it.

### Triage labels

Five canonical triage roles map 1:1 to same-named labels: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: one `GLOSSARY.md` at the repo root plus `docs/adr/`. See `docs/agents/domain.md`.

**ADR dates come from the system clock.** Run `date +%F` right before writing the file. `scripts/check-adr-dates.sh` requires a new ADR to carry today's date and an existing one to match the date of its first commit.

### Test environment

Database-backed tests need `ODH_TEST_POSTGRES_DSN` and `ODH_TEST_MYSQL_DSN` pointing at PostgreSQL and MySQL instances you provide, plus `ODH_TEST_REQUIRE_DB=1` to turn skips into failures. `scripts/with-test-db.sh` runs the gate against a throwaway PostgreSQL and MySQL pair that it removes when the run ends: it exports both DSNs and `ODH_TEST_REQUIRE_DB=1`, then runs `scripts/check.sh`, or the command you pass. Run the gate through it when you have no pair of your own. Container-backed tests need a container engine on `PATH`; a gate that needs a container fails loudly when the container cannot be built or run and never skips.

Coverage that includes the child binaries the seam and foundation tiers build is one command: `bash scripts/with-test-db.sh bash scripts/coverage.sh`. `docs/coverage.md` describes what it measures and records a reason for every package under 60%.

A developer machine carries its own facts outside the repository: `docs/agents/test-environment.md` for database containers, ports, probe hazards and tool locations, `docs/agents/reference-clusters.md` for the read-only reference clusters and their CA. Read the one that exists before starting a container or calling a reference cluster; both are gitignored, so CI and a fresh clone have neither.

Where a check runs is a three-way split. Package build, RPM and dependency closure, and offline repository assembly run in a container per EL floor, one for EL8 and one for EL9. Go unit, contract, seam and database-backed tests run on the host or the CI runner, with the two databases as service containers. systemd units, `sudoers`/`visudo`, RPM install semantics, FreeIPA and Kerberos, filesystem and `fsync` behaviour, native HA election and SELinux run on T1 guests only, because a container is not the admitted operating system. Container output never enters the evidence ledger ([ADR-0016](docs/adr/0016-t0-rows-prove-the-admission-decision-on-both-engines.md)).

## Web UI design

Before writing or reviewing HTML, CSS or client-side JS, read `~/.agents/skills/modern-web-guidance/SKILL.md` and run its search first. This project's Baseline target is Baseline 2024.
Avoid unnecessary secondary labels and descriptions. Let the layout do the explaining.
