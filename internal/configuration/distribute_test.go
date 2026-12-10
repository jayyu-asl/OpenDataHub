package configuration_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/configuration"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	roleManifestPath         = "../../contracts/roles/starter-set.json"
	roleSchemaPath           = "../../contracts/roles/role-manifest.schema.json"
	distributionManifestPath = "../../contracts/distribution/distribution-manifest.json"
	distributionSchemaPath   = "../../contracts/distribution/distribution-manifest.schema.json"
	catPath                  = "/usr/bin/cat"
)

func newDistributing(t *testing.T, db *store.DB) placing {
	t.Helper()
	return newPlacing(t, db, nil)
}

func TestDistributionRunsThroughTheManagerAndLeavesTheRestartPendingUntilItIsObserved(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		fixture := newDistributing(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)

		change, err := submitChange(t, fixture.service, "first", zookeeperBaseline(), nil)
		if err != nil {
			t.Fatalf("submit the change: %v", err)
		}
		distribution, err := fixture.service.Distribute(context.Background(), configuration.DistributeInput{
			Cluster:    testCluster,
			Definition: "zookeeper",
			Role:       zookeeperRole,
			Version:    change.Version,
			Actor:      testActor,
			Effective:  testActor,
		})
		if err != nil {
			t.Fatalf("distribute the change: %v", err)
		}
		if distribution.Refused != "" {
			t.Fatalf("the distribution was refused: %s", distribution.Refused)
		}
		if len(distribution.Steps) != 3 {
			t.Fatalf("steps = %+v, want one per voter", distribution.Steps)
		}
		for _, step := range distribution.Steps {
			if step.EvidenceDigest == "" || len(step.EvidenceDigest) != 64 {
				t.Fatalf("step %+v carries no 64 hex evidence digest", step)
			}
			if step.ObservedState != effect.StatePresent {
				t.Fatalf("step %+v did not observe the configuration present", step)
			}
		}
		if distribution.RestartID == "" {
			t.Fatal("the distribution submitted no agent restart intent")
		}

		staged := fixture.staged(zooConfigPath)
		if !strings.HasPrefix(staged, fixture.manifest.Accounts[rolemanifest.Agent].Home+"/") {
			t.Fatalf("the staging path %q is not inside the agent's own home", staged)
		}
		for index, host := range fixture.voters() {
			if !host.ran(teePath + " " + staged) {
				t.Fatalf("voter %d staged nothing: %v", index, host.commands())
			}
			if !host.ran(installPath + " -m 0644 -o root -g root " + staged + " " + zooConfigPath) {
				t.Fatalf("voter %d never ran the emitted install entry: %v", index, host.commands())
			}
			if host.content(zooConfigPath) != approvedFile(t, change, []string{"zk1", "zk2", "zk3"}[index]).Content {
				t.Fatalf("voter %d does not hold the rendered file at its literal destination", index)
			}
			if !host.ran(catPath + " " + zooConfigPath) {
				t.Fatalf("voter %d never read the effective digest back: %v", index, host.commands())
			}
		}
		if count(t, db, "SELECT count(*) FROM observation WHERE source = 'manager'") != 3 {
			t.Fatal("the distribution is not recorded as a manager observation per voter")
		}
		if count(t, db, "SELECT count(*) FROM observation WHERE source = 'agent'") != 0 {
			t.Fatal("the restart was reported before the Agent ever ran it")
		}

		states, err := fixture.service.States(context.Background(), testCluster, "zookeeper", zookeeperRole)
		if err != nil {
			t.Fatalf("read the states: %v", err)
		}
		if !states.PendingRestart || len(states.Instances) != 3 {
			t.Fatalf("states = %+v, want three instances pending the restart", states)
		}
		for _, state := range states.Instances {
			if state.Report != configuration.ReportNone {
				t.Fatalf("state %+v reports %q without a host reading", state, state.Report)
			}
			if len(state.Desired) != 1 || len(state.Distributed) != 1 {
				t.Fatalf("state %+v does not carry the four states separately", state)
			}
			if len(state.Effective) != 0 {
				t.Fatalf("state %+v reads effective %v from no component report", state, state.Effective)
			}
			for path, digest := range state.Desired {
				if state.Distributed[path] != digest {
					t.Fatalf("state %+v does not carry the placed digest of %s", state, path)
				}
			}
			if state.RestartState != "not_run" {
				t.Fatalf("state %+v restart state = %q, want the agent intent not run", state, state.RestartState)
			}
		}

		claimed, err := fixture.attempts.Claim(context.Background(), attempt.ClaimInput{AgentID: agentIdentity, Host: zkHostA})
		if err != nil {
			t.Fatalf("claim the restart as the Agent: %v", err)
		}
		if !claimed.HasWork || claimed.Effect.Kind != effect.KindUnitRestart {
			t.Fatalf("the Agent claimed %+v, want the unit restart intent", claimed)
		}
		if claimed.Effect.Unit != "odh-zookeeper-voter-zk1.service" {
			t.Fatalf("the restart names %q, want the voter unit", claimed.Effect.Unit)
		}
		decision, err := fixture.attempts.Result(context.Background(), attempt.ResultInput{
			AgentID:       agentIdentity,
			AttemptID:     claimed.AttemptID,
			Fence:         claimed.Fence,
			Outcome:       effect.OutcomeObserved,
			Probe:         claimed.Probe,
			ObservedState: effect.StateActive,
			Source:        attempt.SourceAgent,
		})
		if err != nil {
			t.Fatalf("record the Agent restart: %v", err)
		}
		if !decision.Accepted {
			t.Fatalf("the Agent restart was refused: %s", decision.Reason)
		}

		settled, err := fixture.service.States(context.Background(), testCluster, "zookeeper", zookeeperRole)
		if err != nil {
			t.Fatalf("read the states after the restart: %v", err)
		}
		if !settled.PendingRestart {
			t.Fatal("one observed restart cleared the pending flag of every voter")
		}
		for _, state := range settled.Instances {
			switch state.Instance {
			case "zk1":
				if state.PendingRestart || state.RestartState != configuration.RestartSucceeded {
					t.Fatalf("zk1 state = %+v, want the restart observed and the change effective", state)
				}
			default:
				if !state.PendingRestart {
					t.Fatalf("%s state = %+v, want still pending", state.Instance, state)
				}
			}
		}
	})
}

