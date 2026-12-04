package seamb_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	refusalPolicyTarget = "hdfs/" + hostName + "/$(reboot)"
	refusalNativeTarget = "postgres/" + hostName + "/patroni"
	observedUnitTarget  = "hive/" + hostName + "/metastore"
)

type provisioned struct {
	host          inventory.Host
	operations    *operation.Service
	publicKeyPath string
	agentDir      string
	agentConfig   string
}

func provision(t *testing.T, db *store.DB, f *fixture) provisioned {
	t.Helper()

	service, err := inventory.New(inventory.Options{DB: db, Epoch: staticEpoch{}})
	if err != nil {
		t.Fatalf("build the inventory service: %v", err)
	}
	attempts, err := attempt.New(attempt.Options{DB: db, Epoch: staticEpoch{}})
	if err != nil {
		t.Fatalf("build the attempt engine: %v", err)
	}
	operations, err := operation.New(operation.Options{DB: db, Epoch: staticEpoch{}, Attempts: attempts})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}
	operator := administrator()
	ctx := context.Background()
	if _, err := service.CreateCluster(ctx, operator, clusterName); err != nil {
		t.Fatalf("create the cluster: %v", err)
	}
	fingerprint, publicKeyPath := sshHostKey(t, f.root)
	host, err := service.CreateHost(ctx, operator, clusterName, hostName, fingerprint, nil)
	if err != nil {
		t.Fatalf("create the host: %v", err)
	}
	issued, err := service.IssueEnrollmentToken(ctx, operator, clusterName, host.HostID)
	if err != nil {
		t.Fatalf("issue the enrollment token: %v", err)
	}

	agentDir := filepath.Join(f.root, "agent")
	agentConfig := f.agentConfig(t, hostName, publicKeyPath, agentDir)
	if err := enrollHost(t, agentConfig, issued.Token); err != nil {
		t.Fatalf("enroll the agent: %v", err)
	}
	return provisioned{host: host, operations: operations, publicKeyPath: publicKeyPath, agentDir: agentDir, agentConfig: agentConfig}
}

func enrollHost(t *testing.T, agentConfig, token string) error {
	t.Helper()

	enroll := exec.Command(build(t, "agent"), "enroll", "--config", agentConfig, "--token", token)
	if output, err := enroll.CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, output)
	}
	return nil
}

func administrator() api.Principal {
	return api.Principal{
		Identity:  "administrator@example",
		Effective: "administrator@example",
		Method:    "bearer",
		Grants:    []api.Grant{{Scope: "*", Verb: "*", Object: "*"}},
	}
}

func currentEpoch(t *testing.T, db *store.DB) int64 {
	t.Helper()

	var epoch int64
	query := db.Rebind("SELECT epoch_value FROM controller_epoch WHERE epoch_id = 1")
	if err := db.SQL().QueryRowContext(context.Background(), query).Scan(&epoch); err != nil {
		t.Fatalf("read the controller epoch: %v", err)
	}
	return epoch
}

func TestTheAgentReportsTypedRefusalsThatTheManagerDecides(t *testing.T) {
	controllerBinary := build(t, "controller")
	agentBinary := build(t, "agent")

	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		f := newFixture(t, database.DSN)
		manager := start(t, controllerBinary, []string{"--config", f.config(t)}, []string{"ODH_KEYSTORE_PASSPHRASE=" + passphrase})
		waitForChannel(t, manager, f.agentAddress)

		db := openDatabase(t, database.DSN)
		ready := provision(t, db, f)
		agent := start(t, agentBinary, []string{"run", "--config", ready.agentConfig}, nil)
		state := agentState(t, ready.agentDir)
		t.Cleanup(func() {
			if t.Failed() {
				t.Logf("agent log:\n%s", agent.output())
				t.Logf("manager log:\n%s", manager.output())
			}
		})
		waitForEnrollment(t, db, ready.host.HostID, state.AgentID)

		policy := ready.submit(t, "seam-b-policy", refusalPolicyTarget, "unit_active")
		native := ready.submit(t, "seam-b-native", refusalNativeTarget, "patroni_leader")

		for _, operation := range []operation.Operation{policy, native} {
			record := operation
			waitFor(t, "the refused intent of "+record.ID, func() bool {
				return unfinishedIntents(t, db, record.ID) == 0
			})
		}

		if kind := intentRefusalKind(t, db, policy.ID); kind != "policy_refused" {
			t.Fatalf("refusal kind = %q, want policy_refused for an argv-like target", kind)
		}
		if kind := intentRefusalKind(t, db, native.ID); kind != "command_failed" {
			t.Fatalf("refusal kind = %q, want command_failed when the native effect fails", kind)
		}

		for _, operation := range []operation.Operation{policy, native} {
			detail, err := ready.operations.Get(context.Background(), clusterName, operation.ID)
			if err != nil {
				t.Fatalf("read the operation %s: %v", operation.ID, err)
			}
			if detail.State != "failed" {
				t.Fatalf("operation state = %s, want failed", detail.State)
			}
			intent := detail.Steps[0].Intents[0]
			if intent.State != "failed" {
				t.Fatalf("intent state = %s, want failed", intent.State)
			}
			if len(intent.Attempts) != 1 || intent.Attempts[0].State != "result_received" {
				t.Fatalf("attempts = %+v, want one recorded result", intent.Attempts)
			}
			if intent.Attempts[0].RefusalKind != intent.RefusalKind || intent.RefusalKind == "" {
				t.Fatalf("intent = %+v, want the refusal kind on the attempt and the operation response", intent)
			}
		}
		if n := count(t, db, "SELECT count(*) FROM observation WHERE satisfies_success = TRUE AND terminal = TRUE"); n != 0 {
			t.Fatalf("terminal observations = %d, want none for a refusal", n)
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = 'intent_failed' AND controller_epoch > 0"); n != 2 {
			t.Fatalf("intent_failed audits = %d, want two with an epoch", n)
		}
		if agent.exited() {
			t.Fatalf("the agent stopped: %v\n%s", agent.result(), agent.output())
		}
	})
}

