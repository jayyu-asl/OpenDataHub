## Git hooks

Enable once per clone: `git config core.hooksPath .githooks`. `pre-commit` runs the fast gates for what is staged by delegating to `scripts/check.sh`, so you can run the same gates yourself with a clean index. Before saying a change is done, run `scripts/check.sh`. CI runs the same gates on every push to `main` and every pull request: `.github/workflows/check.yml`.

## Code comments

Code carries no comments (`.go`, `.rs`, `.ts`, `.tsx`, `.js`, `.jsx`, `.mjs`, `.cjs`, `.css`). `node scripts/check-comments.mjs` enforces the ratchet against `.comment-baseline.json`; the baseline only shrinks, via `--prune`. Decisions move to `docs/adr/`, shortcuts get an issue.

## Agent skills

### Issue tracker

Release specs and decision tickets live as GitHub issues in `jayyu-asl/OpenDataHub`, driven by the `gh` CLI. The consolidated product baseline is root `PRD.md`. See `docs/agents/issue-tracker.md`.

### Product and release planning

Before creating a version map or resolving its decisions, read `PRD.md` and follow its **Version maps and change control** section. Pin the accepted PRD revision and trace scope/acceptance to its requirement identifiers; use linked decision tickets for rationale and evidence.

### Triage labels

Five canonical triage roles map 1:1 to same-named labels: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: one `GLOSSARY.md` at the repo root plus `docs/adr/`. See `docs/agents/domain.md`.

**ADR dates come from the system clock.** Run `date +%F` right before writing the file. `scripts/check-adr-dates.sh` requires a new ADR to carry today's date and an existing one to match the date of its first commit.

## Web UI design

This project's Baseline target is Baseline 2024. See `.agents/skills/modern-web-guidance/`.
Avoid unnecessary secondary labels and descriptions. Let the layout do the explaining.