func TestAChangeIsEffectiveOnlyFromASatisfiedComponentReportAndAfterItsRestart(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		reading := adapter.Observation{Operation: string(adapter.OperationObserve), Probe: effect.ProbeComponentServing, ObservedState: effect.StateStopped, Satisfies: false}
		fixture := newPlacing(t, db, func(context.Context, definition.Identity, string, string, string, inventory.Host) (adapter.Observation, error) {
			return reading, nil
		})
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)

		change, err := submitChange(t, fixture.service, "first", zookeeperBaseline(), nil)
		if err != nil {
			t.Fatalf("submit the change: %v", err)
		}
		if _, err := fixture.service.Distribute(context.Background(), configuration.DistributeInput{
			Cluster:    testCluster,
			Definition: "zookeeper",
			Role:       zookeeperRole,
			Version:    change.Version,
			Actor:      testActor,
			Effective:  testActor,
		}); err != nil {
			t.Fatalf("distribute the change: %v", err)
		}

		states, err := fixture.service.States(context.Background(), testCluster, "zookeeper", zookeeperRole)
		if err != nil {
			t.Fatalf("read the states: %v", err)
		}
		for _, state := range states.Instances {
			if state.Report != configuration.ReportUnsatisfied {
				t.Fatalf("state %+v reports %q, want the component's own unsatisfied answer", state, state.Report)
			}
			if len(state.Effective) != 0 {
				t.Fatalf("state %+v reads effective %v although the component reports unsatisfied", state, state.Effective)
			}
			if state.Distributed[zooConfigPath] == "" {
				t.Fatalf("state %+v lost the placed digest", state)
			}
		}

		reading = adapter.Observation{Operation: string(adapter.OperationObserve), Probe: effect.ProbeComponentServing, ObservedState: effect.StateServing, Satisfies: true}
		if _, err := fixture.service.Verify(context.Background(), configuration.VerifyInput{
			Cluster:    testCluster,
			Definition: "zookeeper",
			Role:       zookeeperRole,
			Actor:      testActor,
		}); err != nil {
			t.Fatalf("verify the configuration: %v", err)
		}
		states, err = fixture.service.States(context.Background(), testCluster, "zookeeper", zookeeperRole)
		if err != nil {
			t.Fatalf("read the states after the verify: %v", err)
		}
		for _, state := range states.Instances {
			if state.Report != configuration.ReportSatisfied {
				t.Fatalf("state %+v reports %q, want the component's own satisfied answer", state, state.Report)
			}
			if !state.PendingRestart || len(state.Effective) != 0 {
				t.Fatalf("state %+v reads effective %v while the change is pending its restart", state, state.Effective)
			}
		}

		claimed, err := fixture.attempts.Claim(context.Background(), attempt.ClaimInput{AgentID: agentIdentity, Host: zkHostA})
		if err != nil {
			t.Fatalf("claim the restart as the Agent: %v", err)
		}
		decision, err := fixture.attempts.Result(context.Background(), attempt.ResultInput{
			AgentID:       agentIdentity,
			AttemptID:     claimed.AttemptID,
			Fence:         claimed.Fence,
			Outcome:       effect.OutcomeObserved,
			Probe:         claimed.Probe,
			ObservedState: effect.StateActive,
			Source:        attempt.SourceAgent,
		})
		if err != nil || !decision.Accepted {
			t.Fatalf("record the Agent restart: %v %+v", err, decision)
		}
		if _, err := fixture.service.States(context.Background(), testCluster, "zookeeper", zookeeperRole); err != nil {
			t.Fatalf("read the states that settle the observed restart: %v", err)
		}
		if _, err := fixture.service.Verify(context.Background(), configuration.VerifyInput{
			Cluster:    testCluster,
			Definition: "zookeeper",
			Role:       zookeeperRole,
			Actor:      testActor,
		}); err != nil {
			t.Fatalf("verify the configuration after the restart: %v", err)
		}
		states, err = fixture.service.States(context.Background(), testCluster, "zookeeper", zookeeperRole)
		if err != nil {
			t.Fatalf("read the states after the restart: %v", err)
		}
		for _, state := range states.Instances {
			switch state.Instance {
			case "zk1":
				if state.PendingRestart || state.Effective[zooConfigPath] != state.Distributed[zooConfigPath] {
					t.Fatalf("zk1 state = %+v, want the observed restart and the satisfied report to make the change effective", state)
				}
			default:
				if !state.PendingRestart || len(state.Effective) != 0 {
					t.Fatalf("%s state = %+v, want still pending and not effective", state.Instance, state)
				}
			}
		}
	})
}

