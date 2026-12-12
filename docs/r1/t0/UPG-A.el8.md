# T0 implementation self-check — UPG-A on the EL8 floor

case: UPG-A
tier: T0
substrate: the EL8 floor (rockylinux:8), containers on a developer workstation or CI, one management database process per engine
fault_class: in-guest
engines: postgres, mysql
what_it_proves: The four hour window is bounded by the persisted transition start and by the database clock, and a recorded expiry is never overruled by a later clock read: inside the window an old agent is admitted only for heartbeats and for results of already issued work while its new claims are refused, at and after expiry compatibility is refused and the outstanding work is reconciled to unresolved, and an undeclared pair is rejected.
what_it_does_not_prove: Cross-release compatibility: no real old agent binary, no release artifact, no EL9 guest, and no claim that any version pair outside the recorded transition is supported or that in-flight work survives a real upgrade.
not_a_ledger_row: true
recorded_at: 2026-12-12T09:17:19Z
commit: 8dbea7a4d9ef9292e65927ec63abf1019d1083bf
run: go test -count=1 -run TestT0SelfChecks/UPG-A ./tests/t0

## Observed

- postgres: inside the controlled four hour window the old agent was admitted for a heartbeat and for the result of already issued work, and its claim for new work was refused with compatibility_window
- postgres: at and after expiry the same agent was refused with compatibility_expired and intent_a153d8bc22d8acb8570982cfb363ca3a was reconciled to unresolved with its attempt abandoned
- postgres: a manager on the database clock refused the transition that the controlled clock had already recorded as expired, so a recorded expiry was never overruled
- postgres: a restarted manager judged the persisted transition start on the database clock, did not reset it, and refused at and after expiry
- postgres: an undeclared pair was rejected with pair_unsupported
- mysql: inside the controlled four hour window the old agent was admitted for a heartbeat and for the result of already issued work, and its claim for new work was refused with compatibility_window
- mysql: at and after expiry the same agent was refused with compatibility_expired and intent_907944a042afdbc5eca887f626312837 was reconciled to unresolved with its attempt abandoned
- mysql: a manager on the database clock refused the transition that the controlled clock had already recorded as expired, so a recorded expiry was never overruled
- mysql: a restarted manager judged the persisted transition start on the database clock, did not reset it, and refused at and after expiry
- mysql: an undeclared pair was rejected with pair_unsupported
