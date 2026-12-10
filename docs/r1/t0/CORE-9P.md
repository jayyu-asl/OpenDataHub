# T0 implementation self-check — CORE-9P

case: CORE-9P
tier: T0
substrate: a rockylinux:9 container running Apache ZooKeeper 3.9.3 as a three-server loopback ensemble, driven by the Manager's in-process T0 fixture over its authenticated API on one management database process per engine, with a docker-exec target bound in place of the verified SSH route; container behaviour is not the admitted operating system's behaviour
fault_class: none
engines: postgres, mysql
what_it_proves: In the Manager's in-process T0 fixture on both management engines a document whose account carried no creation value is refused whole at load while naming the definition and the field, and a document at an unimplemented major is refused before any field is parsed while naming the required and the present major; through the authenticated Manager API on both management engines the shipped zookeeper definition and adapter placed the zookeeper-voter/zk1 role instance on a container host, installed the component (installed, then unchanged on a second run), observed it as serving only while it answered the client protocol, ran the zookeeper-setquota native action as odh-zookeeper through the literal actuator unit's ExecStart and recorded the ensemble's own listquota answer as the outcome, with the literal command behind a digest the operation record carries and an authorized route reveals, drained the instance after requiring the remaining voters to keep a quorum, reported drained only once the stopped instance no longer answered, and recorded the role-instance state as maintenance rather than failed while the two remaining voters kept the quorum.
what_it_does_not_prove: Container behaviour is not the admitted operating system's behaviour: the container has no systemd, so the action ran the actuator unit's literal ExecStart as the odh-zookeeper account through runuser rather than starting the unit under systemd, and the Agent that would start it through principal B was admitted by the privilege derivation and the emitted list only, never by a live systemctl; the drain likewise stopped the payload's zkServer.sh rather than the unit; the docker-exec target stands in for the verified SSH route, so this run dials no host over SSH, and the production target that would refuse a command its principal A list does not admit is exercised by the component's own test rather than from here. No verified SSH route, offline-repository package installation, account creation, systemd unit, live principal-B systemctl call, T1 guest or evidence-ledger row is exercised.
agent_credentials: the Agent (odh-agent) holds no ZooKeeper principal, keytab or certificate: its emitted list carries 91 entries and every one is /usr/bin/systemctl on a unit, and the shipped definition declares no keytab, certificate, passphrase or Kerberos identity
not_a_ledger_row: true
recorded_at: 2026-12-08T15:12:07Z
commit: 8ed48833565b628a9bb429a89fd2bb95810ff76f
run: go test -count=1 -run TestT0SelfChecks/CORE-9P ./tests/t0

## Observed

- postgres: a document whose account carried no creation value was refused at load with code schema naming the definition zookeeper and the field roles[0].account.creation, and the directory loaded no definition at all
- postgres: a document carrying schema_version 2 was refused before any field was parsed, naming the required major 1 and the present major 2
- postgres: the inventory API placed zookeeper-voter/zk1 on the container host and the component API installed it, reporting installed and then unchanged on a second run
- postgres: the action route submitted zookeeper-setquota, which the record shows behind digest 5459bad7d88b209b7dd984e47774db3b0ad9a890e616bfb083074495a4f40a71 on the literal unit odh-zookeeper-actuator-zookeeper-setquota@zk1.service, and the authorized command route revealed {payload}/bin/zkCli.sh -server 127.0.0.1:2181 setquota -n 1000 /zookeeper
- postgres: the actuator ran the literal command as odh-zookeeper and listquota /zookeeper then answered count=1000, so the recorded active is the ensemble's own answer and not the actuator's exit code
- postgres: the observe route reported serving with evidence digest 16bbd0c3144dc839f38a8a177d5dc9ed6c47c8a22995c6560c48b1a594468ced only while the voter answered srvr on the client protocol
- postgres: the drain route stopped the voter, reported drained and the state route then read maintenance with that observation's digest
- postgres: after the drain zk1 no longer answered srvr while zk2 and zk3 still did, so the two remaining voters kept the quorum
- postgres: the Agent (odh-agent) holds no ZooKeeper principal, keytab or certificate: its emitted list carries 91 entries and every one is /usr/bin/systemctl on a unit, and the shipped definition declares no keytab, certificate, passphrase or Kerberos identity
- postgres: the docker-exec target stands in for the verified SSH route; the container has no systemd, so the drain stopped the payload's zkServer.sh rather than the unit through principal B, and the production target that dials the verified route is exercised by internal/component's own test and not from here
- mysql: a document whose account carried no creation value was refused at load with code schema naming the definition zookeeper and the field roles[0].account.creation, and the directory loaded no definition at all
- mysql: a document carrying schema_version 2 was refused before any field was parsed, naming the required major 1 and the present major 2
- mysql: the inventory API placed zookeeper-voter/zk1 on the container host and the component API installed it, reporting installed and then unchanged on a second run
- mysql: the action route submitted zookeeper-setquota, which the record shows behind digest 5459bad7d88b209b7dd984e47774db3b0ad9a890e616bfb083074495a4f40a71 on the literal unit odh-zookeeper-actuator-zookeeper-setquota@zk1.service, and the authorized command route revealed {payload}/bin/zkCli.sh -server 127.0.0.1:2181 setquota -n 1000 /zookeeper
- mysql: the actuator ran the literal command as odh-zookeeper and listquota /zookeeper then answered count=1000, so the recorded active is the ensemble's own answer and not the actuator's exit code
- mysql: the observe route reported serving with evidence digest 16bbd0c3144dc839f38a8a177d5dc9ed6c47c8a22995c6560c48b1a594468ced only while the voter answered srvr on the client protocol
- mysql: the drain route stopped the voter, reported drained and the state route then read maintenance with that observation's digest
- mysql: after the drain zk1 no longer answered srvr while zk2 and zk3 still did, so the two remaining voters kept the quorum
- mysql: the Agent (odh-agent) holds no ZooKeeper principal, keytab or certificate: its emitted list carries 91 entries and every one is /usr/bin/systemctl on a unit, and the shipped definition declares no keytab, certificate, passphrase or Kerberos identity
- mysql: the docker-exec target stands in for the verified SSH route; the container has no systemd, so the drain stopped the payload's zkServer.sh rather than the unit through principal B, and the production target that dials the verified route is exercised by internal/component's own test and not from here

## Superseding plan

- The run above stays as the observed evidence at ZooKeeper 3.9.3. The planned matrix now pins ZooKeeper 3.10.0 ([#149](https://github.com/jayyu-asl/OpenDataHub/issues/149), [ADR-0032](../../adr/0032-the-planned-version-matrix-is-the-verification-baseline.md), [ADR-0035](../../adr/0035-a-plan-manifest-carries-planned-versions-and-a-deviation-record-is-the-only-way-a-version-moves.md)); the CORE-9P lane re-runs against the planned 3.10.0 under [#80](https://github.com/jayyu-asl/OpenDataHub/issues/80), and that re-run supersedes this record rather than editing it.
- The drain above stopped the payload's `zkServer.sh`, because the drain issued it then; the drain now issues the declared unit's own `systemctl stop`, and [AGENT-OPS](AGENT-OPS.md) re-ran the same drain on both engines with an Agent standing in for the host ([#165](https://github.com/jayyu-asl/OpenDataHub/issues/165)).
