# Manager UI — throwaway prototype

**Question:** where does navigation live, and where do services appear?

**Answer so far:** the left rail lists clusters only. Services are the content of the cluster page, grouped by capability family and expandable to their role instances. The top strip carries the modules. The shape follows the console the customer already runs, not a tree.

Nothing here is production code. It exists to be judged and then thrown away; the earlier variants (tree console, queue-and-pane, workbench, service rail) remain in the branch history.

## Open it

```sh
cd docs/prototypes/manager-ui && python3 -m http.server
```

No build, no dependencies. Every state is in the URL.

## Routes

| Route | What it shows |
| --- | --- |
| `?` | Cluster page, Overview: grouped services, health counters, alerts, charts placeholder, hosts |
| `?tab=services` | Services as a grouped table |
| `?tab=hosts` | All hosts |
| `?tab=access` | Cluster-scoped grants |
| `?sel=svc:hdfs` | Service page — Status / Instances / Configuration / Commands / Charts |
| `?sel=inst:dn3` | Role instance, with its observation and the `unknown` note |
| `?sel=q:op-4f2a` | Command detail: step → Target Intent → Attempt → Observation, with fencing value, holder, lease, probe |
| `?route=operations` | All recent commands |
| `?route=diagnostics` | Events and log search |
| `?route=governance` | Audits, and the four declaration tables |
| `?route=admin` | Settings and Users & Roles |

Floating bar: `中文` / `EN`, `◐` system → dark → light, `instrument` / `classic` skin, `state:` default → `unknown` → `disconnected`.

## Visual language — `instrument`

- Graphite in dark, paper in light; one cool accent used only for interaction and the active state.
- 2px corners, hairline rules, no shadows, no gradients.
- Micro-caps labels with wide tracking; every numeral tabular; identities in mono.
- Status is a small square, and `unknown` is a hollow square — absence looks different from presence.
- One restrained motion: the `live` pulse, disabled under `prefers-reduced-motion`.

The previous rounded, filled look is still reachable with `?style=classic` for comparison.

## What is deliberately the customer's console shape

- Left rail: clusters only. Adding services never lengthens the navigation.
- Top strip: Cluster Management, Operations, Diagnostics, Governance, Administration.
- A cluster is a page: header, actions, then Overview / Services / Hosts / Access.
- Services are content: grouped by family, expanding to role instances, each opening its own page.
- Tables carry the content; the only cards are the four counters.

## What is deliberately not

- Health is a dot **and a word**, never colour alone.
- `unknown` is a first-class state with its own banner, and a stale probe never renders as healthy.
- Command detail exposes the Target Intent, Fencing Value, Attempt Lease and Observation. The customer's console does not, and that difference is the product.
- No chart builder and no dashboard editing; the panel says whose data it is.
- Audit and evidence stay English under a Chinese interface.

## Limitations

- Static data in memory; no backend.
- Desktop only; the admitted target is an operator workstation.
- Charts, log results, Add cluster and Deploy service are placeholders.
- No tests, no error handling beyond what makes it runnable.
