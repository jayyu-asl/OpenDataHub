# Domain Docs

How the engineering skills should consume this repo's domain documentation when exploring the codebase.

## Before exploring, read these

- **`GLOSSARY.md`** at the repo root, or
- **`GLOSSARY-MAP.md`** at the repo root if it exists: it points at one `GLOSSARY.md` per context. Read each one relevant to the topic.
- **`docs/adr/`**: read ADRs that touch the area you're about to work in. In multi-context repos, also check `src/<context>/docs/adr/` for context-scoped decisions.

If any of these files don't exist, **proceed silently**. Don't flag their absence; don't suggest creating them upfront. The `/domain-modeling` skill (reached via `/grill-with-docs` and `/improve-codebase-architecture`) creates them lazily when terms or decisions actually get resolved.

## File structure

Single-context repo (most repos):

```
/
├── GLOSSARY.md
├── docs/adr/
│   ├── 0001-event-sourced-orders.md
│   └── 0002-postgres-for-write-model.md
└── src/
```

Multi-context repo (presence of `GLOSSARY-MAP.md` at the root):

```
/
├── GLOSSARY-MAP.md
├── docs/adr/                          ← system-wide decisions
└── src/
    ├── ordering/
    │   ├── GLOSSARY.md
    │   └── docs/adr/                  ← context-specific decisions
    └── billing/
        ├── GLOSSARY.md
        └── docs/adr/
```

## Use the glossary's vocabulary

When your output names a domain concept (in an issue title, a refactor proposal, a hypothesis, a test name), use the term as defined in `GLOSSARY.md`. Don't drift to synonyms the glossary explicitly avoids.

If the concept you need isn't in the glossary yet, that's a signal: either you're inventing language the project doesn't use (reconsider) or there's a real gap (note it for `/domain-modeling`).

## Finding the current decision

Once `docs/adr/` runs to dozens of files, don't read it one file at a time. One command gives the whole map:

```sh
grep -h '^# \|^- Status\|^- Prerequisites' docs/adr/*.md
```

Title, status and prerequisites are enough to pick which files to read. When the status is `partially superseded`, follow the numbers in the parenthetical: they name which decisions were amended, and by what.

**No hand-maintained index.** An index nobody checks rots before the thing it indexes. Use the command above: it always equals what is on disk.

When reading rejected options, check whether the rejection rests on a scope that expires, such as a release scope in the PRD roadmap. Once that scope moves the reason silently dies, while the text still reads as authoritative. Before rejecting a new proposal by citing one, confirm the scope it rests on still holds.

## ADR mechanics

- **Numbering**: `NNNN-kebab-title.md`, one number per ticket, reserved in the ticket's brief so parallel agents never collide. Never reuse or renumber.
- **Header**: `# NNNN <title>`, then `- Status: …` and `- Date: YYYY-MM-DD`; `- Source: #<issue>` and `- Prerequisites: …` only when they add something.
- **There are only four status values**: `accepted`, `deprecated`, `partially superseded`, `superseded by ADR-NNNN`. The test is the corpus's own verb: a decision that was rewritten/corrected/superseded/narrowed/tightened becomes `partially superseded`; one that was merely extended/completed/annotated/layered stays `accepted`. `partially superseded` must name the amending ADR in its parenthetical.
- **Supersession has exactly one home: the status line.** The word `overturn` is banned inside ADRs.
- **A citation in rejected options names the side that stands.** "Conflicts with ADR-NNNN decision M" means that decision wins and the option is dropped; say so in the same sentence ("so this option is out, ADR-NNNN decision M stands"), so nobody has to infer the verdict from the section heading. The other direction is never written in prose: this ADR overriding ADR-NNNN is a status flip on ADR-NNNN's own status line, and a status that did not flip is a decision that still stands.
- `scripts/check-adr.sh` guards four things: the status value is one of the four, exactly one status line per file, every `ADR-NNNN` reference in `PRD.md`, `GLOSSARY.md`, `docs/agents/`, `AGENTS.md` and `docs/adr/` resolves, and no ADR contains `overturn`.
- **The date comes from the system clock, never from memory.** Run `date +%F` immediately before writing the file and paste that value. `scripts/check-adr-dates.sh` requires a new ADR to carry today's date and an existing one to match the date of its first commit; a header the gate rejects breaks the decision timeline.
- **Verify after writing**: run `bash scripts/check-adr-dates.sh` and `bash scripts/check-adr.sh`.
- **ADRs are prose in the documentation language of this repo** (English), quoting identifiers, commands and paths verbatim.
- Only decisions the docs do not already settle get an ADR. `PRD.md` states the product baseline and decision issues retain rationale: do not restate a PRD requirement or a settled decision ticket in an ADR.

## Flag ADR conflicts

If your output contradicts an existing ADR, surface it explicitly rather than silently overriding:

> _Contradicts ADR-NNNN (title of the decision), but worth reopening because…_
