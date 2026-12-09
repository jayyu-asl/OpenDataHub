# A feature release Rn ships as `0.<n>.<patch>`, and 1.0 is the first customer release

- Status: accepted
- Date: 2026-12-10

The Platform Distribution carries one release version in `distribution.version`, one media revision in `media_revision`, and an application artifact for the Manager and the Agent. They follow one scheme: `distribution.version` is `0.<n>.<patch>` where `n` is the feature release number, `media_revision` is `<distribution.version>-r<n>`, and every application artifact's `version` equals `distribution.version`. R1 is therefore `0.1.0` with media revision `0.1.0-r1`. The patch digit moves within a release for a rebuilt application or a corrected delivery; the minor digit moves only when the feature allocation moves to R2, R3 and so on. An application artifact carries no `planned_version`: its plan value is a constraint against the distribution version and the release scheme, not a literal of its own, so writing one would state the same fact twice and let the two disagree.

The reason is that 1.0 is not R1. The PRD makes R1–R8 internal implementation and acceptance stages and fixes 1.0 as the first customer release once the complete accepted PRD is implemented and the integrated publication gates pass ([ODH-PLAN-001](https://github.com/jayyu-asl/OpenDataHub/issues/29), [first customer release decision](https://github.com/jayyu-asl/OpenDataHub/issues/76)). A manifest that says 1.0.0 at R1 would claim a completed product and a customer release that the roadmap has not reached. The build check reads the release scheme and refuses `1.0.0` while the distribution is at R1, so the claim cannot return through an edit or a convention nobody restates. When the first customer release is admitted, a new release map supersedes this one and the version moves by that decision, not by rewriting the check.

Decided on [Restore the distribution manifest to the planned R1 version matrix and record every deviation](https://github.com/jayyu-asl/OpenDataHub/issues/149), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76), executing the rule of [ADR-0032](0032-the-planned-version-matrix-is-the-verification-baseline.md).

## Considered options

1. **R1 ships as `0.1.0`, media revision `0.1.0-r1`, applications equal to the distribution version, and the scheme is checked at build.** Chosen: it says exactly where the release stands, one number drives the three statements, and leaving 1.0 for the admitted customer release is a fact the check enforces rather than a note.
2. **Keep `1.0.0` because the artifact set is called release 1.** Rejected: it states a completed product for an internal milestone, and it is the value the stale manifest already carried without a decision. A version that claims more than the roadmap has delivered is the same failure class ADR-0032 records, one level up.
3. **Give each artifact its own version scheme.** Rejected: the Manager and the Agent ship from one build and are selected together, so two version lines would need a compatibility table for no information. The distribution version is that statement.
4. **Date or build-number the distribution instead of a release scheme.** Rejected: a date says when, not which capability stage; it makes “is this R1?” a lookup in a calendar and lets two builds from the same stage claim different products.
5. **Carry `planned_version` on the application artifacts too.** Rejected: their plan value is the distribution version, which is already pinned and checked. A second literal can only agree or drift, and a drift would be a defect the scheme check must then explain.

## Consequences

- `distribution.version`, `media_revision` and both application artifact versions are one statement; a build that changes one must change the others, and the drift check fails otherwise.
- The application version is `0.1.0` until a release map moves the feature stage; a patch rebuild is `0.1.<patch>` with media revision `0.1.<patch>-r1` only if the release map says so, because moving the version is not a lane's convenience.
- `1.0.0` is refused while the distribution is at R1 by the check, not by reviewer memory; admitting the first customer release is a new decision that supersedes this record.
- A component or runtime artifact is unaffected: its own version still follows upstream and its own `planned_version`, and none of them is tied to the distribution version.
