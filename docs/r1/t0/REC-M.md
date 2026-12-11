# T0 implementation self-check — REC-M

case: REC-M
tier: T0
substrate: containers on a developer workstation or CI, one management database process per engine
fault_class: in-guest
engines: postgres, mysql
what_it_proves: With the manager keystore lost and the manager process gone, the exported Recovery Package restores trust, keystore and database material and reconcile lists the unresolved intents and stale ownership before any mutation; the recovered manager takes one Controller Epoch and the enrolled agent reconnects with its original certificate and no new enrollment token.
what_it_does_not_prove: An estate recovery: no T1 guest, no manager host rebuild, no customer database restore from the native dump, no data-plane or monitoring dependency, and no recovery of a revoked identity or of work whose evidence was lost.
not_a_ledger_row: true
recorded_at: 2026-12-11T13:13:00Z
commit: 9dd92f39098eb29d4df016838493b43bddf01799
run: go test -count=1 -run TestT0SelfChecks/REC-M ./tests/t0

## Observed

- postgres: recovery materials exported with no manager process and validated offline
- postgres: reconcile listed intent_992bd202e19df5c225586466ea6bbb74 and intent_9a744799b0e3771f6e6c1fec5042220e without mutating the management state
- postgres: the recovered manager took epoch 2 and the enrolled agent reconnected without re-enrollment
- postgres: the offline material still validated with the management database withdrawn
- mysql: recovery materials exported with no manager process and validated offline
- mysql: reconcile listed intent_e4a6a84e79db3eb86ca73cce62246c9d and intent_e54ff8aee108193d601ec1ddd6006244 without mutating the management state
- mysql: the recovered manager took epoch 2 and the enrolled agent reconnected without re-enrollment
- mysql: the offline material still validated with the management database withdrawn