func TestAConfigurationChangeNeverWritesBundleActivationAndABundleChangeNeverRewritesConfiguration(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		fixture := newDistributing(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)

		var hostID string
		if err := db.SQL().QueryRowContext(context.Background(), store.Bind(db.Engine(), "SELECT host_id FROM host WHERE dns_name = ?"), zkHostA).Scan(&hostID); err != nil {
			t.Fatalf("read the host: %v", err)
		}
		insert := store.Bind(db.Engine(), `INSERT INTO bundle_activation (activation_id, host_id, bundle_id, identity, selected, recovery_required) VALUES (?, ?, ?, ?, ?, ?)`)
		if _, err := db.SQL().ExecContext(context.Background(), insert, "act-1", hostID, "zookeeper", "zookeeper-3.10.0-abcdefabcdef", true, false); err != nil {
			t.Fatalf("place the bundle activation: %v", err)
		}

		change, err := submitChange(t, fixture.service, "first", zookeeperBaseline(), nil)
		if err != nil {
			t.Fatalf("submit the change: %v", err)
		}
		if _, err := fixture.service.Distribute(context.Background(), configuration.DistributeInput{
			Cluster:    testCluster,
			Definition: "zookeeper",
			Role:       zookeeperRole,
			Version:    change.Version,
			Actor:      testActor,
			Effective:  testActor,
		}); err != nil {
			t.Fatalf("distribute the change: %v", err)
		}

		if count(t, db, "SELECT count(*) FROM bundle_activation") != 1 || count(t, db, "SELECT count(*) FROM bundle_activation_state") != 0 {
			t.Fatal("the configuration change wrote bundle activation state")
		}
		if count(t, db, "SELECT count(*) FROM configuration_instance_state") != 3 {
			t.Fatal("the configuration change recorded no per-instance state")
		}
		before, err := fixture.service.States(context.Background(), testCluster, "zookeeper", zookeeperRole)
		if err != nil {
			t.Fatalf("read the states: %v", err)
		}

		reached := store.Bind(db.Engine(), `INSERT INTO bundle_activation_state (state_id, activation_id, state, reached_by, evidence) VALUES (?, ?, ?, ?, ?)`)
		if _, err := db.SQL().ExecContext(context.Background(), reached, "state-1", "act-1", "selected_active", testActor, "evidence"); err != nil {
			t.Fatalf("record the bundle activation state: %v", err)
		}
		if count(t, db, "SELECT count(*) FROM bundle_activation_state") != 1 {
			t.Fatal("the bundle change was not recorded")
		}
		after, err := fixture.service.States(context.Background(), testCluster, "zookeeper", zookeeperRole)
		if err != nil {
			t.Fatalf("read the states after the bundle change: %v", err)
		}
		if len(after.Instances) != len(before.Instances) {
			t.Fatalf("the bundle change rewrote the configuration states")
		}
		for index, state := range after.Instances {
			previous := before.Instances[index]
			if state.Version != previous.Version || state.PendingRestart != previous.PendingRestart {
				t.Fatalf("the bundle change moved the configuration state of %s from %+v to %+v", state.Instance, previous, state)
			}
			for path, digest := range previous.Desired {
				if state.Desired[path] != digest {
					t.Fatalf("the bundle change rewrote the desired digest of %s", path)
				}
			}
		}
	})
}