func (p provisioned) submit(t *testing.T, key, target, probe string) operation.Operation {
	t.Helper()

	submitted, err := p.operations.Submit(context.Background(), operation.Submission{
		Scope:          clusterName,
		IdempotencyKey: key,
		Kind:           operation.Kind("restart"),
		Plan: operation.Plan{Steps: []operation.Step{{
			Name: "start-role",
			Targets: []operation.Target{{
				Ref:          target,
				DesiredState: "running",
				Probe:        probe,
				EffectClass:  operation.EffectObserveFirst,
			}},
		}}},
		Actor:     "operator@example",
		Effective: "operator@example",
	})
	if err != nil {
		t.Fatalf("submit the operation %s: %v", key, err)
	}
	return submitted.Operation
}

func TestASatisfyingObservationFromTheAgentCompletesTheIntent(t *testing.T) {
	controllerBinary := build(t, "controller")

	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		f := newFixture(t, database.DSN)
		manager := start(t, controllerBinary, []string{"--config", f.config(t)}, []string{"ODH_KEYSTORE_PASSPHRASE=" + passphrase})
		waitForChannel(t, manager, f.agentAddress)

		db := openDatabase(t, database.DSN)
		ready := provision(t, db, f)
		client := agentChannelClient(t, f, ready.agentDir)
		state := agentState(t, ready.agentDir)

		submitted := ready.submit(t, "seam-b-observation", observedUnitTarget, "unit_active")

		claimed := claimWork(t, client, state.AgentID, currentEpoch(t, db))
		if !claimed.GetHasWork() {
			t.Fatalf("claim = %+v, want work", claimed)
		}
		if claimed.GetEffect().GetKind() != agentv1.EffectKind_EFFECT_KIND_UNIT_START {
			t.Fatalf("effect = %v, want the typed unit start", claimed.GetEffect().GetKind())
		}
		if unit := claimed.GetEffect().GetUnit(); unit != "odh-hive-metastore.service" {
			t.Fatalf("effect unit = %q, want the literal unit", unit)
		}
		if claimed.GetEffect().GetTarget() != "" {
			t.Fatalf("effect target = %q, want no target for a unit effect", claimed.GetEffect().GetTarget())
		}
		if claimed.GetProbe() != "unit_active" || claimed.GetEffectClass() != operation.EffectObserveFirst {
			t.Fatalf("claim = %+v, want the declared probe and effect class", claimed)
		}
		if claimed.GetLeaseExpiresAt() == nil || claimed.GetFence() != 1 {
			t.Fatalf("claim = %+v, want a lease at fence 1", claimed)
		}
		if claimed.GetTargetRef() != observedUnitTarget {
			t.Fatalf("target ref = %q, want %q", claimed.GetTargetRef(), observedUnitTarget)
		}

		acknowledged, err := client.Ack(context.Background(), &agentv1.AckRequest{
			AgentId:   state.AgentID,
			AttemptId: claimed.GetAttemptId(),
			Fence:     claimed.GetFence(),
		})
		if err != nil {
			t.Fatalf("ack: %v", err)
		}
		if !acknowledged.GetAccepted() {
			t.Fatalf("ack = %+v, want accepted", acknowledged)
		}

		result, err := client.Result(context.Background(), &agentv1.ResultRequest{
			AgentId:       state.AgentID,
			AttemptId:     claimed.GetAttemptId(),
			Fence:         claimed.GetFence(),
			Outcome:       "observed",
			Probe:         "unit_active",
			ObservedState: "active",
		})
		if err != nil {
			t.Fatalf("result: %v", err)
		}
		if !result.GetAccepted() || result.GetReason() != "completed" {
			t.Fatalf("result = %+v, want completed", result)
		}

		waitFor(t, "the completed operation", func() bool {
			return unfinishedIntents(t, db, submitted.ID) == 0
		})
		detail, err := ready.operations.Get(context.Background(), clusterName, submitted.ID)
		if err != nil {
			t.Fatalf("read the operation: %v", err)
		}
		if detail.State != "completed" {
			t.Fatalf("operation state = %s, want completed", detail.State)
		}
		intent := detail.Steps[0].Intents[0]
		if intent.State != "completed" || intent.RefusalKind != "" {
			t.Fatalf("intent = %+v, want a completed intent without a refusal", intent)
		}
		if len(intent.Attempts) != 1 || intent.Attempts[0].State != "result_received" {
			t.Fatalf("attempts = %+v, want one recorded result", intent.Attempts)
		}

		var terminal bool
		query := db.Rebind("SELECT terminal FROM observation WHERE satisfies_success = TRUE ORDER BY observed_at DESC")
		if err := db.SQL().QueryRowContext(context.Background(), query).Scan(&terminal); err != nil {
			t.Fatalf("read the observation: %v", err)
		}
		if !terminal {
			t.Fatal("the deciding observation is not terminal")
		}

		if next := claimWork(t, client, state.AgentID, currentEpoch(t, db)); next.GetHasWork() {
			t.Fatalf("a completed intent was claimed again: %+v", next)
		}
	})
}

