package agentchannel_test

import (
	"context"
	"testing"
	"time"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/agentchannel"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/compat"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	oldAgentVersion   = "1.0.0"
	newManagerVersion = "2.0.0"
	undeclaredVersion = "0.9.0"
	upgradeCluster    = "cluster-a"
	upgradeHostName   = "node-upgrade.example.test"
	upgradeAgentID    = "agent-before-upgrade"
)

func newUpgradeFixture(t *testing.T, db *store.DB) (*channelFixture, *compat.Service, *attempt.Manager) {
	t.Helper()

	now := time.Now().UTC()
	identity, root, intermediate := channelIdentity(t, now)
	epoch := staticEpoch{value: testEpoch, holds: true}

	attempts, err := attempt.New(attempt.Options{DB: db, Epoch: epoch, Lease: time.Minute, Derivation: declaredDerivation(t)})
	if err != nil {
		t.Fatalf("build the attempt manager: %v", err)
	}
	service, err := compat.New(compat.Options{DB: db, Epoch: epoch, Attempts: attempts, Version: newManagerVersion})
	if err != nil {
		t.Fatalf("build the compatibility service: %v", err)
	}

	f := newCompatibleChannelFixture(t, db, identity, root, intermediate, newManagerVersion, service)
	return f, service, attempts
}

func (f *channelFixture) connectedAgent(t *testing.T, host inventoryHost, token string) (string, agentv1.AgentChannelClient) {
	t.Helper()

	response, keyPEM := f.enroll(t, f.client(t, nil), host.dnsName, host.fingerprint, token)
	if !response.GetAccepted() {
		t.Fatalf("enrollment was refused: %s", response.GetReason())
	}
	return response.GetAgentId(), f.client(t, f.clientCertificate(t, response, keyPEM))
}

func issueWork(t *testing.T, db *store.DB, f *channelFixture, attempts *attempt.Manager, key string, agentID string) attempt.Claimed {
	t.Helper()

	ctx := context.Background()
	operations, err := operation.New(operation.Options{DB: db, Epoch: f.epoch, Attempts: attempts, Derivation: declaredDerivation(t)})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}
	if _, err := operations.Submit(ctx, operation.Submission{
		Scope:          upgradeCluster,
		IdempotencyKey: key,
		Kind:           operation.Kind("restart"),
		Plan: operation.Plan{Steps: []operation.Step{{
			Name: "start-datanode",
			Targets: []operation.Target{{
				Ref:          "datanode/" + upgradeHostName + "/dn7",
				DesiredState: "running",
				Probe:        effect.ProbeUnitActive,
				EffectClass:  operation.EffectObserveFirst,
			}},
		}}},
		Actor:     administrator().Identity,
		Effective: administrator().Effective,
	}); err != nil {
		t.Fatalf("submit the operation: %v", err)
	}
	claimed, err := attempts.Claim(ctx, attempt.ClaimInput{AgentID: agentID, Host: upgradeHostName})
	if err != nil {
		t.Fatalf("claim the intent: %v", err)
	}
	if !claimed.HasWork {
		t.Fatal("the claim received no work")
	}
	return claimed
}

