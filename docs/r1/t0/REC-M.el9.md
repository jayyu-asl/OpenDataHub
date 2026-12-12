# T0 implementation self-check — REC-M on the EL9 floor

case: REC-M
tier: T0
substrate: the EL9 floor (rockylinux:9), containers on a developer workstation or CI, one management database process per engine
fault_class: in-guest
engines: postgres, mysql
what_it_proves: With the manager keystore lost and the manager process gone, the exported Recovery Package restores trust, keystore and database material and reconcile lists the unresolved intents and stale ownership before any mutation; the recovered manager takes one Controller Epoch and the enrolled agent reconnects with its original certificate and no new enrollment token.
what_it_does_not_prove: An estate recovery: no T1 guest, no manager host rebuild, no customer database restore from the native dump, no data-plane or monitoring dependency, and no recovery of a revoked identity or of work whose evidence was lost.
not_a_ledger_row: true
recorded_at: 2026-12-12T09:14:29Z
commit: 8dbea7a4d9ef9292e65927ec63abf1019d1083bf
run: go test -count=1 -run TestT0SelfChecks/REC-M ./tests/t0

## Observed

- postgres: recovery materials exported with no manager process and validated offline
- postgres: reconcile listed intent_4d72e52c8d2024ec6264535df61d681a and intent_6a8e0fb94c4ee5bc226886ea63721576 without mutating the management state
- postgres: the recovered manager took epoch 2 and the enrolled agent reconnected without re-enrollment
- postgres: the offline material still validated with the management database withdrawn
- mysql: recovery materials exported with no manager process and validated offline
- mysql: reconcile listed intent_b4a63b3ca296fa200358c8a3d16ba50c and intent_dc5a2a966052101b3a8cbb630926f98f without mutating the management state
- mysql: the recovered manager took epoch 2 and the enrolled agent reconnected without re-enrollment
- mysql: the offline material still validated with the management database withdrawn
