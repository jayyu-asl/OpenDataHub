# T0 implementation self-check — DELIV-OFF on the EL9 floor

case: DELIV-OFF
tier: T0
substrate: the EL9 floor (rockylinux:9), containers on a developer workstation or CI, one management database process per engine and one container with real sudo, a signed stand-in offline repository and a separate customer repository, run with outbound connectivity denied; container behaviour is not the admitted operating system's behaviour
fault_class: none
engines: postgres, mysql
what_it_proves: With outbound connectivity denied, the emitted offline-repository entry installs the signed ODH closure and its dependency as the manager account while the customer operating-system package stays out of the closure and every repository file stays byte-identical, the placed role manifest and its schema are verified against the pinned digests before any package entry runs, the placed payload is verified against the pinned content digest before any entry runs and the emitted W2 entries then install the role configuration and the unit files after a role preparation created the destination, the activation states are recorded separately, and damaged media, a subset claiming the full distribution, a mismatched media revision, unpinned material and planted material are each refused and recorded.
what_it_does_not_prove: The admitted operating system's package manager, repository or sudo behaviour, or any accepted-estate result: the closure, the repositories and the package names are stand-ins built inside the container image, the actual runtime identity of a running unit is not proved because the container carries no systemd as init, and the signed distribution is a self-check fixture rather than a release.
not_a_ledger_row: true
recorded_at: 2026-12-12T09:14:32Z
commit: 8dbea7a4d9ef9292e65927ec63abf1019d1083bf
run: go test -count=1 -run TestT0SelfChecks/DELIV-OFF ./tests/t0

## Observed

- postgres: with outbound connectivity denied the Agent ran the emitted W3 entry and installed the signed ODH closure hadoop and its dependency as odh-agent, the customer operating-system package stayed out of the closure, every repository file stayed byte-identical and no name resolved
- postgres: the placed role manifest and its schema were read from the host and verified against the digests the distribution pins before any package entry ran
- postgres: the Manager reproduced the content digest of the payload the Agent read under /opt/odh/bundles/hadoop-1.0.0-aea8c2e355b5 before any entry ran, and the emitted W2 entries then installed the configuration of the intended role into /etc/hadoop/namenode/conf and the bundle's unit files into /etc/systemd/system as odh-agent, followed by one daemon reload
- postgres: the activation states downloaded, verified, distributed_staged and selected_active were recorded separately, and the running state was refused with unit_not_running because the container carries no systemd as init
- postgres: damaged media, a subset claiming the full distribution, a mismatched media revision, material the distribution does not pin and planted material were each refused, and the three that reach the verification seam were recorded in the management audit chain
- mysql: with outbound connectivity denied the Agent ran the emitted W3 entry and installed the signed ODH closure hadoop and its dependency as odh-agent, the customer operating-system package stayed out of the closure, every repository file stayed byte-identical and no name resolved
- mysql: the placed role manifest and its schema were read from the host and verified against the digests the distribution pins before any package entry ran
- mysql: the Manager reproduced the content digest of the payload the Agent read under /opt/odh/bundles/hadoop-1.0.0-aea8c2e355b5 before any entry ran, and the emitted W2 entries then installed the configuration of the intended role into /etc/hadoop/namenode/conf and the bundle's unit files into /etc/systemd/system as odh-agent, followed by one daemon reload
- mysql: the activation states downloaded, verified, distributed_staged and selected_active were recorded separately, and the running state was refused with unit_not_running because the container carries no systemd as init
- mysql: damaged media, a subset claiming the full distribution, a mismatched media revision, material the distribution does not pin and planted material were each refused, and the three that reach the verification seam were recorded in the management audit chain
