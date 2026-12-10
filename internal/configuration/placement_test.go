package configuration_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/configuration"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

func stagedDirectory(fixture placing) string {
	staged := fixture.staged(zooConfigPath)
	return staged[:strings.LastIndex(staged, "/")]
}

func distributeThroughTheAgent(t *testing.T, fixture placing, change configuration.Change) configuration.Distribution {
	t.Helper()

	distribution, err := fixture.service.Distribute(context.Background(), configuration.DistributeInput{
		Cluster:    testCluster,
		Definition: "zookeeper",
		Role:       zookeeperRole,
		Version:    change.Version,
		Actor:      testActor,
		Effective:  testActor,
	})
	if err != nil {
		t.Fatalf("distribute the change through the agent: %v", err)
	}
	return distribution
}

func settledStates(t *testing.T, fixture placing) configuration.States {
	t.Helper()

	deadline := time.Now().Add(60 * time.Second)
	for {
		states, err := fixture.service.States(context.Background(), testCluster, "zookeeper", zookeeperRole)
		if err != nil {
			t.Fatalf("read the states: %v", err)
		}
		if !states.PendingRestart {
			return states
		}
		if time.Now().After(deadline) {
			t.Fatalf("the Agent never ran the restart: %+v", states)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestADistributionStagesInstallsAndReadsBackThroughTheAgent(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		fixture := newAgentPlacing(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)

		change, err := submitChange(t, fixture.service, "first", zookeeperBaseline(), nil)
		if err != nil {
			t.Fatalf("submit the change: %v", err)
		}
		distribution := distributeThroughTheAgent(t, fixture, change)
		if distribution.Refused != "" {
			t.Fatalf("the distribution was refused: %s", distribution.Refused)
		}
		if len(distribution.Steps) != 3 {
			t.Fatalf("steps = %+v, want one per voter", distribution.Steps)
		}
		if distribution.RestartID == "" {
			t.Fatal("the distribution submitted no restart intent")
		}

		staged := fixture.staged(zooConfigPath)
		agentHome := fixture.manifest.Accounts[rolemanifest.Agent].Home
		if !strings.HasPrefix(staged, agentHome+"/") {
			t.Fatalf("the staging path %q is not inside the agent's own home %q", staged, agentHome)
		}
		instances := []string{"zk1", "zk2", "zk3"}
		for index, host := range fixture.voters() {
			rendered := approvedFile(t, change, instances[index])
			if !host.ran(teePath + " " + staged) {
				t.Fatalf("voter %d did not stage the rendered file: %v", index, host.commands())
			}
			if !host.ran(installPath + " -m " + rendered.Mode + " -o " + rendered.Owner + " -g " + rendered.Group + " " + staged + " " + zooConfigPath) {
				t.Fatalf("voter %d did not install the declared literal entry: %v", index, host.commands())
			}
			if host.content(zooConfigPath) != rendered.Content {
				t.Fatalf("voter %d does not hold the rendered file at its literal destination", index)
			}
			if !host.ran(catPath + " " + zooConfigPath) {
				t.Fatalf("voter %d did not read the effective digest back: %v", index, host.commands())
			}
			calls := normalised(host.commands())
			if len(calls) < 4 {
				t.Fatalf("voter %d was asked for %v, want the staging directory, the staged write, the install and the readback", index, calls)
			}
			want := []string{
				installPath + " -d -m 0700 -o odh-agent -g odh-agent " + stagedDirectory(fixture),
				teePath + " " + staged,
				installPath + " -m " + rendered.Mode + " -o " + rendered.Owner + " -g " + rendered.Group + " " + staged + " " + zooConfigPath,
				catPath + " " + zooConfigPath,
			}
			for position, command := range want {
				if calls[position] != command {
					t.Fatalf("voter %d ran %q in position %d, want %q", index, calls[position], position, command)
				}
			}
		}
		fixture.requireStandingAgent(t)

		if n := count(t, db, "SELECT count(*) FROM operation WHERE kind = 'agent_command'"); n != 12 {
			t.Fatalf("agent commands = %d, want one per command the placement issued", n)
		}
		digest := approvedFile(t, change, "zk1").Digest
		var readings int
		query := store.Bind(db.Engine(), `SELECT count(*) FROM observation WHERE stdout = (SELECT content FROM configuration_change_file WHERE change_id = ? AND instance = ? AND path = ?)`)
		if err := db.SQL().QueryRowContext(context.Background(), query, change.ChangeID, "zk1", zooConfigPath).Scan(&readings); err != nil {
			t.Fatalf("read the readback: %v", err)
		}
		if readings == 0 {
			t.Fatal("the manager stored no readback the agent answered with the file it read")
		}
		states, err := fixture.service.States(context.Background(), testCluster, "zookeeper", zookeeperRole)
		if err != nil {
			t.Fatalf("read the states: %v", err)
		}
		for _, state := range states.Instances {
			if state.Desired[zooConfigPath] != digest || state.Distributed[zooConfigPath] != digest {
				t.Fatalf("state %+v did not carry the desired and distributed digest", state)
			}
			if len(state.Effective) != 0 {
				t.Fatalf("state %+v reads effective %v without a satisfied component report", state, state.Effective)
			}
		}

		settled := settledStates(t, fixture)
		if settled.PendingRestart {
			t.Fatal("the Agent ran the restart and the change stays pending")
		}
		for index, host := range fixture.voters() {
			unit := "odh-zookeeper-voter-" + instances[index] + ".service"
			if !host.ran(systemctlPath + " restart " + unit) {
				t.Fatalf("voter %d did not run the restart the distribution submitted: %v", index, host.commands())
			}
			if calls := host.commands(); len(calls) != 6 {
				t.Fatalf("voter %d was asked for %v, want the placement's four and the restart's own two", index, calls)
			}
		}
		for _, state := range settled.Instances {
			if state.RestartState != configuration.RestartSucceeded {
				t.Fatalf("state %+v = %q, want the restart the Agent reported", state, state.RestartState)
			}
			if state.Distributed[zooConfigPath] != digest {
				t.Fatalf("state %+v lost the distributed digest", state)
			}
		}
		fixture.requireStandingAgent(t)
	})
}

func TestADistributionRefusesWhileADriftIsOpenAndIssuesNoCommand(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		fixture := newAgentPlacing(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)
		change, err := submitChange(t, fixture.service, "first", zookeeperBaseline(), nil)
		if err != nil {
			t.Fatalf("submit the change: %v", err)
		}
		distributeThroughTheAgent(t, fixture, change)
		settledStates(t, fixture)

		handEdit := "clientPort=9999\n"
		fixture.host(zkHostA).set(zooConfigPath, handEdit)
		verifyDrift(t, fixture)
		drift := openDrift(t, fixture)
		issued := len(fixture.host(zkHostA).commands())

		refused, err := fixture.service.Distribute(context.Background(), configuration.DistributeInput{
			Cluster:    testCluster,
			Definition: "zookeeper",
			Role:       zookeeperRole,
			Version:    change.Version,
			Actor:      testActor,
			Effective:  testActor,
		})
		if err == nil {
			t.Fatalf("the distribution = %+v, want the drift refusal", refused)
		}
		requireRefused(t, err, configuration.ReasonDriftPending)
		if issued != len(fixture.host(zkHostA).commands()) {
			t.Fatalf("the refused distribution issued a command: %v", fixture.host(zkHostA).commands()[issued:])
		}
		if fixture.host(zkHostA).content(zooConfigPath) != handEdit {
			t.Fatal("the refused distribution overwrote the deliberate intervention")
		}
		if openDrift(t, fixture).DriftID != drift.DriftID {
			t.Fatal("the refused distribution closed the drift")
		}
		fixture.requireStandingAgent(t)
	})
}

