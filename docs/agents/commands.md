# Commands

## The two-axis review

Both axes dispatch the `reviewer` subagent: it is the read-only review agent, and it runs the diff itself.

`~/.pi/agent/agents/reviewer.md` overrides the copy that ships in pi-subagents. It adds read-only shell, runs `git diff <fixed point>...HEAD` and `git log <fixed point>..HEAD`, and attaches the file, the line and the reproducing command to every finding. After a pi-subagents upgrade, diff the two copies and replay whatever upstream changed:

```sh
diff ~/.pi/agent/agents/reviewer.md \
     ~/.pi/agent/npm/node_modules/pi-subagents/agents/reviewer.md
```

## Dispatch

A skill names a role — "exploration subagent", "merger subagent", "a sub-agent with a fresh context window" — so the role picks the agent:

| The role a skill names | Agent |
|---|---|
| implementation, fix, migration, merge | `worker` |
| exploration, recon, "walk the codebase" | `scout` |
| standards, spec, PR or issue review | `reviewer` |
| web or documentation research | `researcher`, with `scout` when the local code matters |
| whether a source supports a finding | `evidence-auditor` |
| whether a decision still holds | `oracle` |
| none of the above | `delegate` |

Claude Code's spellings name the same roles: `general-purpose` is `worker`, `Explore` is `scout`, `Plan` is planning in the main session. `research` is the skill `researcher` runs.

What each agent may do is in its own frontmatter and in `~/.pi/agent/npm/node_modules/pi-subagents/docs/agents.md`. A writer gets its own worktree under `.worktrees/<ticket>` (see *Worktrees* in `AGENTS.md`).
