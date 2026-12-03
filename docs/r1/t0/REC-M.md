# T0 implementation self-check — REC-M

case: REC-M
tier: T0
substrate: containers on a developer workstation or CI, one management database process per engine
fault_class: in-guest
engines: postgres, mysql
what_it_proves: With the manager keystore lost and the manager process gone, the exported Recovery Package restores trust, keystore and database material and reconcile lists the unresolved intents and stale ownership before any mutation; the recovered manager takes one Controller Epoch and the enrolled agent reconnects with its original certificate and no new enrollment token.
what_it_does_not_prove: An estate recovery: no T1 guest, no manager host rebuild, no customer database restore from the native dump, no data-plane or monitoring dependency, and no recovery of a revoked identity or of work whose evidence was lost.
not_a_ledger_row: true
recorded_at: 2026-12-03T23:49:40Z
commit: ec9c1d343e5b4709e2945c46a1d71c0b25553890
run: go test -count=1 -run TestT0SelfChecks/REC-M ./tests/t0

## Observed

- postgres: recovery materials exported with no manager process and validated offline
- postgres: reconcile listed intent_62f44735cacbae82330f24cd92925cab and intent_803779c20d61517244133a2288629fda without mutating the management state
- postgres: the recovered manager took epoch 2 and the enrolled agent reconnected without re-enrollment
- postgres: the offline material still validated with the management database withdrawn
- mysql: recovery materials exported with no manager process and validated offline
- mysql: reconcile listed intent_1502ec4c7a9d072b50ab99380e979f82 and intent_e94be5b6315fb82963b1021842b4368d without mutating the management state
- mysql: the recovered manager took epoch 2 and the enrolled agent reconnected without re-enrollment
- mysql: the offline material still validated with the management database withdrawn
