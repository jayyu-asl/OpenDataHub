package agentchannel_test

import (
	"context"
	"database/sql"
	"testing"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

var runCommandArgv = []string{"/usr/bin/systemctl", "stop", "odh-datanode-dn7.service"}

func issueCommand(t *testing.T, db *store.DB, f *channelFixture, attempts *attempt.Manager, key string) {
	t.Helper()

	operations, err := operation.New(operation.Options{DB: db, Epoch: f.epoch, Attempts: attempts, Derivation: declaredDerivation(t)})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}
	if _, err := operations.Submit(context.Background(), operation.Submission{
		Scope:          upgradeCluster,
		IdempotencyKey: key,
		Kind:           operation.KindAgentCommand,
		Plan: operation.Plan{Steps: []operation.Step{{
			Name: "run-command",
			Targets: []operation.Target{{
				Ref:          "agent_command/" + upgradeHostName + "/" + key,
				DesiredState: effect.StateCompleted,
				Probe:        effect.ProbeCommandCompleted,
				EffectClass:  operation.EffectNonRetryable,
				Command:      runCommandArgv,
				Stdin:        "input\n",
			}},
		}}},
		Actor:     administrator().Identity,
		Effective: administrator().Effective,
	}); err != nil {
		t.Fatalf("submit the command operation: %v", err)
	}
}

func TestTheClaimCarriesTheCommandTheIntentStored(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f, _, attempts := newUpgradeFixture(t, db)
		ctx := context.Background()

		host, token := f.seedHost(t, upgradeCluster, upgradeHostName, "SHA256:command-claim")
		agentID, client := f.connectedAgent(t, inventoryHost{dnsName: host.DNSName, fingerprint: host.SSHHostKeyFingerprint}, token)
		issueCommand(t, db, f, attempts, "command-claim")

		claimed, err := client.Claim(ctx, &agentv1.ClaimRequest{AgentId: agentID, EpochSeen: testEpoch})
		if err != nil {
			t.Fatalf("claim: %v", err)
		}
		if !claimed.GetHasWork() {
			t.Fatalf("claim = %+v, want the command", claimed)
		}
		if claimed.GetEffect().GetKind() != effect.KindRunCommand {
			t.Fatalf("effect = %v, want the run-command kind", claimed.GetEffect().GetKind())
		}
		if got := claimed.GetEffect().GetArgv(); len(got) != len(runCommandArgv) || got[0] != runCommandArgv[0] || got[2] != runCommandArgv[2] {
			t.Fatalf("effect argv = %v, want the argument vector the intent stored", got)
		}
		if got := string(claimed.GetEffect().GetStdin()); got != "input\n" {
			t.Fatalf("effect stdin = %q, want the standard input the intent stored", got)
		}
		if claimed.GetEffect().GetUnit() != "" || claimed.GetEffect().GetTarget() != "" {
			t.Fatalf("effect = %+v, want no unit and no target for a command", claimed.GetEffect())
		}
		if claimed.GetProbe() != effect.ProbeCommandCompleted {
			t.Fatalf("probe = %q, want the command probe", claimed.GetProbe())
		}
	})
}

func TestACommandResultReachesTheObservationWithItsStatusAndOutput(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f, _, attempts := newUpgradeFixture(t, db)
		ctx := context.Background()

		host, token := f.seedHost(t, upgradeCluster, upgradeHostName, "SHA256:command-result")
		agentID, client := f.connectedAgent(t, inventoryHost{dnsName: host.DNSName, fingerprint: host.SSHHostKeyFingerprint}, token)
		issueCommand(t, db, f, attempts, "command-result")

		claimed, err := client.Claim(ctx, &agentv1.ClaimRequest{AgentId: agentID, EpochSeen: testEpoch})
		if err != nil || !claimed.GetHasWork() {
			t.Fatalf("claim = %+v (%v), want the command", claimed, err)
		}
		ack, err := client.Ack(ctx, &agentv1.AckRequest{AgentId: agentID, AttemptId: claimed.GetAttemptId(), Fence: claimed.GetFence()})
		if err != nil || !ack.GetAccepted() {
			t.Fatalf("ack = %+v (%v), want accepted", ack, err)
		}

		result, err := client.Result(ctx, &agentv1.ResultRequest{
			AgentId:         agentID,
			AttemptId:       claimed.GetAttemptId(),
			Fence:           claimed.GetFence(),
			Outcome:         effect.OutcomeObserved,
			Probe:           effect.ProbeCommandCompleted,
			ObservedState:   effect.StateCompleted,
			ExitStatus:      3,
			Stdout:          []byte("half\ndone\n"),
			Stderr:          []byte("unit not found\n"),
			StdoutTruncated: true,
		})
		if err != nil {
			t.Fatalf("result: %v", err)
		}
		if !result.GetAccepted() || result.GetReason() != attempt.IntentCompleted {
			t.Fatalf("result = %+v, want the command completed", result)
		}

		var exitStatus int32
		var stdout, stderr string
		var truncated, stderrTruncated bool
		var digest string
		var satisfies, terminal bool
		query := db.Rebind("SELECT exit_status, stdout, stderr, stdout_truncated, stderr_truncated, satisfies_success, terminal, evidence_digest FROM observation WHERE attempt_id = ?")
		if err := db.SQL().QueryRowContext(ctx, query, claimed.GetAttemptId()).Scan(&exitStatus, &stdout, &stderr, &truncated, &stderrTruncated, &satisfies, &terminal, &digest); err != nil {
			t.Fatalf("read the observation: %v", err)
		}
		if exitStatus != 3 || stdout != "half\ndone\n" || stderr != "unit not found\n" || !truncated || stderrTruncated {
			t.Fatalf("observation = %d / %q / %q / %v / %v, want the command's own answer", exitStatus, stdout, stderr, truncated, stderrTruncated)
		}
		if !satisfies || !terminal {
			t.Fatalf("observation satisfied %v terminal %v, want the deciding reading", satisfies, terminal)
		}

		recomputed := attempt.Evidence{
			AttemptID:       claimed.GetAttemptId(),
			Fence:           claimed.GetFence(),
			Outcome:         effect.OutcomeObserved,
			Probe:           effect.ProbeCommandCompleted,
			ObservedState:   effect.StateCompleted,
			ExitStatus:      exitStatus,
			Stdout:          stdout,
			Stderr:          stderr,
			StdoutTruncated: truncated,
			StderrTruncated: stderrTruncated,
		}.Digest()
		if digest != recomputed {
			t.Fatalf("evidence digest = %q, want %q recomputed from the record", digest, recomputed)
		}

		var attemptsRecorded int
		attemptQuery := db.Rebind("SELECT count(*) FROM attempt WHERE intent_id = (SELECT intent_id FROM attempt WHERE attempt_id = ?)")
		if err := db.SQL().QueryRowContext(ctx, attemptQuery, claimed.GetAttemptId()).Scan(&attemptsRecorded); err != nil {
			t.Fatalf("count the attempts: %v", err)
		}
		if attemptsRecorded != 1 {
			t.Fatalf("attempts = %d, want the command run once", attemptsRecorded)
		}
	})
}