func TestAnAdmittedOldAgentHeartbeatsAndDeliversIssuedResultsInsideTheWindow(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f, service, attempts := newUpgradeFixture(t, db)
		ctx := context.Background()

		host, token := f.seedHost(t, upgradeCluster, upgradeHostName, "SHA256:upgrade")
		agentID, client := f.connectedAgent(t, inventoryHost{dnsName: host.DNSName, fingerprint: host.SSHHostKeyFingerprint}, token)
		claimed := issueWork(t, db, f, attempts, "upgrade-inflight-1", agentID)

		if _, err := service.Start(ctx, administrator().Identity, oldAgentVersion); err != nil {
			t.Fatalf("start the upgrade transition: %v", err)
		}

		hello, err := client.Hello(ctx, &agentv1.HelloRequest{AgentId: agentID, AgentVersion: oldAgentVersion, EpochSeen: testEpoch})
		if err != nil {
			t.Fatalf("Hello from the old agent: %v", err)
		}
		if !hello.GetAccepted() || !hello.GetCompatibility() || hello.GetEpoch() != testEpoch {
			t.Fatalf("Hello from the old agent = %+v, want an admitted compatibility use at epoch %d", hello, testEpoch)
		}

		beat, err := client.Heartbeat(ctx, &agentv1.HeartbeatRequest{AgentId: agentID, AgentVersion: oldAgentVersion, EpochSeen: testEpoch})
		if err != nil {
			t.Fatalf("heartbeat from the old agent: %v", err)
		}
		if !beat.GetAccepted() || !beat.GetCompatibility() || beat.GetEpoch() != testEpoch {
			t.Fatalf("heartbeat from the old agent = %+v, want an admitted compatibility use", beat)
		}

		claim, err := client.Claim(ctx, &agentv1.ClaimRequest{AgentId: agentID, AgentVersion: oldAgentVersion, EpochSeen: testEpoch})
		if err != nil {
			t.Fatalf("claim from the old agent: %v", err)
		}
		if claim.GetHasWork() || claim.GetReason() != compat.ReasonWindowRefused {
			t.Fatalf("claim from the old agent = %+v, want no work and %s", claim, compat.ReasonWindowRefused)
		}
		if audit := lastAudit(t, db, "attempt_claim"); audit.NewState != "refused" || audit.Detail["reason"] != compat.ReasonWindowRefused {
			t.Fatalf("attempt_claim refusal audit = %+v", audit)
		}
		if n := count(t, db, "SELECT count(*) FROM attempt"); n != 1 {
			t.Fatalf("attempts = %d, want the one issued before the upgrade", n)
		}

		result, err := client.Result(ctx, &agentv1.ResultRequest{
			AgentId:       agentID,
			AttemptId:     claimed.AttemptID,
			Fence:         claimed.Fence,
			Outcome:       effect.OutcomeObserved,
			Probe:         effect.ProbeUnitActive,
			ObservedState: effect.StateActive,
		})
		if err != nil {
			t.Fatalf("result from the old agent: %v", err)
		}
		if !result.GetAccepted() {
			t.Fatalf("result from the old agent = %+v, want accepted", result)
		}

		var intentState string
		if err := db.SQL().QueryRowContext(ctx, db.Rebind("SELECT state FROM target_intent WHERE intent_id = ?"), claimed.IntentID).Scan(&intentState); err != nil {
			t.Fatalf("read the target intent: %v", err)
		}
		if intentState != attempt.IntentCompleted {
			t.Fatalf("intent state = %s, want completed by the result of the old agent", intentState)
		}

		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ? AND controller_epoch = ?", compat.ActionAccepted, testEpoch); n != 2 {
			t.Fatalf("compatibility_accepted audits = %d, want the hello and the result at epoch %d", n, testEpoch)
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ? AND detail LIKE ?", compat.ActionAccepted, "%agent_heartbeat%"); n != 0 {
			t.Fatalf("compatibility_accepted audits for heartbeats = %d, want the liveness accepted by the heartbeat itself", n)
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ? AND detail LIKE ?", compat.ActionAccepted, "%agent_hello%"); n != 1 {
			t.Fatalf("compatibility_accepted audits for hellos = %d, want one", n)
		}
	})
}