func TestARestoreReObservesBeforeWritingAndRecordsTheConfirmedDigest(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		fixture := newAgentPlacing(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)
		change, err := submitChange(t, fixture.service, "first", zookeeperBaseline(), nil)
		if err != nil {
			t.Fatalf("submit the change: %v", err)
		}
		distributeThroughTheAgent(t, fixture, change)
		settledStates(t, fixture)

		fixture.host(zkHostA).set(zooConfigPath, "clientPort=9999\n")
		verifyDrift(t, fixture)
		drift := openDrift(t, fixture)
		before := len(fixture.host(zkHostA).commands())

		restored, err := fixture.service.Restore(context.Background(), configuration.RestoreInput{
			Cluster:                testCluster,
			Definition:             "zookeeper",
			Role:                   zookeeperRole,
			DriftID:                drift.DriftID,
			ApprovedObservedDigest: drift.ObservedDigest,
			IdempotencyKey:         "restore-through-the-agent",
			Actor:                  testActor,
			Effective:              testActor,
		})
		if err != nil {
			t.Fatalf("restore the drift through the agent: %v", err)
		}
		issued := fixture.host(zkHostA).commands()[before:]
		read := -1
		written := -1
		for index, call := range issued {
			if strings.HasSuffix(call, catPath+" "+zooConfigPath) && read < 0 {
				read = index
			}
			if strings.HasSuffix(call, teePath+" "+fixture.staged(zooConfigPath)) && written < 0 {
				written = index
			}
		}
		if read < 0 || written < 0 {
			t.Fatalf("the restore issued %v, want a readback and a staged write", issued)
		}
		if read > written {
			t.Fatalf("the restore wrote before it re-observed: %v", issued)
		}
		if restored.Restored.State != configuration.DriftRestored {
			t.Fatalf("restored = %+v, want the drift recorded as restored", restored.Restored)
		}
		if restored.Restored.ConfirmedBy != testActor || restored.Restored.ConfirmedAt == nil {
			t.Fatalf("restored = %+v, want the confirmation attributed to the operator who echoed the digest", restored.Restored)
		}
		if restored.Restored.ObservedDigest != restored.Restored.ExpectedDigest {
			t.Fatalf("restored = %+v, want the observed digest back at the confirmed one", restored.Restored)
		}
		if fixture.host(zkHostA).content(zooConfigPath) != approvedFile(t, change, "zk1").Content {
			t.Fatal("the restore did not write the approved content back through the agent")
		}
		if restored.Report.DriftedFiles != 0 {
			t.Fatalf("report = %+v, want the restore re-observed as settled", restored.Report)
		}
		fixture.requireStandingAgent(t)
	})
}

