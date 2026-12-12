# T0 implementation self-check — AUD-M on the EL8 floor

case: AUD-M
tier: T0
substrate: the EL8 floor (rockylinux:8), containers on a developer workstation or CI, one management database process per engine
fault_class: in-guest
engines: postgres, mysql
what_it_proves: A critical management effect is refused to its caller before any native effect when its durable attributable audit row cannot be written, no operation, step or intent is written, the in-flight work keeps a readable disposition with its holder, fence and lease, and the same effect is admitted and attributed once durable audit is writable.
what_it_does_not_prove: The accepted estate audit buffer under load: no buffer-limit exhaustion, no sustained write failure at a declared limit, no EL9 guest, no native data-plane audit sink and no claim that the console message alone gates an effect.
not_a_ledger_row: true
recorded_at: 2026-12-12T09:17:16Z
commit: 8dbea7a4d9ef9292e65927ec63abf1019d1083bf
run: go test -count=1 -run TestT0SelfChecks/AUD-M ./tests/t0

## Observed

- postgres: with the durable audit store withheld the submission was refused to the caller and wrote no operation, step or intent
- postgres: the in-flight work kept its disposition executing at fence 1 held by agent-aud-m-inflight with its attempt issued and its lease recorded
- postgres: reads kept serving the in-flight operation while the refusal was raised, so the refusal was not console-only
- postgres: the same effect was admitted and attributed once the audit store was writable, and the chain verified
- mysql: with the durable audit store withheld the submission was refused to the caller and wrote no operation, step or intent
- mysql: the in-flight work kept its disposition executing at fence 1 held by agent-aud-m-inflight with its attempt issued and its lease recorded
- mysql: reads kept serving the in-flight operation while the refusal was raised, so the refusal was not console-only
- mysql: the same effect was admitted and attributed once the audit store was writable, and the chain verified
