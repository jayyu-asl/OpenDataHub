# T0 implementation self-check — REC-M on the EL8 floor

case: REC-M
tier: T0
substrate: the EL8 floor (rockylinux:8), containers on a developer workstation or CI, one management database process per engine
fault_class: in-guest
engines: postgres, mysql
what_it_proves: With the manager keystore lost and the manager process gone, the exported Recovery Package restores trust, keystore and database material and reconcile lists the unresolved intents and stale ownership before any mutation; the recovered manager takes one Controller Epoch and the enrolled agent reconnects with its original certificate and no new enrollment token.
what_it_does_not_prove: An estate recovery: no T1 guest, no manager host rebuild, no customer database restore from the native dump, no data-plane or monitoring dependency, and no recovery of a revoked identity or of work whose evidence was lost.
not_a_ledger_row: true
recorded_at: 2026-12-12T09:17:15Z
commit: 8dbea7a4d9ef9292e65927ec63abf1019d1083bf
run: go test -count=1 -run TestT0SelfChecks/REC-M ./tests/t0

## Observed

- postgres: recovery materials exported with no manager process and validated offline
- postgres: reconcile listed intent_91d5aa5fd7dd089af20f2b885ce46cb9 and intent_90905bc8962c01624a4f72c404bc613d without mutating the management state
- postgres: the recovered manager took epoch 2 and the enrolled agent reconnected without re-enrollment
- postgres: the offline material still validated with the management database withdrawn
- mysql: recovery materials exported with no manager process and validated offline
- mysql: reconcile listed intent_fb2e1f530e6753ec76da45699a462901 and intent_d4e24d9ae3765784bf4b6c5739cc739b without mutating the management state
- mysql: the recovered manager took epoch 2 and the enrolled agent reconnected without re-enrollment
- mysql: the offline material still validated with the management database withdrawn
