# The per-bundle `sha256sum --check` entry leaves List A; the Manager's recorded content-digest check is the W2 gate

- Status: accepted
- Date: 2026-12-05
- Vocabulary: ADR-0033 — List A is the manager's list, List B the agent's.

ADR-0018's literal layout made W2 a per-bundle pair of install entries and kept a `sha256sum --check <payload-identity-root>/SHA256SUMS` entry in front of them, so that a bundle's own digest list is verified before any of its content is installed. Nothing executed those entries, so the property was never exercised. The offline install operation that now executes them found that the digest entry cannot succeed on any host.

`sha256sum --check` resolves the names listed in the file against the working directory of the process it runs in, not against the directory the file lives in. Reproduced with GNU coreutils in a `rockylinux:9` container: `cd /opt/odh/bundles/hadoop-3.5.0 && sha256sum --check ./SHA256SUMS` exits `0` for a list of relative names, while the same file checked from any other directory exits `1` with `WARNING: 1 listed file could not be read`. The Manager runs the entry as `sudo -n <entry argv>` over the verified SSH route, and `sudo` does not change the working directory: the process starts in principal A's home, which is not the bundle directory, and List A cannot carry a working directory or a shell `cd`, because its entries are literal command lines and an entry that could change directory would admit every path behind it. Absolute names inside `SHA256SUMS` do not close the gap either: the bundle directory is derived from the payload identity, the identity is the content digest over every file in the tree including `SHA256SUMS`, and a file that names its own directory would have to be written before the name it must contain exists.

The list therefore carries no per-bundle `sha256sum --check` entry. Six entries leave List A — one per emitted component bundle — and nothing takes their place: the configuration and unit install entries of W2, their wildcard positions and their destinations are unchanged. This is a narrowing. No entry is widened, no argument becomes variable, no wildcard position is added and no principal gains anything it did not carry.

The digest gate for W2 is the Manager's own recorded check, and it is stronger than the entry it replaces. Before any W2 entry runs, the offline install reads the placed tree over the same unprivileged route it uses for the placed documents — `find <payload root> -type f`, then one `cat` per file — rebuilds `[]distribution.Entry` from the relative paths and the bytes, reproduces `distribution.ContentDigest` and compares it with the identity the signed distribution pins. A tree that does not reproduce the pinned identity is refused with `wrong_target_state`, the recorded code as the reason and no entry executed, and the refusal is written through the distribution verification seam (`digest_mismatch`, `media_damaged`, `unknown_artifact`) into the management audit chain. The check covers every byte of the payload, not only the files a release happened to list, and it compares against the signed manifest rather than against a file that travels with the payload.

Reading the payload over the route is not a widening. `find` and `cat` are unprivileged reads performed as principal A, the same reads the delivery operation already performs for the placed role manifest and its schema, and they write nothing.

Decided on [Spec ② — install a Component Bundle's payload and unit files through the W2 entries](https://github.com/jayyu-asl/OpenDataHub/issues/120), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76). This narrows the emitted list ADR-0018 describes; ADR-0018's layout, its wildcard positions and the rest of List A stand.

## Considered options

1. **Drop the per-bundle digest entry and record the Manager-side content-digest check as the W2 gate.** Chosen: the check reads the bytes that are actually placed, over the route the Manager already trusts, and refuses before any entry runs, so the property ADR-0018 wanted is enforced by the operation rather than by an entry that cannot verify anything.
2. **Keep the entry and run it with a working directory.** Rejected: a working directory would have to travel in the entry's argv or in the route, and either would turn a literal entry into one that reaches relative paths an operator never reviewed; List A admits no shell and no `cd` for that reason.
3. **Keep the entry and require absolute names in `SHA256SUMS`.** Rejected as circular: the directory name is derived from the payload identity, and the identity covers `SHA256SUMS` itself.
4. **Treat a failed digest entry as satisfied because the Manager verified the payload.** Rejected: an effect that did not happen is not recorded as an effect. The Manager refuses on the entry's own exit status and names it like any other failed command; nothing is inferred from an earlier verification.
5. **Leave the entry in the list and unused.** Rejected: an entry no operation executes is a claim a reviewer cannot check, and it was the reason the property went unenforced in the first place.

## Consequences

- **The digest guarantee moves to the operation.** A payload that does not reproduce the pinned identity is refused before any entry runs, the refusal is recorded with the distribution codes, and the operation reports `wrong_target_state`.
- **Six entries leave List A and the goldens shrink with them.** `contracts/privilege/golden/etc/sudoers.d/odh-manager` carries the install entries only, and `sha256sum` is no longer an executable any emitted list may carry.
- **The check costs one listing and one read per payload file per bundle.** That traffic crosses the verified route in the clear only in the sense that it is the route's own channel; it carries no secret, and the payload is public release material.
- **A release still ships `SHA256SUMS` if it wants one.** Nothing reads it. The released identity, not the file, is what the Manager verifies, so a bundle's own checksum list is an integrity aid for an operator, never the product's gate.
- **The W2 digest property is enforced for the roles a host intends.** The operation resolves a bundle only for the families the host's intended roles belong to; a bundle no intended role names is never placed and never verified, which is what the host asked for.