func TestAFileTheDeclaredDestinationDoesNotAdmitIsRefusedBeforeItIsWritten(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		fixture := newAgentPlacingDerived(t, db, nil, func(manifest *rolemanifest.Manifest) {
			for index, family := range manifest.Families {
				for role := range family.Roles {
					manifest.Families[index].Roles[role].ConfigurationFiles = nil
				}
			}
		})
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)
		change, err := submitChange(t, fixture.service, "first", zookeeperBaseline(), nil)
		if err != nil {
			t.Fatalf("submit the change: %v", err)
		}

		distribution := distributeThroughTheAgent(t, fixture, change)
		if distribution.Refused != configuration.ReasonDestinationNotDeclared {
			t.Fatalf("distribution = %+v, want the destination refusal", distribution)
		}
		for index, host := range fixture.voters() {
			if calls := host.commands(); len(calls) != 0 {
				t.Fatalf("voter %d was asked for %v, want nothing written before the refusal", index, calls)
			}
		}
		if states, err := fixture.service.States(context.Background(), testCluster, "zookeeper", zookeeperRole); err != nil {
			t.Fatalf("read the states: %v", err)
		} else {
			for _, state := range states.Instances {
				if len(state.Distributed) != 0 {
					t.Fatalf("state %+v recorded a distribution the destination did not admit", state)
				}
			}
		}
	})
}
