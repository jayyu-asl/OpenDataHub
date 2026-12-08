# Native configuration is admitted one key at a time and tagged native

- Status: accepted
- Date: 2026-12-08

A Role Configuration Group carries three layers per Service Role Instance: the baseline, the per-instance override and the native snippet. The native snippet sits above the override, so for a given key the effective value is the snippet's when one is recorded, the instance's override otherwise, and the baseline otherwise. The diff names the winner per key and carries the value each layer holds for it, so a key that the baseline, the override and a snippet all set is shown with all three rather than collapsed into the effective value.

A native snippet is entered as exactly one key and one value, on one instance, through its own route; the request document has no field that can carry a file, a path to import or a body of lines. A value that contains a line break is refused with `whole_file_not_admitted`, and a document that names `file`, `contents`, `content`, `path`, `import` or `template` is refused with the same reason naming the field, so a pasted whole file has no entry point and is also refused when it is tried. The route's shape, not only the refusal, is what makes a whole file unrepresentable: there is no bulk form of the operation.

A native value is validated exactly as a modelled one, by the same typed surface the definition declares — the same `int` range, the same `bool` spelling, the same `enum` membership, the same absolute-path and secret-reference rules, and the same rule that a key the role's templates do not render is refused. Entry validation and plan-time validation are the same function, so a value refused at entry is refused again when the change is computed, and a value that is valid alone but impossible in the placement — two voters on one host sharing a client port, or a secret written as a literal — is refused at plan time with the key and the instance named. A native key is a key of the typed surface; the snippet is a layer over that surface, not a way to introduce a key the definition never declared, so the approved baseline cannot be bypassed through the advanced area.

The snippet is a configuration input and nothing else. It never touches a bundle or its activation state, never widens a privilege entry, and never becomes a free-form command: it is a value written into a rendered configuration file whose digest is recorded with the change. Migration `1640` records each snippet with its own identity, the cluster, the definition and its major, the role, the instance, the key, the layer as the literal `native`, the value, a digest of it, the actor and the moment. The audit row carries the definition, role, instance, key, the layer `native` and the value digest, and no value at all, so a later reader can tell the snippet from a modelled value without reading a secret out of the chain; a `secret_ref` surface value is a reference by validation, so the rendered file is the only place a value is written and even there it is the reference.

Adding or removing a snippet is not itself a configuration change: it records the input and its audit row, and the next computed change renders it, records the three layers in its diff, and names the layer that won. A submitted change that carries the same native snippet as the last recorded version is refused as `no_change`, because the previous state the diff is computed against is the last recorded version's effective values, not the stored inputs.

Decided on [Spec ③ — native snippets are admitted one key at a time](https://github.com/jayyu-asl/OpenDataHub/issues/144), under [Spec ③ — Component definitions, adapters and declared configuration](https://github.com/jayyu-asl/OpenDataHub/issues/79) and the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **A native snippet is a third layer over the typed surface, one key at a time, above the override.** Chosen: the advanced setting is still validated, still rendered, still versioned and diffed, and the audit and the diff tag it so a modelled value and a native one are never confused.
2. **A native area that accepts a configuration file body.** Rejected: a whole file is exactly the bypass the ticket forbids — it would carry keys the definition never declared, unvalidated, and the diff could not name a winner per key.
3. **Native snippets as a fourth store beside the baseline with their own state machine.** Rejected: the Role Configuration Group is one baseline with layers; a second store would give the same rendered file two owners and two diffs.
4. **Native snippets below the override.** Rejected: an advanced operator value that the per-instance override silently wins over is a value that does not take effect, and the diff would name the override for a key the operator entered natively.
5. **Free-form keys outside the typed surface, appended to the rendered file.** Rejected for now: a key with no declared type has no range to validate against, so "validated like a modelled value" would not be true; admitting unmodelled keys is a surface change that belongs in a definition major.

## Consequences

- The diff document and the recorded change carry `baseline`, `override` and `native` per entry, and `layer` names the effective one; a client that only read `before` and `after` still works.
- `internal/configuration` refuses a multi-line native value with `whole_file_not_admitted`, a key the surface does not declare with `key_outside_surface`, and a key the templates do not render with `key_not_rendered`, in the same words a baseline value gets.
- The previous state a change is diffed against is the last recorded version's rendered values, so a snippet added since that version appears in the next diff and then stops appearing once it has been recorded.
- Migration `1640` adds `configuration_native_snippet` to both engines with a uniqueness constraint on the cluster, definition, major, role, instance and key, so one key has one native value and re-entering it replaces it under a new identity and a new audit row.
- A native snippet names one instance; a value meant for every instance is the baseline's, and a value meant for one instance on top of the baseline is still available as an override for keys the definition models.
