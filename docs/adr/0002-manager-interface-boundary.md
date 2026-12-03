# The Manager interface is a lifecycle console, not a data tool surface

- Status: accepted
- Date: 2026-12-04

The Manager interface owns deployment, configuration, operation, observation and declaration for a Customer Deployment. It does not host SQL editing, DAG authoring, notebooks, catalogue browsing, lineage or profiling. Data engineers and analysts reach Airflow, Trino and, from R2, OpenMetadata through contextual deep links that carry a correlation identifier and a return path, and each of those tools authenticates the person itself. The interface says so instead of promising single sign-on.

Navigation is an object model, not a tree. The rail is headed by the Managed Cluster selector, and that cluster's Managed Services hang beneath it in a collapsible group whose list scrolls within a bounded height, so a cluster with twenty services does not push the rest of the navigation off the rail. Cluster-scoped pages — Home, Hosts, Commands, Diagnostics — follow; Manager-scoped pages sit below them: Audits and Declarations under Governance, Settings and Users & Roles under Administration. Each object opens with a page header and a tab strip — Status, Instances, Configuration, Commands — behind a breadcrumb. The shape follows Cloudera Manager because customer operators are trained on it; the page set is ours, because a chart builder, Parcels, Reports and Replication are not R1 surfaces.

Decided on [the Manager UI specification](https://github.com/jayyu-asl/OpenDataHub/issues/84), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **Lifecycle console plus read-only job and dataset views.** Rejected for R1: it pulls the R2 discovery model forward and creates a second read path for authorization decisions that belong to the tools themselves.
2. **Lifecycle console only, with contextual entry for the other personas.** Chosen: it is the smallest surface that still gives all four personas a working path, and it follows `ODH-PROD-003`, which asks the product to integrate professional tools rather than recreate their editors.
3. **Minimal read-only console with all management through the API and CLI.** Rejected: `ODH-OPS-001` requires the Web UI for regular management, and a delivery engineer cannot demonstrate a deployment they cannot see.
4. **One workbench per persona.** Rejected: `ODH-PROD-002` asks for equal product priority, not four custom workbenches, and two of the four would have no data source in R1.

## Consequences

- Every screen is a management screen. There is no place in the interface to run a query, edit a DAG or browse a catalogue, and none is added without a new decision.
- Professional-tool entry is a link with a correlation identifier and a return path. The platform does not exchange tokens, does not embed tools in frames, and does not claim universal single sign-on (`ODH-SEC-002`, `ODH-SEC-003`).
- The interface's value is the approved intent, the fenced attempt and the native observation. A screen that hides those behind a status word is a defect, not a simplification.
- The comparison with Cloudera Manager is expected. This boundary is what keeps the comparison from turning into an implementation plan.
- A discovery surface in R2 extends the object model with metadata entities; it does not reopen the boundary.
