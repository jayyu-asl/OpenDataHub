# T0 implementation self-check — AGENT-OPS on the EL9 floor

case: AGENT-OPS
tier: T0
substrate: the EL9 floor (rockylinux:9), four containers joined by an internal container network, three of them carrying Apache ZooKeeper 3.10.0 at the payload root the distribution pins with a stand-in /usr/bin/systemctl that runs the unit files as the account they declare, one carrying a signed stand-in offline repository, driven by the Manager's in-process T0 fixture over its authenticated API on one management database process per engine, with a real claim, acknowledge and result loop running the real agentclient executor and the derived admission against each container standing in for a host; container behaviour is not the admitted operating system's behaviour
fault_class: none
engines: postgres, mysql
what_it_proves: Through the authenticated Manager API on both management engines, with an Agent standing in for each host and no role operation dialling the Manager's SSH route, the component install created the placed role's directories on the host, the offline install verified the placed role manifest and its schema, installed the declared package from the signed stand-in offline repository and read every file of the placed payload against the pinned content digest, the configuration change was staged under the Agent account's own staging path, installed to the declared literal destination, read back by the Agent and its unit restarted on every placed voter, leaving the desired, distributed, effective and settled states agreeing on one digest, the zookeeper-setquota native action started the declared actuator unit through the list's unit control, ran its literal ExecStart as the role account and recorded the ensemble's own listquota answer with its exit status and standard output as the observation, the readback ran as the role account through the entry's run-as, and the drain observed the quorum, stopped the voter through the Agent's own unit control of the declared unit, recorded that control's exit status and the state maintenance, every one of these as one intent, one attempt, one observation and one completion.
what_it_does_not_prove: The admitted operating system's behaviour, so this run is not an acceptance row (ADR-0016): a container is not the admitted substrate, and what only a T1 guest can show remains for #166: systemd starting the actuator unit and reporting its state, the operating system enforcing both emitted lists, the real sudo -n refusal path for a command no entry admits, and the drain ordering on the admitted substrate. The container holds no systemd, so a stand-in /usr/bin/systemctl ran the unit files the fixture placed from the definition and the manifest rather than the units a release installs; the ensemble's own zoo.cfg, the three instance identifiers and the service data directory are prepared by the fixture, because the definition's rendered surface carries the client port and the data directory but no ensemble membership; the three voters are three containers on one internal network rather than three admitted hosts; the signed media are a self-check fixture, and the bundle the offline install serves is a stand-in while the placed payload is the published ZooKeeper directory. No verified SSH route, migration replay or evidence-ledger row is exercised, and no accepted-estate result follows from this run.
agent_credentials: the Agent (odh-agent) holds no ZooKeeper principal, keytab or certificate: its emitted list carries 165 entries, and the only component binaries it may run are the zookeeper-voter role's own quota readback, run as odh-zookeeper through the entry's run-as; every other entry is unit control, installation of the placed bundle, or the declared staging and placement of a rendered configuration
not_a_ledger_row: true
recorded_at: 2026-12-12T09:16:38Z
commit: 8dbea7a4d9ef9292e65927ec63abf1019d1083bf
run: go test -count=1 -run TestT0SelfChecks/AGENT-OPS ./tests/t0

## Observed

- postgres: the online side placed 3 voters on 3 hosts and the Agent, standing in for each of them, created the role's directories, installed the hadoop package from the signed offline repository and read every file of the placed payload under /opt/odh/bundles/hadoop-1.0.0-5b0a4a9bf976 against the pinned content digest
- postgres: the configuration change was staged at /var/lib/odh-agent/configuration/zookeeper/zookeeper-voter/etc/zookeeper/zookeeper-voter/conf, installed to /etc/zookeeper/zookeeper-voter/conf/zoo.cfg, read back and its unit restarted on every placed voter by the Agent, and the desired, distributed, effective and settled states then agreed on digest 450e356d21efe4e430ed367c72224ddc2d788ad8242a2f2447f21b70febd989b
- postgres: the action route submitted zookeeper-setquota, which the operation record shows behind digest 5459bad7d88b209b7dd984e47774db3b0ad9a890e616bfb083074495a4f40a71 on the literal unit odh-zookeeper-actuator-zookeeper-setquota@zk1.service, and the authorized command route revealed {payload}/bin/zkCli.sh -server 127.0.0.1:2181 setquota -n 1000 /zookeeper
- postgres: the Agent started the actuator unit through the list's own unit control and the unit's ExecStart ran as odh-zookeeper on the host's identity, so the recorded active is the ensemble's own listquota answer with exit status 0 and stdout /bin/java
Connecting to 127.0.0.1:2181

