# Platform-managed FreeIPA uses the customer's existing DNS domain for its Kerberos realm

- Status: accepted
- Date: 2026-12-01

When the platform provisions FreeIPA in R1, it builds a realm installed **without integrated DNS** (`--no-dns`), using the customer's existing DNS domain as the primary DNS domain and that domain in upper case as the realm. Both values are fixed at install time and cannot be changed afterwards; renaming either means rebuilding the realm and migrating the deployment.

Decided on the R1 security-profile ticket: [Define base and FreeIPA-protected identity, authorization, and audit profiles](https://github.com/jayyu-asl/OpenDataHub/issues/28).

## Considered options

1. **A platform-dedicated subdomain** (for example `odh.corp.example`), realm equal to its upper-cased form. Keeps the customer's primary domain untouched and preserves the Active Directory trust option. Rejected for R1 because it adds a delegation and a second naming authority for something the customer already resolves, with no R1 capability depending on AD trust.
2. **The customer's existing DNS domain**, realm equal to its upper-cased form. Chosen: it is what the reference deployment in this effort runs, it keeps host DNS names, Kerberos principals and the platform's own identity in one namespace, and it needs no delegation.
3. **Preflight decides**: reuse the domain when it is clean, refuse otherwise. Rejected because the realm is immutable, so a refusal arrives after the decision point rather than at it, and it leaves two admissible shapes to certify. A domain that is not clean remains outside the platform-managed FreeIPA route.

## Consequences

- **Active Directory trust is foreclosed for this realm.** `ipa-server-install(1)` states that trust with Active Directory cannot be established unless the realm name is the upper-cased domain name, and also that the primary DNS domain **must not contain DNS records of any other LDAP or Kerberos based management system**. A domain that already serves an AD forest fails that requirement. AD trust is not an R1 or R3 offering, so nothing in the release road map depends on this loss; it is recorded because the loss is invisible until someone asks for it.
- **A domain that already carries a directory or a KDC is not eligible for platform-managed FreeIPA under this decision.** Preflight stops that route if it detects foreign LDAP or Kerberos service records in the chosen domain. An admitted customer-configured KDC may instead back the R1 Ranger path under [the separate Ranger decision](https://github.com/jayyu-asl/OpenDataHub/issues/64#issuecomment-7364911780). The external route does not create or rename a realm and does not use this ADR's naming rule. The remaining external identity modes stay at R3. Falling back to a dedicated subdomain is not an advertised R1 platform-managed shape.
- Every host's `krb5.conf` carries explicit `kdc` and `admin_server` entries with DNS-based KDC discovery off, because a realm without integrated DNS publishes no `_kerberos` SRV records. The preflight validates those entries, forward and reverse resolution of every service host, and KDC reachability instead of looking for SRV/TXT records.
- The customer owns the domain's DNS and any change to it; the platform owns the realm. A resolved-name failure and a KDC failure therefore look alike from the client, which is why resolution is a preflight item and a first-line diagnostic.