func TestACommandNoEntryAdmitsReachesTheRecordAndIsNotRetried(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f, _, attempts := newUpgradeFixture(t, db)
		ctx := context.Background()

		host, token := f.seedHost(t, upgradeCluster, upgradeHostName, "SHA256:command-refusal")
		agentID, client := f.connectedAgent(t, inventoryHost{dnsName: host.DNSName, fingerprint: host.SSHHostKeyFingerprint}, token)
		issueCommand(t, db, f, attempts, "command-refusal")

		claimed, err := client.Claim(ctx, &agentv1.ClaimRequest{AgentId: agentID, EpochSeen: testEpoch})
		if err != nil || !claimed.GetHasWork() {
			t.Fatalf("claim = %+v (%v), want the command", claimed, err)
		}
		ack, err := client.Ack(ctx, &agentv1.AckRequest{AgentId: agentID, AttemptId: claimed.GetAttemptId(), Fence: claimed.GetFence()})
		if err != nil || !ack.GetAccepted() {
			t.Fatalf("ack = %+v (%v), want accepted", ack, err)
		}

		command := "/opt/odh/bundles/zookeeper-3.10.0/zookeeper/bin/zkServer.sh --config /etc/zookeeper/zookeeper-voter/conf stop"
		result, err := client.Result(ctx, &agentv1.ResultRequest{
			AgentId:       agentID,
			AttemptId:     claimed.GetAttemptId(),
			Fence:         claimed.GetFence(),
			Outcome:       effect.OutcomeFailed,
			RefusalKind:   effect.RefusalPolicyRefused,
			Probe:         effect.ProbeCommandCompleted,
			ObservedState: "refused_target",
			Operation:     effect.KindName(effect.KindRunCommand),
			Command:       command,
			MissingList:   "odh-agent",
		})
		if err != nil {
			t.Fatalf("result: %v", err)
		}
		if !result.GetAccepted() || result.GetReason() != attempt.IntentFailed {
			t.Fatalf("result = %+v, want the refusal recorded as a failed intent", result)
		}

		var refusal, recorded, list string
		query := db.Rebind("SELECT refusal_kind, refusal_command, refusal_missing_list FROM attempt WHERE attempt_id = ?")
		if err := db.SQL().QueryRowContext(ctx, query, claimed.GetAttemptId()).Scan(&refusal, &recorded, &list); err != nil {
			t.Fatalf("read the recorded refusal: %v", err)
		}
		if refusal != effect.RefusalPolicyRefused || recorded != command || list != "odh-agent" {
			t.Fatalf("refusal = %q / %q / %q, want the kind, the command and the list", refusal, recorded, list)
		}

		var observations int
		countQuery := db.Rebind("SELECT count(*) FROM observation WHERE satisfies_success = TRUE")
		if err := db.SQL().QueryRowContext(ctx, countQuery).Scan(&observations); err != nil && err != sql.ErrNoRows {
			t.Fatalf("count the satisfying observations: %v", err)
		}
		if observations != 0 {
			t.Fatalf("satisfying observations = %d, want none for a refusal", observations)
		}

		audit := lastAudit(t, db, "intent_failed")
		if audit.Detail["refusal_kind"] != effect.RefusalPolicyRefused || audit.Detail["command"] != command || audit.Detail["missing_list"] != "odh-agent" {
			t.Fatalf("intent_failed detail = %v, want the typed policy refusal", audit.Detail)
		}

		next, err := client.Claim(ctx, &agentv1.ClaimRequest{AgentId: agentID, EpochSeen: testEpoch})
		if err != nil {
			t.Fatalf("claim again: %v", err)
		}
		if next.GetHasWork() {
			t.Fatalf("claim = %+v, want the refused command retried by nothing", next)
		}
	})
}
