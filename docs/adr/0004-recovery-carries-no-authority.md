# Recovery Materials carry what management needs to come back and no authority

- Status: accepted
- Date: 2026-12-04

The customer-held Recovery Package is an age-encrypted document holding the controller DNS name, the controller chain and its fingerprint, the trust anchors, the sealed keystore document, the schema versions with their checksums and an optional native dump digest, and an operations export of unresolved intents and stale ownership. It carries no identity, no grant, no session, no bearer or bootstrap token, no password and no policy snapshot. Restoring a package can bring a Manager back; it can never restore the right to act.

Authorization therefore comes from two places after a recovery, as it does on any other day: the keystore, which holds the controller identity, the offline root and the admitted customer roots that decide which leaf is trusted, and the management database, whose identity and revocation rows decide which principal and which host may act. Restoring the trust anchors admits trust material only; a revoked identity stays revoked because it was never in the package, and a revoked host certificate stays refused because the authorization set is the database.

The offline commands run against the package and the local filesystem alone. `recover trust` and `recover keystore` verify the package chain against the anchors and the keystore's active generation before they write anything, `recover db` compares the recorded versions and checksums with the migration set embedded in the binary, and `reconcile` lists unresolved intents and stale ownership, oldest lease first, without mutating anything. Missing, stale, corrupt or mismatched material refuses the affected change and names the material at fault; no command repairs silently and no command consults a running Manager. A recovered Manager then starts from observed state: it takes one Controller Epoch, a second instance stays standby, and enrolled Agents reconnect because the same DNS name is signed from the same intermediate generation.

Decided on [the management plane specification](https://github.com/jayyu-asl/OpenDataHub/issues/77), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **Package plus policy and identity snapshot.** Rejected: it makes the package a copy of the authority set, so a stolen or stale package becomes a way to resurrect a revoked administrator, and the package then has to be guarded like the database instead of like a certificate.
2. **Package without the sealed keystore, re-issuing the controller identity on recovery.** Rejected: the intermediate generation is what makes enrolled Agents reconnect without re-enrollment, and the offline ceremony that signs it is not available on a dead host.
3. **Recovery by restoring the database alone.** Rejected: the database is the authority record, not the identity; without the keystore no leaf verifies and no Agent reconnects.
4. **An automated in-band recovery path over the Manager API.** Rejected: the case this exists for is a dead Manager host with an unreachable management database, so every step has to work offline and be inspectable before it acts.

## Consequences

- The package is safe to hand to a customer and to store beside a backup: it is evidence of trust, not a credential.
- A recovery never widens authorization. An operator who lost every credential recovers the platform and then creates the first administrator again through the bootstrap token, which is the same single-use path as a fresh deployment.
- Authorization keeps one spelling: the keystore decides which leaf and which root are trusted, and the database decides which principal and which revocation row is in force. Recovery adds no third authority set that would have to be kept in step with the other two.
- `reconcile` runs before any mutation. Recovery starts from observed state and never replays an attempt to discover what happened.
- A package whose controller chain is older than the keystore's active generation, whose schema versions or checksums the binary does not embed, whose dump digest does not match, or whose operations export is more than a day old refuses the affected command and names the material; an operator regenerates the package instead of repairing it.
