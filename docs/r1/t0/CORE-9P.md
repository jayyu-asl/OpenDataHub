# T0 implementation self-check — CORE-9P

case: CORE-9P
tier: T0
substrate: a rockylinux:9 container running Apache ZooKeeper 3.9.2 as a three-server loopback ensemble, driven by the Manager's in-process T0 fixture over its authenticated API on one management database process per engine, with a docker-exec target bound in place of the verified SSH route; container behaviour is not the admitted operating system's behaviour
fault_class: none
engines: postgres, mysql
what_it_proves: Through the authenticated Manager API on both management engines the shipped zookeeper definition and adapter placed the zookeeper-voter/zk1 role instance on a container host, installed the component (installed, then unchanged on a second run), observed it as serving only while it answered the client protocol, ran the zookeeper-setquota native action as odh-zookeeper through the literal actuator unit's ExecStart and recorded the ensemble's own listquota answer as the outcome, with the literal command behind a digest the operation record carries and an authorized route reveals, drained the instance after requiring the remaining voters to keep a quorum, reported drained only once the stopped instance no longer answered, and recorded the role-instance state as maintenance rather than failed while the two remaining voters kept the quorum.
what_it_does_not_prove: Container behaviour is not the admitted operating system's behaviour: the container has no systemd, so the action ran the actuator unit's literal ExecStart as the odh-zookeeper account through runuser rather than starting the unit under systemd, and the Agent that would start it through principal B was admitted by the privilege derivation and the emitted list only, never by a live systemctl; the drain likewise stopped the payload's zkServer.sh rather than the unit; the docker-exec target stands in for the verified SSH route and the production component service keeps its target binder unbound, which returns a typed target_unbound refusal. No verified SSH route, offline-repository package installation, account creation, systemd unit, live principal-B systemctl call, T1 guest or evidence-ledger row is exercised.
not_a_ledger_row: true
recorded_at: 2026-12-08T13:48:16Z
commit: d8b2edafd194fe8d6e9899ea6387b6394767dfd1
run: go test -count=1 -run TestT0SelfChecks/CORE-9P ./tests/t0

## Observed

- postgres: the inventory API placed zookeeper-voter/zk1 on the container host and the component API installed it, reporting installed and then unchanged on a second run
- postgres: the action route submitted zookeeper-setquota, which the record shows behind digest 5459bad7d88b209b7dd984e47774db3b0ad9a890e616bfb083074495a4f40a71 on the literal unit odh-zookeeper-actuator-zookeeper-setquota@zk1.service, and the authorized command route revealed {payload}/bin/zkCli.sh -server 127.0.0.1:2181 setquota -n 1000 /zookeeper
- postgres: the actuator ran the literal command as odh-zookeeper and listquota /zookeeper then answered count=1000, so the recorded active is the ensemble's own answer and not the actuator's exit code
- postgres: the observe route reported serving with evidence digest b0112f01d05080ff3b52fb906ad07093ea298025aaae551a06a71494233daf47 only while the voter answered srvr on the client protocol
- postgres: the drain route stopped the voter, reported drained and the state route then read maintenance with that observation's digest
- postgres: after the drain zk1 no longer answered srvr while zk2 and zk3 still did, so the two remaining voters kept the quorum
- postgres: the docker-exec target stands in for the verified SSH route; the container has no systemd, so the drain stopped the payload's zkServer.sh rather than the unit through principal B, and the production target binder is not exercised
- mysql: the inventory API placed zookeeper-voter/zk1 on the container host and the component API installed it, reporting installed and then unchanged on a second run
- mysql: the action route submitted zookeeper-setquota, which the record shows behind digest 5459bad7d88b209b7dd984e47774db3b0ad9a890e616bfb083074495a4f40a71 on the literal unit odh-zookeeper-actuator-zookeeper-setquota@zk1.service, and the authorized command route revealed {payload}/bin/zkCli.sh -server 127.0.0.1:2181 setquota -n 1000 /zookeeper
- mysql: the actuator ran the literal command as odh-zookeeper and listquota /zookeeper then answered count=1000, so the recorded active is the ensemble's own answer and not the actuator's exit code
- mysql: the observe route reported serving with evidence digest b0112f01d05080ff3b52fb906ad07093ea298025aaae551a06a71494233daf47 only while the voter answered srvr on the client protocol
- mysql: the drain route stopped the voter, reported drained and the state route then read maintenance with that observation's digest
- mysql: after the drain zk1 no longer answered srvr while zk2 and zk3 still did, so the two remaining voters kept the quorum
- mysql: the docker-exec target stands in for the verified SSH route; the container has no systemd, so the drain stopped the payload's zkServer.sh rather than the unit through principal B, and the production target binder is not exercised