func claimWork(t *testing.T, client agentv1.AgentChannelClient, agentID string, epoch int64) *agentv1.ClaimResponse {
	t.Helper()

	claimCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	claimed, err := client.Claim(claimCtx, &agentv1.ClaimRequest{AgentId: agentID, EpochSeen: epoch})
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	return claimed
}

func agentChannelClient(t *testing.T, f *fixture, agentDir string) agentv1.AgentChannelClient {
	t.Helper()

	certificate, err := agentclient.LoadCertificate(agentDir)
	if err != nil {
		t.Fatalf("load the agent certificate: %v", err)
	}
	rootPEM, err := os.ReadFile(f.rootPEMPath)
	if err != nil {
		t.Fatalf("read the trust anchor: %v", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(rootPEM) {
		t.Fatal("the trust anchor is not a PEM certificate")
	}
	config := &tls.Config{
		RootCAs:      roots,
		ServerName:   dnsName,
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{certificate},
	}
	connection, err := grpc.NewClient(f.managerURL, grpc.WithTransportCredentials(credentials.NewTLS(config)))
	if err != nil {
		t.Fatalf("dial the agent channel: %v", err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	return agentv1.NewAgentChannelClient(connection)
}

func unfinishedIntents(t *testing.T, db *store.DB, operationID string) int {
	t.Helper()

	var remaining int
	query := db.Rebind("SELECT count(*) FROM target_intent t JOIN operation_step s ON s.step_id = t.step_id WHERE s.operation_id = ? AND t.state IN ('not_run', 'claimed', 'executing')")
	if err := db.SQL().QueryRowContext(context.Background(), query, operationID).Scan(&remaining); err != nil {
		return -1
	}
	return remaining
}

func intentRefusalKind(t *testing.T, db *store.DB, operationID string) string {
	t.Helper()

	query := db.Rebind("SELECT a.refusal_kind FROM attempt a JOIN target_intent t ON t.intent_id = a.intent_id JOIN operation_step s ON s.step_id = t.step_id WHERE s.operation_id = ?")
	var kind sql.NullString
	if err := db.SQL().QueryRowContext(context.Background(), query, operationID).Scan(&kind); err != nil {
		t.Fatalf("read the refusal kind: %v", err)
	}
	return kind.String
}

func TestAClaimWithoutAnAgentCertificateIsRefused(t *testing.T) {
	controllerBinary := build(t, "controller")

	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		f := newFixture(t, database.DSN)
		manager := start(t, controllerBinary, []string{"--config", f.config(t)}, []string{"ODH_KEYSTORE_PASSPHRASE=" + passphrase})
		waitForChannel(t, manager, f.agentAddress)

		rootPEM, err := os.ReadFile(f.rootPEMPath)
		if err != nil {
			t.Fatalf("read the trust anchor: %v", err)
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(rootPEM) {
			t.Fatal("the trust anchor is not a PEM certificate")
		}
		connection, err := grpc.NewClient(f.managerURL, grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{
			RootCAs:    roots,
			ServerName: dnsName,
			MinVersion: tls.VersionTLS12,
		})))
		if err != nil {
			t.Fatalf("dial the agent channel: %v", err)
		}
		t.Cleanup(func() { _ = connection.Close() })

		claimCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err = agentv1.NewAgentChannelClient(connection).Claim(claimCtx, &agentv1.ClaimRequest{AgentId: "agent-unenrolled"})
		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("claim without a certificate = %v, want unauthenticated", err)
		}
	})
}

