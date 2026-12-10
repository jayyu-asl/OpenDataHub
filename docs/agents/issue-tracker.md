# Issue tracker: GitHub

Release specs and decision tickets for this repo live as GitHub issues. The consolidated product requirements live in root `PRD.md`; issue resolutions retain decision rationale and evidence. Use the `gh` CLI for tracker operations.

## Conventions

- **Create an issue**: `gh issue create --title "..." --body "..."`. Use a heredoc for multi-line bodies.
- **Read an issue**: `gh issue view <number> --comments`, filtering comments by `jq` and also fetching labels.
- **Read dependencies**: `gh issue view <number> --json blockedBy` prints `{"nodes":[…],"totalCount":N}`, so iterate `.blockedBy.nodes[]`. Print a nested field's shape with `jq 'keys'` before indexing it — `.[]` over that object yields the array and the count, and `.number` then fails with `expected an object but got: array`.
- **List issues**: `gh issue list --state open --json number,title,body,labels,comments --jq '[.[] | {number, title, body, labels: [.labels[].name], comments: [.comments[].body]}]'` with appropriate `--label` and `--state` filters.
- **Comment on an issue**: `gh issue comment <number> --body "..."`
- **Apply / remove labels**: `gh issue edit <number> --add-label "..."` / `--remove-label "..."`
- **Close**: `gh issue close <number> --comment "..."`

Infer the repo from `git remote -v` — `gh` does this automatically when run inside a clone.

## Pull requests as a triage surface

**PRs as a request surface: no.**

When set to `yes`, PRs run through the same labels and states as issues, using the `gh pr` equivalents:

- **Read a PR**: `gh pr view <number> --json body,comments,headRefName` — the fields asked for by name, because a bare read (and `--comments`, which cannot be combined with `--json`) also asks for the check contexts this token cannot read (see *Reading CI status*) — and `gh pr diff <number>` for the diff.
- **List external PRs for triage**: `gh pr list --state open --json number,title,body,labels,author,authorAssociation,comments` then keep only `authorAssociation` of `CONTRIBUTOR`, `FIRST_TIME_CONTRIBUTOR`, or `NONE` (drop `OWNER`/`MEMBER`/`COLLABORATOR`).
- **Comment / label / close**: `gh pr comment`, `gh pr edit --add-label`/`--remove-label`, `gh pr close`.

GitHub shares one number space across issues and PRs, so a bare `#42` may be either — resolve with `gh pr view 42` and fall back to `gh issue view 42`.

## Reading CI status

GitHub offers fine-grained tokens no `Checks` permission, so check runs — and every `statusCheckRollup` field that expands its contexts — answer `403 Resource not accessible by personal access token`: `gh pr checks` and a bare `gh pr view` fail outright. Read CI through the Actions API instead, which the token does carry, and gate on the rollup's state alone:

```sh
gh run list --limit 5                                          # the runs, newest first
gh run view <run-id>                                           # its jobs and their steps
gh run view <run-id> --log                                     # their logs
gh api "repos/{owner}/{repo}/actions/runs?head_sha=<full sha>"  # the runs for one commit
gh api graphql -f query='{repository(owner:"{owner}",name:"{repo}"){pullRequest(number:<n>){commits(last:1){nodes{commit{statusCheckRollup{state}}}}}}}' \
    --jq '.data.repository.pullRequest.commits.nodes[0].commit.statusCheckRollup.state'
```

`state` reads without the contexts (`SUCCESS`, `FAILURE`, `PENDING`); the `head_sha` filter wants the full 40-hex revision, since a short one matches nothing; and `gh pr view <n> --json mergeable,mergeStateStatus` is unaffected. Do not hunt for the missing permission — fine-grained tokens have none to grant, and only a GitHub App or a classic token can read check runs, so the Actions API is the way in with this one.

## When a skill says "publish to the issue tracker"

Create a GitHub issue.

## When a skill says "fetch the relevant ticket"

Run `gh issue view <number> --comments`.

## Wayfinding operations

Used by `/wayfinder`. The **map** is a single issue with **child** issues as tickets.

For version maps, first read root `PRD.md`, especially **Version maps and change control**. Each map's Notes must pin an accessible accepted PRD revision and relevant requirement identifiers; trace those identifiers to release scope and acceptance evidence. A missing PRD handoff is a prerequisite blocker, not permission to plan solely from the predecessor map. Product changes follow the PRD amendment process.

- **Map**: a single issue labelled `wayfinder:map`, holding the Notes / Decisions-so-far / Fog body. `gh issue create --label wayfinder:map`.
- **Child ticket**: an issue linked to the map as a GitHub sub-issue (`gh api` on the sub-issues endpoint). Where sub-issues aren't enabled, add the child to a task list in the map body and put `Part of #<map>` at the top of the child body. Labels: `wayfinder:<type>` (`research`/`prototype`/`grilling`/`task`). Once claimed, the ticket is assigned to the driving dev.
- **Blocking**: GitHub's **native issue dependencies** — the canonical, UI-visible representation. Add an edge with `gh api --method POST repos/<owner>/<repo>/issues/<child>/dependencies/blocked_by -F issue_id=<blocker-db-id>`, where `<blocker-db-id>` is the blocker's numeric **database id** (`gh api repos/<owner>/<repo>/issues/<n> --jq .id`, _not_ the `#number` or `node_id`). GitHub reports `issue_dependencies_summary.blocked_by` (open blockers only — the live gate). Where dependencies aren't available, fall back to a `Blocked by: #<n>, #<n>` line at the top of the child body. A ticket is unblocked when every blocker is closed.
- **Frontier query**: list the map's open children (`gh issue list --state open`, scoped to the map's sub-issues / task list), drop any with an open blocker (`issue_dependencies_summary.blocked_by > 0`, or an open issue in the `Blocked by` line) or an assignee; first in map order wins.
- **Claim**: `gh issue edit <n> --add-assignee @me` — the session's first write.
- **Resolve**: `gh issue comment <n> --body "<answer>"`, then `gh issue close <n>`, then append a context pointer (gist + link) to the map's Decisions-so-far.
