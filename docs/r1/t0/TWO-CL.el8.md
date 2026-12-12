# T0 implementation self-check — TWO-CL on the EL8 floor

case: TWO-CL
tier: T0
substrate: the EL8 floor (rockylinux:8), containers on a developer workstation or CI, two management database processes per engine
fault_class: none
engines: postgres, mysql
what_it_proves: Two independent deployments with no shared Manager keep separate state: an action in one cluster succeeds only in its own deployment, a cross-scope read and a Manager-wide action in the other deployment are denied and audited in that deployment's chain, and each deployment lists only its own clusters, operations and audit entries.
what_it_does_not_prove: Physical isolation or multi-tenant management: both deployments run on the same workstation and the same host, no network boundary, no separate customer organization, no promotion between deployment contexts and no isolation of the underlying storage.
not_a_ledger_row: true
recorded_at: 2026-12-12T09:17:19Z
commit: 8dbea7a4d9ef9292e65927ec63abf1019d1083bf
run: go test -count=1 -run TestT0SelfChecks/TWO-CL ./tests/t0

## Observed

- postgres: two deployments on separate management databases acted on cluster-a and cluster-b with no shared manager
- postgres: the cross-scope read and the Manager-wide action were denied in the second deployment and audited in its own chain
- postgres: each deployment listed only its own cluster and its own operations
- postgres: both audit chains verified independently (7 and 10 entries, Manager-wide refusal forbidden on scope *)
- mysql: two deployments on separate management databases acted on cluster-a and cluster-b with no shared manager
- mysql: the cross-scope read and the Manager-wide action were denied in the second deployment and audited in its own chain
- mysql: each deployment listed only its own cluster and its own operations
- mysql: both audit chains verified independently (7 and 10 entries, Manager-wide refusal forbidden on scope *)