func TestTheAgentSeesTheCancelFlagAndReportsTheObservedStop(t *testing.T) {
	controllerBinary := build(t, "controller")

	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		f := newFixture(t, database.DSN)
		manager := start(t, controllerBinary, []string{"--config", f.config(t)}, []string{"ODH_KEYSTORE_PASSPHRASE=" + passphrase})
		waitForChannel(t, manager, f.agentAddress)

		db := openDatabase(t, database.DSN)
		ready := provision(t, db, f)
		client := agentChannelClient(t, f, ready.agentDir)
		state := agentState(t, ready.agentDir)

		submitted := ready.submit(t, "seam-b-cancel", observedUnitTarget, "unit_active")
		claimed := claimWork(t, client, state.AgentID, currentEpoch(t, db))
		if !claimed.GetHasWork() {
			t.Fatalf("claim = %+v, want work", claimed)
		}
		acknowledged, err := client.Ack(context.Background(), &agentv1.AckRequest{
			AgentId:   state.AgentID,
			AttemptId: claimed.GetAttemptId(),
			Fence:     claimed.GetFence(),
		})
		if err != nil || !acknowledged.GetAccepted() {
			t.Fatalf("ack = %+v (%v), want accepted", acknowledged, err)
		}

		cancelled, err := ready.operations.Cancel(context.Background(), operation.CancelInput{
			Scope:         clusterName,
			OperationID:   submitted.ID,
			Actor:         "operator@example",
			Effective:     "operator@example",
			CorrelationID: "seam-b-cancel",
		})
		if err != nil {
			t.Fatalf("cancel the operation: %v", err)
		}
		if cancelled.State != operation.StateCancelling {
			t.Fatalf("operation state = %s, want cancelling", cancelled.State)
		}
		if intent := cancelled.Steps[0].Intents[0]; intent.State != operation.StateCancelling || intent.CancelRequestedAt == nil {
			t.Fatalf("intent = %+v, want a recorded cancel request", intent)
		}
		if again := claimWork(t, client, state.AgentID, currentEpoch(t, db)); again.GetHasWork() {
			t.Fatalf("a cancelling intent was claimed again: %+v, want a cancel never read as proof", again)
		}

		renewed, err := client.RenewLease(context.Background(), &agentv1.RenewLeaseRequest{
			AgentId:   state.AgentID,
			AttemptId: claimed.GetAttemptId(),
			Fence:     claimed.GetFence(),
		})
		if err != nil {
			t.Fatalf("renew the lease: %v", err)
		}
		if !renewed.GetAccepted() {
			t.Fatalf("renewal = %+v, want accepted while the stop is outstanding", renewed)
		}
		if !renewed.GetCancelRequested() {
			t.Fatal("the renewal did not carry the cancellation flag")
		}
		if renewed.GetLeaseExpiresAt() == nil {
			t.Fatal("the renewal carried no lease expiry")
		}

		stopped, err := client.Result(context.Background(), &agentv1.ResultRequest{
			AgentId:       state.AgentID,
			AttemptId:     claimed.GetAttemptId(),
			Fence:         claimed.GetFence(),
			Outcome:       "observed",
			Probe:         "unit_active",
			ObservedState: "inactive",
		})
		if err != nil {
			t.Fatalf("report the observation: %v", err)
		}
		if !stopped.GetAccepted() || stopped.GetReason() != "cancelled" {
			t.Fatalf("result = %+v, want cancelled", stopped)
		}

		detail, err := ready.operations.Get(context.Background(), clusterName, submitted.ID)
		if err != nil {
			t.Fatalf("read the operation: %v", err)
		}
		if detail.State != operation.StateCancelled {
			t.Fatalf("operation state = %s, want cancelled", detail.State)
		}
		intent := detail.Steps[0].Intents[0]
		if intent.State != operation.StateCancelled || intent.DecidingObservationID == "" {
			t.Fatalf("intent = %+v, want a cancelled intent with its deciding observation", intent)
		}
		if len(intent.Observations) != 1 || !intent.Observations[0].Terminal || intent.Observations[0].ObservedState != "inactive" {
			t.Fatalf("observations = %+v, want the terminal stop observation", intent.Observations)
		}
		var terminal bool
		query := db.Rebind("SELECT terminal FROM observation WHERE observation_id = ?")
		if err := db.SQL().QueryRowContext(context.Background(), query, intent.DecidingObservationID).Scan(&terminal); err != nil {
			t.Fatalf("read the deciding observation: %v", err)
		}
		if !terminal {
			t.Fatal("the deciding observation is not terminal")
		}
	})
}
