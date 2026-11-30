# Durable management operations — concrete state contract

Prototype for [Define durable management operations and dual-SQL state contracts](https://github.com/jayyu-asl/OpenDataHub/issues/25). Throwaway: this is the artifact a human reacts to before the decision is recorded, not an implementation. No statement in it has been executed against a real database.

## 1. What this answers

One approved management action ("restart these three DataNode role instances") has to survive: a controller crash, a lost reply from an agent, a lease that expires while the native action is still running, an operator cancelling halfway, and a database whose COMMIT reply was lost. The question is the *minimum* durable record set and SQL that makes every one of those outcomes attributable and never silently wrong.

## 2. Records

Five authoritative records, three supporting.

| Record | Holds | Why it is separate |
| --- | --- | --- |
| `operation` | Immutable approved plan snapshot (`plan_digest` + `plan_snapshot`), scope, approver, `idempotency_key` | Approved intent must outlive every attempt; the key is also what resolves a lost COMMIT reply |
| `operation_step` | Ordered wave, `depends_on` edges | Grouped progress and batch cancellation live at this level |
| `target_intent` | Desired end state, declared success probe, effect class, current state, `fence`, holder, lease | The only place a terminal outcome is decided |
| `attempt` | One authorized execution per `(intent, fence)`, command digest, issued/ack/result times | Delivery history; a unique index makes duplicate delivery detectable |
| `observation` | Native evidence: source (agent or controller), probe, observed state, `satisfies_success`, DB timestamp | Outcomes are decided by evidence, not by replies or labels |
| `controller_epoch` | Which controller may write management state, and until when | Restart and a second accidental controller are the same problem |
| `management_audit` | Append-only, hash-chained critical action log | Audit failure must abort the action it records |
| `schema_migration` | Applied version + checksum per engine | Version parity and restartability |

## 3. State machines

`target_intent.state`:

```
not_run ──claim──▶ claimed ──issued──▶ executing ──success observation──▶ completed
   ▲                  │                   │
   │                  │ lease expired     ├──attributable native failure──▶ failed
   │                  ▼                   │
   └──retry (effect_class allows)── unresolved ◀──no reply / no evidence──┘
                       │
                       └──cancel requested──▶ cancelling ──observed stop──▶ cancelled
                                                 │
                                                 └──not observed──▶ stays cancelling (or unresolved)
```

- `completed`, `failed`, `cancelled` are terminal and never left.
- `unresolved` is open, not a synonym for failed: the central record says "we do not know", and only an observation, a retry allowed by `effect_class`, or an operator decision moves it.
- `cancelling` is not terminal. A stop request is not proof of stopping.

`attempt.state`: `issued → acked → result_received`, or `abandoned` (lease lost), or `superseded` (a later fence took the intent). A `superseded` attempt's late result is stored as an observation with `terminal = false`; it never changes the intent.

`operation.state`: `approved → running → {completed | failed | unresolved | cancelled}`, with `cancelling` accepted at any non-terminal point.

## 4. The statements that carry the contract

Placeholders differ (`$1` vs `?`); the SQL text is otherwise the same. Every statement runs in its own short transaction — never across a native call.

### 4.1 Claim one target

```sql
SELECT intent_id
  FROM target_intent
 WHERE state IN ('not_run', 'unresolved')
 ORDER BY intent_id
 LIMIT 1
   FOR UPDATE SKIP LOCKED;
```

```sql
UPDATE target_intent
   SET state = 'claimed',
       fence = fence + 1,
       holder = :holder,
       heartbeat_at = CURRENT_TIMESTAMP(6),
       lease_expires_at = CURRENT_TIMESTAMP(6) + :lease_seconds,
       attempt_count = attempt_count + 1
 WHERE intent_id = :intent_id
   AND state IN ('not_run', 'unresolved')
   AND (lease_expires_at IS NULL OR lease_expires_at < CURRENT_TIMESTAMP(6));
```

Two workers racing produce exactly one winner: the loser's row is skipped, and its `UPDATE` matches nothing.

### 4.2 Renew (heartbeat)

```sql
UPDATE target_intent
   SET heartbeat_at = CURRENT_TIMESTAMP(6),
       lease_expires_at = CURRENT_TIMESTAMP(6) + :lease_seconds
 WHERE intent_id = :intent_id AND holder = :holder AND fence = :fence;
```

Zero rows means ownership is gone. The worker stops; it does not retry the statement, and it does not send another command.

### 4.3 Take over an expired lease

```sql
UPDATE target_intent
   SET fence = fence + 1,
       holder = :new_holder,
       heartbeat_at = CURRENT_TIMESTAMP(6),
       lease_expires_at = CURRENT_TIMESTAMP(6) + :lease_seconds
 WHERE intent_id = :intent_id
   AND lease_expires_at < CURRENT_TIMESTAMP(6);
```

The fence increment is the whole point: the old holder may still be running. Its result will not match.

### 4.4 Accept a result (with its evidence)

```sql
INSERT INTO observation (observation_id, intent_id, attempt_id, source, probe,
                         observed_state, satisfies_success, evidence_digest, terminal)
VALUES (:obs, :intent, :attempt, :source, :probe, :state, :satisfies, :digest, TRUE);
```

```sql
UPDATE target_intent
   SET state = :terminal_state,
       terminal_observation_id = :obs
 WHERE intent_id = :intent
   AND holder = :holder
   AND fence = :fence
   AND state IN ('claimed', 'executing');
```

Zero rows means the fence moved. The observation stays, marked non-terminal, and the audit records a rejected stale result. The two statements commit together.

### 4.5 Idempotent intent creation (and lost-COMMIT recovery)

PostgreSQL:

```sql
INSERT INTO operation (operation_id, idempotency_key, ...)
VALUES (...) ON CONFLICT (idempotency_key) DO NOTHING;
```

MySQL: issue the plain `INSERT` and treat duplicate-key error 1062 as "already exists"; `INSERT IGNORE` is not used because it also swallows other errors.

Either way the next statement is the same, and it is what turns an ambiguous COMMIT into a fact:

```sql
SELECT operation_id, state FROM operation WHERE idempotency_key = :key;
```

### 4.6 Cancel

```sql
UPDATE operation SET state = 'cancelling' WHERE operation_id = :op AND state IN ('approved', 'running');
UPDATE target_intent SET cancel_requested_at = CURRENT_TIMESTAMP(6)
 WHERE step_id IN (SELECT step_id FROM operation_step WHERE operation_id = :op)
   AND state IN ('not_run', 'claimed', 'executing', 'unresolved');
```

`state` is untouched: the worker sees `cancel_requested_at`, sends a stop, and keeps the intent in `cancelling` until an observation proves the native action stopped.

### 4.7 Progress

Derived, never stored:

```sql
SELECT state, COUNT(*) FROM target_intent
 WHERE step_id IN (SELECT step_id FROM operation_step WHERE operation_id = :op)
 GROUP BY state;
```

### 4.8 Take the controller epoch

```sql
UPDATE controller_epoch
   SET epoch_value = epoch_value + 1,
       holder = :holder,
       heartbeat_at = CURRENT_TIMESTAMP(6),
       expires_at = CURRENT_TIMESTAMP(6) + :epoch_seconds
 WHERE epoch_id = 1 AND (expires_at < CURRENT_TIMESTAMP(6) OR holder = :holder);
```

Zero rows means another controller is live. The process starts read-only and refuses management writes.

## 5. Engine assumptions, stated separately

| Aspect | PostgreSQL 16 | MySQL 8.4 LTS |
| --- | --- | --- |
| Isolation | Default is Read Committed; set explicitly per transaction | Default is Repeatable Read; set `READ COMMITTED` per transaction |
| Claim locks | `FOR UPDATE SKIP LOCKED` takes row locks plus a `ROW SHARE` table lock | Same clause, no gap locks once the transaction is Read Committed |
| Idempotent insert | `ON CONFLICT (key) DO NOTHING` | Duplicate-key 1062, then read back |
| Time | `timestamptz`, `now()` in UTC | `datetime(6)`, session `time_zone = '+00:00'`, `CURRENT_TIMESTAMP(6)` |
| DDL | Transactional | Implicit commit per statement; atomic per statement since 8.0 |
| Deadlock | SQLSTATE 40P01, statement rolled back | Error 1213, whole transaction rolled back |
| Lock wait | `lock_timeout`, `deadlock_timeout` | `innodb_lock_wait_timeout` |
| Migration lock | `pg_advisory_lock` | `GET_LOCK` |
| Lost reply after COMMIT | Read back by `idempotency_key` | Read back by `idempotency_key` |
| Migration failure | Rolls back; no partial DDL | One statement may have landed; every migration is restartable |

Session-level locks are used only to serialize migrations. Work ownership never uses them: they vanish with the connection and cannot fence a stale holder.

## 6. Worked trace — restart three DataNodes, with one lost reply

1. Operator approves a plan; `operation` + one `step` + three `target_intent` rows (`not_run`, `effect_class = idempotent`, `success_probe = systemd-active`).
2. Worker claims target A: `fence 1`, lease 60 s. Issues `restart` to the agent with `(attempt_id, fence 1, command_digest)`. Agent records it in bbolt and runs it.
3. Agent's result message is lost. Target A sits in `executing`. The controller does not mark it failed.
4. The controller is killed. Its epoch expires. A new controller starts, takes `epoch_value + 1`, sees A with an expired lease, takes it over with `fence 2`, and runs the success probe.
5. The probe says the process is active. An observation with `satisfies_success = true` commits with A → `completed`, `terminal_observation_id` set. The old attempt is `superseded`; when the old agent finally redelivers its recorded result, it matches `fence 1`, is stored as non-terminal evidence, and the audit records it as stale.
6. Target B's probe shows the process still in its pre-restart state. `effect_class = idempotent` allows the retry: new attempt, `fence 3`, same outcome path.
7. Target C's restart fails natively (`systemctl` refusal captured by the agent). Attributable native error, so C → `failed`, and its dependent step stops.
8. Operator cancels the operation. `cancel_requested_at` is set on the remaining intents; each goes to `cancelling`. Only the ones the probe proves stopped become `cancelled`; the rest stay visible as `cancelling` or `unresolved`, never as a false "cancelled".

## 7. Invariants

1. No terminal state without evidence: `completed` needs an observation satisfying the declared probe; `failed` needs attributable native evidence; `cancelled` needs observed stopping or proof of never starting.
2. Every accepted result matches the current `(holder, fence)`.
3. `fence` increases monotonically per intent and is never reused; `attempt` is unique per `(intent, fence)`.
4. A controller without a valid epoch performs no management writes.
5. Every expiry comparison uses the database clock.
6. A terminal intent never changes state.
7. A critical state change and its audit row commit in one transaction; audit failure aborts the change.
8. Retrying a non-idempotent step requires an observation first.
9. Cancellation is requested until observed.
10. Every migration version exists for both engines with the same number, and a mismatch stops startup.

## 8. Required real-backend tests (specified, not run)

| Test | PostgreSQL | MySQL |
| --- | --- | --- |
| Concurrent claim: two workers, one row | no double claim | no double claim |
| Lease expiry mid-flight, takeover, late result | late result non-terminal | late result non-terminal |
| Controller killed after COMMIT, reply lost | no duplicate operation | no duplicate operation |
| Injected deadlock between two claim transactions | bounded retry, lease intact | 1213 rollback, bounded retry |
| Migration interrupted mid-statement | rollback, clean restart | restartable, version parity gate |
| Audit insert failure | operation refused | operation refused |
| Cancellation race with lost reply | stays `cancelling` | stays `cancelling` |
| Duplicate `idempotency_key` with different payload | refused | refused |
| Session time zone set to non-UTC | expiry still correct | expiry still correct |

## 9. Deliberately absent

No queue table, no Redis, no workflow engine, no scheduler, no cross-operation transaction, no automatic rollback, no agent-side record schema (owned by [#26](https://github.com/jayyu-asl/OpenDataHub/issues/26)), no claim of exactly-once native effect.
