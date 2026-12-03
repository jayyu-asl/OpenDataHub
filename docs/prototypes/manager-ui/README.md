# Manager UI — throwaway prototype

**Question:** given the decisions fixed in [spec ⑧](https://github.com/jayyu-asl/OpenDataHub/issues/84), what should the operator surface actually look like?

Three structurally different variants of the same screen, switchable with `?variant=A|B|C` or the floating bar at the bottom. Nothing here is production code; it exists to be judged, then thrown away.

| Variant | Structure |
| --- | --- |
| **A · Console** | Persistent object tree, attention queue as the body, detail replaces the body |
| **B · Queue and pane** | No persistent tree; the queue is the page, a right-hand pane opens on selection, objects live behind a command bar |
| **C · Workbench** | Persistent tree, tab strip, compact attention chips above a dense instance table |

## Open it

```sh
open docs/prototypes/manager-ui/index.html
```

No build, no server, no dependencies. The URL carries the state, so a variant is shareable.

## What the floating bar does

- `◀` / `▶` or the arrow keys cycle variants (not while a field has focus).
- `中文` / `EN` switches language. Chrome follows the catalogue; audit and evidence lines stay English on purpose.
- `◐` cycles system → dark → light. The product decision is system-only; the toggle exists so both can be judged here.
- `state:` cycles the four renderings the interface must keep distinct: default, `unknown`, `forbidden`, `disconnected`.

## Deliberate limitations

- Static data in memory; no backend, no persistence.
- One route, desktop only; the admitted target is an operator workstation.
- Variants share atoms (dot, pill, table) but not a layout, which is the point.
- No tests, no error handling, no accessibility audit — those belong to the spec, not to the prototype.

## Known gaps

- Variant B's object drawer is not built; the tree is out of sight, which is exactly what needs judging.
- Charts and log search are absent; their data owners are specs ⑦ and ④.
- The configuration page shows one diff and one drift row, not the full editing flow.