WATCHER::

WatchedEvent state:SyncConnected type:None path:null zxid: -1
Output quota for /zookeeper count=1000,bytes=-1=;byteHardLimit=-1;countHardLimit=-1
Output stat for /zookeeper count=7,bytes=262
- postgres: the readback ran as odh-zookeeper through the entry's run-as, and the action left one intent, one attempt, one observation and one completion
- postgres: the drain observed the quorum, stopped the voter through the list's own unit control of odh-zookeeper-voter-zk1.service, which the stand-in /usr/bin/systemctl ran as the account the unit declares, and recorded that control's exit status 0, as one intent, one attempt, one observation and one completion
- postgres: the state route then read maintenance at the drain observation's digest 7ec634867b4b82c997431679a354614873ae885351c1ce713022154d3b487809, and zk1 no longer answered srvr while zookeeper-b.example.test and zookeeper-c.example.test did
- postgres: the observe route had reported serving with evidence digest b68b4b1f242b7905a85dedaf14c6278ffbe51dffd3353b4c4c2ddf36a160a0b4 only while the voter answered the client protocol
- postgres: the host behind each Agent is a container and a stand-in /usr/bin/systemctl ran the unit files the fixture placed, so the drain's stop was the Agent's own unit control of the declared unit rather than a component command, and no command crossed the Manager's SSH route
- mysql: the online side placed 3 voters on 3 hosts and the Agent, standing in for each of them, created the role's directories, installed the hadoop package from the signed offline repository and read every file of the placed payload under /opt/odh/bundles/hadoop-1.0.0-5b0a4a9bf976 against the pinned content digest
- mysql: the configuration change was staged at /var/lib/odh-agent/configuration/zookeeper/zookeeper-voter/etc/zookeeper/zookeeper-voter/conf, installed to /etc/zookeeper/zookeeper-voter/conf/zoo.cfg, read back and its unit restarted on every placed voter by the Agent, and the desired, distributed, effective and settled states then agreed on digest 450e356d21efe4e430ed367c72224ddc2d788ad8242a2f2447f21b70febd989b
- mysql: the action route submitted zookeeper-setquota, which the operation record shows behind digest 5459bad7d88b209b7dd984e47774db3b0ad9a890e616bfb083074495a4f40a71 on the literal unit odh-zookeeper-actuator-zookeeper-setquota@zk1.service, and the authorized command route revealed {payload}/bin/zkCli.sh -server 127.0.0.1:2181 setquota -n 1000 /zookeeper
- mysql: the Agent started the actuator unit through the list's own unit control and the unit's ExecStart ran as odh-zookeeper on the host's identity, so the recorded active is the ensemble's own listquota answer with exit status 0 and stdout /bin/java
Connecting to 127.0.0.1:2181

WATCHER::

WatchedEvent state:SyncConnected type:None path:null zxid: -1
Output quota for /zookeeper count=1000,bytes=-1=;byteHardLimit=-1;countHardLimit=-1
Output stat for /zookeeper count=7,bytes=262
- mysql: the readback ran as odh-zookeeper through the entry's run-as, and the action left one intent, one attempt, one observation and one completion
- mysql: the drain observed the quorum, stopped the voter through the list's own unit control of odh-zookeeper-voter-zk1.service, which the stand-in /usr/bin/systemctl ran as the account the unit declares, and recorded that control's exit status 0, as one intent, one attempt, one observation and one completion
- mysql: the state route then read maintenance at the drain observation's digest 7ec634867b4b82c997431679a354614873ae885351c1ce713022154d3b487809, and zk1 no longer answered srvr while zookeeper-b.example.test and zookeeper-c.example.test did
- mysql: the observe route had reported serving with evidence digest b68b4b1f242b7905a85dedaf14c6278ffbe51dffd3353b4c4c2ddf36a160a0b4 only while the voter answered the client protocol
- mysql: the host behind each Agent is a container and a stand-in /usr/bin/systemctl ran the unit files the fixture placed, so the drain's stop was the Agent's own unit control of the declared unit rather than a component command, and no command crossed the Manager's SSH route
