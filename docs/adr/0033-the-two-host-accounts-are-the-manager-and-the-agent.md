# The two host accounts are the manager and the agent

- Status: accepted
- Date: 2026-12-09

`principal` was a borrowed word. In the role manifest it held exactly three fields — the account name, its group and its home — so it described a local Unix account and nothing more. R1 ships FreeIPA and Kerberos, where "principal" means the identity in the realm, and `api.Principal` already named the authenticated API caller. One word named three things, and the privilege artefacts inherited the confusion: two files whose whole content is a Unix account and the commands it may run were reviewed under the letters A and B, which name neither the account nor the responsibility.

The two host accounts are the **manager** and the **agent**. No artefact says the old letters again.

The role manifest section `principals` becomes `accounts`, keyed `manager` and `agent`, each carrying `{name, group, home}`; `#/$defs/principal` becomes `#/$defs/account`; `schema_version` moves 1 → 2 with no alias for the old shape, so a manifest at the old shape is refused by the published schema rather than half-read. `checkPrincipals` becomes `checkAccounts` and its refusal now reads that the manager and the agent share one account. Every other field that named a key of that map — the role privilege, the wildcard and both bootstrap declarations — is named `account` too.

The wire collapses to the account. The handoff `ListSummary` drops `principal` and keeps `account`, `path`, `notes_path` and `entries`; `coverage.Placement`, `coverage.Gap` and `coverage.ListSummary` drop it as well, so a handoff packet carries no `"principal"` key anywhere. In Go, `privilege.Entry` keeps only `Command`, `privilege.List` keeps only `Account`, and a sudoers line is rendered from `List.Account`, so a line cannot name an account other than the one in its own file. `Manager` and `Agent` survive as the keys of `accounts`, declared beside the schema that requires them.

The stable refusal `principal_a_absent` becomes `manager_account_absent` in `internal/bootstrap`, `internal/roleprep` and `internal/component`. The renaming reaches six more identifiers a client or a record can see, and they move with it: the preflight reason `principal_not_read` becomes `manager_not_read`, the handoff boundary `principal_a_is_created_only_when_absent` becomes `the_manager_account_is_created_only_when_absent`, the privilege rule `forbidden_principal` becomes `forbidden_account`, and the manifest rules `principal_is_component_identity`, `principal_home_outside_the_home_root` and `bootstrap_principal_unknown` become `account_is_component_identity`, `account_home_outside_the_home_root` and `bootstrap_account_unknown`. The bootstrap plan's `principals` step becomes `accounts` — the name role preparation already uses — because a step id is a recorded target reference and the word would otherwise survive in the operation record. A refusal or reason code is a table entry a client may key on, so all of this is changed as a code-table change and recorded as one here.

The property, restated: **which entry belongs in which list follows the division of labour.** The manager places, enables and controls the management plane; the agent operates the role units. An entry exists in exactly one list because one responsibility requires it. When a responsibility moves, its entries move with it and the reason is recorded. The two lists are not required to be disjoint by command text.

The old ADRs cannot be renamed: `scripts/check-adr-dates.sh` dates a path by its first commit without `--follow`, so a rename re-dates the decision, and `scripts/check-adr.sh` resolves every `ADR-NNNN` reference to `docs/adr/NNNN-*.md`, so deleting and recreating one breaks references it cannot rewrite. Each record that names the old vocabulary therefore carries one pointer line under its date — `- Vocabulary: ADR-0033 — List A is the manager's list, List B the agent's.` — and the T0 records under `docs/r1/t0/` stay exactly as the runs wrote them. A test fails on any other occurrence, in code, contracts, generated artefacts or the live documents.

Decided on [The two host accounts are the manager and the agent, and no artefact says List A/B or principal](https://github.com/jayyu-asl/OpenDataHub/issues/151), surfaced while resolving [Spec ③ follow-ups](https://github.com/jayyu-asl/OpenDataHub/issues/148) under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **Rename the concept to the two host accounts, keyed by role.** Chosen: the manifest, the wire and the generator then name the Unix account they act on, and the collision with Kerberos principals and with `api.Principal` disappears without renaming either of them.
2. **Keep the field names and change only the values.** Rejected: the wire and the manifest would still say `principal`, so the collision that caused the confusion survives the change.
3. **Name the word after the account (`odh-manager`, `odh-agent`).** Rejected: those names are manifest data. A name-based word is wrong the day an account is renamed, and the two accounts are already renameable through `platform.json`.
4. **Accept the old letters as an alias for one schema version.** Rejected: two vocabularies at once is the failure this decision exists to remove.

## Consequences

- A role manifest at `schema_version` 1 is refused; the generator, the fixtures and the seam tests move in the same change.
- A client that read `principal` from `coverage` or from the handoff packet's list summary reads `account` instead, and a client that keyed on `principal_a_absent` keys on `manager_account_absent`.
- `api.Principal`, the authenticated caller, keeps its name; with the host-account word gone it means only what it says.
- The prepared-host contract at `contracts/host/host-contract.schema.json` and `internal/preflight` keep their own `principals` — the `install` and `agent` entries of a different document, which names no letter and no role. The test that guards this decision is scoped to the role manifest's vocabulary, the privilege artefacts, the wire and the live documents, and does not reach that document.
- The T0 records under `docs/r1/t0/` are frozen evidence of runs that used the old words. They are not rewritten; the pointer lines in the ADRs are how a reader reaches this decision from them.