func TestTheFourStatesAreQueriedSeparatelyAndCanDisagree(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		fixture := newDistributing(t, db)
		placeVoters(t, db, zkHostA, zkHostB, zkHostC)
		change, err := submitChange(t, fixture.service, "first", zookeeperBaseline(), nil)
		if err != nil {
			t.Fatalf("submit the change: %v", err)
		}

		planted := `{"` + "/etc/zookeeper/zookeeper-voter/conf/zoo.cfg" + `": "` + strings.Repeat("a", 64) + `"}`
		drifted := `{"` + "/etc/zookeeper/zookeeper-voter/conf/zoo.cfg" + `": "` + strings.Repeat("b", 64) + `"}`
		update := store.Bind(db.Engine(), `UPDATE configuration_instance_state SET distributed = ?, effective = ?, report = ?, pending_restart = ? WHERE instance = ?`)
		if _, err := db.SQL().ExecContext(context.Background(), update, planted, drifted, configuration.ReportUnsatisfied, false, "zk2"); err != nil {
			t.Fatalf("plant the disagreement: %v", err)
		}

		states, err := fixture.service.States(context.Background(), testCluster, "zookeeper", zookeeperRole)
		if err != nil {
			t.Fatalf("read the states: %v", err)
		}
		if states.Version != change.Version {
			t.Fatalf("states version = %d, want the change version %d", states.Version, change.Version)
		}
		for _, state := range states.Instances {
			if state.Instance != "zk2" {
				continue
			}
			for path, desired := range state.Desired {
				if state.Distributed[path] == desired {
					t.Fatalf("state %+v reports the desired digest as distributed", state)
				}
				if state.Effective[path] == state.Distributed[path] {
					t.Fatalf("state %+v reports the distributed digest as effective", state)
				}
				if state.Effective[path] != strings.Repeat("b", 64) {
					t.Fatalf("state %+v effective digest = %q, want the planted host digest", state, state.Effective[path])
				}
			}
			if state.Report != configuration.ReportUnsatisfied || state.PendingRestart {
				t.Fatalf("state %+v does not carry the planted report and pending flag", state)
			}
		}
	})
}

func roleStaging(t *testing.T) string {
	t.Helper()

	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	return manifest.Bootstrap.Staging.Path
}
