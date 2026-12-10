# The submitter approves the plan, and the operator confirms the digest it observed

- Status: accepted
- Date: 2026-12-10

`approved_by` and `approved_at` named two different things in two records that sit one click apart. On the operation record they are the acting principal approving its own plan at submission — the PRD's approved intent, where `requested_by` and `approved_by` carry the same identity and no second person is involved. On the drift record they were the moment an operator stated which digest it had seen on the host and asked for the recorded content back. Read side by side, the drift record implied a second party reviewing the first party's act, and the product has no approval process: the restore request's echoed observed digest is the whole of the confirmation.

So the two records keep different words. **The submitter approves its own plan at submission**, and the operation record's `approved_by` and `approved_at` keep those names unchanged. **The operator confirms the digest it observed**, and the drift record's fields are `confirmed_by` and `confirmed_at` in the column, in the Go struct, in the read model and in the published API document. A restore still re-observes before it writes, records the digest it confirmed, and attributes that confirmation to the identity that echoed it, so the audit row says what was seen and when without inventing an approver.

The stable refusals do not move with the fields. A restore without the echoed digest is refused with `approval_required` and one whose echo no longer matches is refused with `approval_stale`, both with the parameters they carry today, because a refusal code is a table entry a client keys on and this change adds no step to the product. A drift is still detected by comparing the effective digest with the distributed one, and a distribution still refuses with `drift_pending` while a drift is open instead of overwriting a deliberate intervention.

The role-instance state stops carrying the same ambiguity. Its `service` column held the Component Definition's id, with `definition_major` beside it, so it becomes `definition_id`, and its read model says `definition`. The component operation keeps `service` in its addressing, its path and its records, where it names the operation's own subject.

The same change family keys every state row the platform keeps about a host on the host's identity: `role_instance_state`, `configuration_instance_state`, `configuration_drift` and `configuration_native_snippet` carry `host_id` with a foreign key to `host`, in new migration versions on both engines and never by editing an applied one. The configuration group is untouched, because it has no host dimension.

Decided on [Spec ③ follow-ups — State keys on the host's identity, and the two renames](https://github.com/jayyu-asl/OpenDataHub/issues/157), under [Spec ③ follow-ups — The Agent executes every host action](https://github.com/jayyu-asl/OpenDataHub/issues/153) and the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **Rename both records to `confirmed_*`.** Rejected: the operation record would lose the PRD's approved intent, where the submitter's approval of its own plan is the decision that the plan is what will run.
2. **Rename both records to `approved_*`.** Rejected: the drift record would keep implying a second party, which is the reading this change exists to remove.
3. **Add an approval route the restore consumes before it writes.** Rejected: no PRD requirement calls for one, the product has no approval process, and the echoed digest already states what the operator saw.
4. **Rename the stable refusals with the fields.** Rejected: `approval_required` and `approval_stale` are client-visible codes; a client keys on them, and the refusal they name is a missing or stale confirmation, not a missing approver.
5. **Document the meaning and keep the drift record's `approved_*`.** Rejected: the reader of a drift record sees the field name, not the ADR, and the word would go on suggesting an approver.

## Consequences

- A client that read `approved_by` or `approved_at` from a drift record reads `confirmed_by` or `confirmed_at`; the operation record's `approved_by` and `approved_at` are unchanged, and the restore request still echoes the digest it confirms.
- Migration `1700` adds the host identity to the four state surfaces on both engines, backfills it from the DNS name each row carried, and drops a row no host row answers to, because such a row has no identity to carry forward. Migration `1710` performs both renames. No applied migration is rewritten.
- A host's DNS name is now display data resolved through the host row, so renaming a host leaves its role-instance state, its configuration state, its drift records and its native snippets attached to it.
- The native snippet's uniqueness becomes one row per cluster, definition, major, role, host, instance and key, so one key still has one value on one host.
- The restore audit row records the digest the operator confirmed rather than the digest it approved.
