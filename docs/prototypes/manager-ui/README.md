# Manager UI — throwaway prototype

**Question:** should the operator surface be laid out like Cloudera Manager, in the neutral visual language already chosen, rather than as a tree-first console?

**Answer so far:** yes. This is the CM layout: a left rail listing services with health, a top strip with cluster and running commands, a page header with actions, and a tab strip per object — Status, Instances, Configuration, Commands, Charts. Dense tables throughout, with Cloudera Manager's standard sections — Health Issues, Recent Commands, Recent Alerts, All Hosts.

The first three variants (tree console / queue-and-pane / workbench) are gone from `HEAD`; they remain in the branch history (`git log --oneline prototype/manager-ui`).

## Open it

```sh
cd docs/prototypes/manager-ui && python3 -m http.server
```

No build, no dependencies. Every state is in the URL.

## Pages

| Route | What it shows |
| --- | --- |
| `?` (home) | Cluster header, four counters, Services, Recent Commands, Recent Alerts |
| `?sel=svc:hdfs` | Service header with actions and tabs |
| `?sel=svc:hdfs&tab=instances` | Role instance table |
| `?sel=svc:hdfs&tab=configuration` | Settings, baseline/override/effective, diff, drift |
| `?sel=q:op-4f2a` | Command detail: step → Target Intent → Attempt → Observation, with fencing value, holder, lease, probe |
| `?route=hosts` | All hosts |
| `?route=commands` | All recent commands |
| `?route=diagnostics` | Events and log search |
| `?route=audits` | Management audit, English by decision |
| `?route=declarations` | The four permanent declaration tables |
| `?route=users` | Users, grants, scope, last sign-in |

Floating bar: `中文` / `EN`, `◐` system → dark → light, `state:` default → `unknown` → `forbidden` → `disconnected`.

## What is deliberately CM

- The rail is headed by the cluster selector; that cluster's services hang beneath it in a collapsible group with a health dot and issue count. The list scrolls inside a bounded height, so a large cluster does not push the rest off the rail.
- Pages are split by scope: cluster-scoped Home, Hosts, Commands, Diagnostics under the cluster; Manager-scoped Audits and Declarations under Governance, Settings and Users & Roles under Administration.
- Navigation is ours, not CM's: Services, Home, Hosts, Commands, Diagnostics, then Audits and Declarations under Governance, then Settings and Users & Roles. No Parcels, Reports, Replication or chart builder.
- Node identity is reached by drill-down: rail → service → tab → instance.
- Page header carries the object's health and its actions; the tab strip is per object type.
- Tables carry the content; there is no card grid except the four counters.

## What is deliberately not CM

- Health is a dot **and a word**, never colour alone.
- `unknown` is a first-class state with its own banner, and a stale probe never renders as healthy.
- Command detail exposes the Target Intent, Fencing Value, Attempt Lease and Observation. Cloudera Manager's command page does not, and that difference is the product.
- No charts, no dashboard builder: the placeholder says whose data it is.
- Audit and evidence stay English under a Chinese interface.

## Limitations

- Static data in memory; no backend.
- Desktop only; the admitted target is an operator workstation.
- Charts, log search results and the Add Hosts wizard are placeholders.
- No tests, no error handling beyond what makes it runnable.