func TestCompatibilityIsRefusedAtAndAfterExpiry(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f, service, attempts := newUpgradeFixture(t, db)
		ctx := context.Background()

		host, token := f.seedHost(t, upgradeCluster, upgradeHostName, "SHA256:upgrade")
		issueWork(t, db, f, attempts, "upgrade-outstanding-1", upgradeAgentID)

		transition, err := service.Start(ctx, administrator().Identity, oldAgentVersion)
		if err != nil {
			t.Fatalf("start the upgrade transition: %v", err)
		}
		agentID, client := f.connectedAgent(t, inventoryHost{dnsName: host.DNSName, fingerprint: host.SSHHostKeyFingerprint}, token)

		moveIntoThePast(t, db,
			"UPDATE upgrade_transition SET started_at = CURRENT_TIMESTAMP(6) - INTERVAL '5 hours' WHERE transition_id = ?",
			"UPDATE upgrade_transition SET started_at = DATE_SUB(CURRENT_TIMESTAMP(6), INTERVAL 5 HOUR) WHERE transition_id = ?",
			transition.TransitionID)
		moveIntoThePast(t, db,
			"UPDATE target_intent SET lease_expires_at = CURRENT_TIMESTAMP(6) - INTERVAL '5 minutes'",
			"UPDATE target_intent SET lease_expires_at = DATE_SUB(CURRENT_TIMESTAMP(6), INTERVAL 5 MINUTE)")

		hello, err := client.Hello(ctx, &agentv1.HelloRequest{AgentId: agentID, AgentVersion: oldAgentVersion, EpochSeen: testEpoch})
		if err != nil {
			t.Fatalf("Hello after the window: %v", err)
		}
		if hello.GetAccepted() || hello.GetReason() != compat.ReasonCompatibilityExpired || hello.GetCompatibility() {
			t.Fatalf("Hello after the window = %+v, want %s", hello, compat.ReasonCompatibilityExpired)
		}

		beat, err := client.Heartbeat(ctx, &agentv1.HeartbeatRequest{AgentId: agentID, AgentVersion: oldAgentVersion, EpochSeen: testEpoch})
		if err != nil {
			t.Fatalf("heartbeat after the window: %v", err)
		}
		if beat.GetAccepted() || beat.GetReason() != compat.ReasonCompatibilityExpired {
			t.Fatalf("heartbeat after the window = %+v, want %s", beat, compat.ReasonCompatibilityExpired)
		}

		claim, err := client.Claim(ctx, &agentv1.ClaimRequest{AgentId: agentID, AgentVersion: oldAgentVersion, EpochSeen: testEpoch})
		if err != nil {
			t.Fatalf("claim after the window: %v", err)
		}
		if claim.GetHasWork() || claim.GetReason() != compat.ReasonCompatibilityExpired {
			t.Fatalf("claim after the window = %+v, want %s", claim, compat.ReasonCompatibilityExpired)
		}

		var state string
		if err := db.SQL().QueryRowContext(ctx, db.Rebind("SELECT state FROM upgrade_transition WHERE transition_id = ?"), transition.TransitionID).Scan(&state); err != nil {
			t.Fatalf("read the upgrade transition: %v", err)
		}
		if state != compat.StateExpired {
			t.Fatalf("transition state = %s, want expired", state)
		}

		var intentState, attemptState string
		if err := db.SQL().QueryRowContext(ctx, db.Rebind("SELECT state FROM target_intent LIMIT 1")).Scan(&intentState); err != nil {
			t.Fatalf("read the outstanding target intent: %v", err)
		}
		if err := db.SQL().QueryRowContext(ctx, db.Rebind("SELECT state FROM attempt LIMIT 1")).Scan(&attemptState); err != nil {
			t.Fatalf("read the outstanding attempt: %v", err)
		}
		if intentState != attempt.IntentUnresolved || attemptState != attempt.AttemptAbandoned {
			t.Fatalf("outstanding work = %s/%s, want unresolved/abandoned after the sweep", intentState, attemptState)
		}

		status, err := service.Status(ctx)
		if err != nil {
			t.Fatalf("read the upgrade transition status: %v", err)
		}
		if status.State != compat.StateExpired || status.Unresolved.Intents != 1 || status.Unresolved.Attempts != 0 {
			t.Fatalf("status = %+v, want the expired window with one unresolved intent", status)
		}

		var epoch int64
		if err := db.SQL().QueryRowContext(ctx, db.Rebind("SELECT controller_epoch FROM management_audit WHERE action = ? ORDER BY audit_id DESC LIMIT 1"), compat.ActionExpired).Scan(&epoch); err != nil {
			t.Fatalf("read the transition_expired audit: %v", err)
		}
		if epoch != testEpoch {
			t.Fatalf("transition_expired audit epoch = %d, want %d", epoch, testEpoch)
		}
		if audit := lastAudit(t, db, "agent_heartbeat"); audit.NewState != "refused" || audit.Detail["reason"] != compat.ReasonCompatibilityExpired {
			t.Fatalf("refusal audit = %+v", audit)
		}
	})
}

