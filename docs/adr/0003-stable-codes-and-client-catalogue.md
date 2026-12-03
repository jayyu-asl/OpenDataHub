# Server responses carry stable codes; operator-facing copy lives in the client catalogue

- Status: accepted
- Date: 2026-12-04

The Manager API returns stable error and state codes with structured parameters, never user-facing prose. Every human-readable string an operator sees — including operation state names and refusal reasons — comes from a catalogue in the interface, held in English and Chinese. Audit records, evidence text and exported evidence stay English.

The deployment default is English, each user may switch language and the choice is remembered.

Decided on [the Manager UI specification](https://github.com/jayyu-asl/OpenDataHub/issues/84), under the [R1 implementation tracker](https://github.com/jayyu-asl/OpenDataHub/issues/76).

## Considered options

1. **Client catalogue over stable codes.** Chosen: the operation record and the audit already need machine-readable codes, so the code exists before the sentence does; one catalogue keeps a single source of copy.
2. **Deployment-level single language with server-side localization.** Rejected: two string sources, Go and TypeScript, drift apart, and audit records would appear in two languages in the same chain.
3. **Per-user language with both sides localized.** Rejected: the same drift, a doubled test surface, and no way to cite a record across locales.
4. **English-only interface.** Rejected: operating language would become a qualification for operating the platform, and the admitted audience includes Chinese-speaking operators.

## Consequences

- The API has no user-facing prose: a code, a severity and parameters. Anything needing a sentence is a client concern.
- Audit records and evidence are never translated. A localized evidence record cannot be cited, and a ledger row must read the same in every locale.
- The Chinese catalogue is drafted with a translation model, constrained by a domain-term glossary, reviewed by a person and committed in the same change as its English counterpart. A missing key falls back to English and fails the development build.
- A further language is a catalogue and a glossary column, not an API change.
- Domain terms keep one fixed translation each. Target Intent, Fencing Value, Observation and the rest are not paraphrased per screen.