func TestAnUnsupportedPairIsRefusedAndNeverPaired(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f, service, _ := newUpgradeFixture(t, db)
		ctx := context.Background()

		host, token := f.seedHost(t, upgradeCluster, upgradeHostName, "SHA256:upgrade")
		agentID, client := f.connectedAgent(t, inventoryHost{dnsName: host.DNSName, fingerprint: host.SSHHostKeyFingerprint}, token)

		absent, err := client.Hello(ctx, &agentv1.HelloRequest{AgentId: agentID, AgentVersion: oldAgentVersion, EpochSeen: testEpoch})
		if err != nil {
			t.Fatalf("Hello without a transition: %v", err)
		}
		if absent.GetAccepted() || absent.GetReason() != compat.ReasonTransitionAbsent {
			t.Fatalf("Hello without a transition = %+v, want %s", absent, compat.ReasonTransitionAbsent)
		}

		if _, err := service.Start(ctx, administrator().Identity, oldAgentVersion); err != nil {
			t.Fatalf("start the upgrade transition: %v", err)
		}

		unpaired, err := client.Hello(ctx, &agentv1.HelloRequest{AgentId: agentID, AgentVersion: undeclaredVersion, EpochSeen: testEpoch})
		if err != nil {
			t.Fatalf("Hello with an undeclared version: %v", err)
		}
		if unpaired.GetAccepted() || unpaired.GetReason() != compat.ReasonPairUnsupported || unpaired.GetCompatibility() {
			t.Fatalf("Hello with an undeclared version = %+v, want %s", unpaired, compat.ReasonPairUnsupported)
		}

		claim, err := client.Claim(ctx, &agentv1.ClaimRequest{AgentId: agentID, AgentVersion: undeclaredVersion, EpochSeen: testEpoch})
		if err != nil {
			t.Fatalf("claim with an undeclared version: %v", err)
		}
		if claim.GetHasWork() || claim.GetReason() != compat.ReasonPairUnsupported {
			t.Fatalf("claim with an undeclared version = %+v, want %s", claim, compat.ReasonPairUnsupported)
		}

		if audit := lastAudit(t, db, "agent_hello"); audit.NewState != "refused" || audit.Detail["reason"] != compat.ReasonPairUnsupported {
			t.Fatalf("pair_unsupported refusal audit = %+v", audit)
		}
	})
}

func TestASameVersionAgentIsUnaffectedByAnOpenTransition(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f, service, _ := newUpgradeFixture(t, db)
		ctx := context.Background()

		if _, err := service.Start(ctx, administrator().Identity, oldAgentVersion); err != nil {
			t.Fatalf("start the upgrade transition: %v", err)
		}
		host, token := f.seedHost(t, upgradeCluster, upgradeHostName, "SHA256:upgrade")
		agentID, client := f.connectedAgent(t, inventoryHost{dnsName: host.DNSName, fingerprint: host.SSHHostKeyFingerprint}, token)

		hello, err := client.Hello(ctx, &agentv1.HelloRequest{AgentId: agentID, AgentVersion: newManagerVersion, EpochSeen: testEpoch})
		if err != nil {
			t.Fatalf("Hello from a same-version agent: %v", err)
		}
		if !hello.GetAccepted() || hello.GetCompatibility() {
			t.Fatalf("Hello from a same-version agent = %+v, want an ordinary acceptance", hello)
		}

		claim, err := client.Claim(ctx, &agentv1.ClaimRequest{AgentId: agentID, AgentVersion: newManagerVersion, EpochSeen: testEpoch})
		if err != nil {
			t.Fatalf("claim from a same-version agent: %v", err)
		}
		if claim.GetHasWork() || claim.GetReason() != agentchannel.ReasonNoWork {
			t.Fatalf("claim from a same-version agent = %+v, want no work", claim)
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ?", compat.ActionAccepted); n != 0 {
			t.Fatalf("compatibility_accepted audits = %d, want none for a same-version agent", n)
		}
	})
}

type inventoryHost struct {
	dnsName     string
	fingerprint string
}

func moveIntoThePast(t *testing.T, db *store.DB, postgres string, mysql string, arguments ...any) {
	t.Helper()

	query := postgres
	if db.Engine() == store.EngineMySQL {
		query = mysql
	}
	if _, err := db.SQL().ExecContext(context.Background(), db.Rebind(query), arguments...); err != nil {
		t.Fatalf("move the window into the past: %v", err)
	}
}
