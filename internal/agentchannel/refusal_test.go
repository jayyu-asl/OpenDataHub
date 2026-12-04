package agentchannel_test

import (
	"context"
	"testing"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

func TestAPolicyRefusalFromTheAgentReachesTheRecordWithItsOperationCommandAndList(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f, _, attempts := newUpgradeFixture(t, db)
		ctx := context.Background()

		host, token := f.seedHost(t, upgradeCluster, upgradeHostName, "SHA256:refusal")
		agentID, client := f.connectedAgent(t, inventoryHost{dnsName: host.DNSName, fingerprint: host.SSHHostKeyFingerprint}, token)
		claimed := issueWork(t, db, f, attempts, "refusal-1", agentID)

		ack, err := client.Ack(ctx, &agentv1.AckRequest{AgentId: agentID, AttemptId: claimed.AttemptID, Fence: claimed.Fence})
		if err != nil || !ack.GetAccepted() {
			t.Fatalf("ack = %+v (%v), want accepted", ack, err)
		}

		command := "/usr/bin/systemctl start odh-datanode-dn7.service"
		result, err := client.Result(ctx, &agentv1.ResultRequest{
			AgentId:           agentID,
			AttemptId:         claimed.AttemptID,
			Fence:             claimed.Fence,
			Outcome:           effect.OutcomeFailed,
			RefusalKind:       effect.RefusalPolicyRefused,
			Probe:             effect.ProbeUnitActive,
			ObservedState:     "native_error=0000000000000000000000000000000000000000000000000000000000000000",
			MissingPrivileges: []string{command},
			Operation:         "unit_start",
			Command:           command,
			MissingList:       "odh-agent",
		})
		if err != nil {
			t.Fatalf("result: %v", err)
		}
		if !result.GetAccepted() || result.GetReason() != attempt.IntentFailed {
			t.Fatalf("result = %+v, want a failed intent", result)
		}

		var kind, operation, recorded, list string
		query := db.Rebind("SELECT refusal_kind, refusal_operation, refusal_command, refusal_missing_list FROM attempt WHERE attempt_id = ?")
		if err := db.SQL().QueryRowContext(ctx, query, claimed.AttemptID).Scan(&kind, &operation, &recorded, &list); err != nil {
			t.Fatalf("read the recorded refusal: %v", err)
		}
		if kind != effect.RefusalPolicyRefused || operation != "unit_start" || recorded != command || list != "odh-agent" {
			t.Fatalf("recorded refusal = %q / %q / %q / %q, want the kind, the operation, the literal command and the list", kind, operation, recorded, list)
		}

		audit := lastAudit(t, db, "intent_failed")
		if audit.Detail["refusal_kind"] != effect.RefusalPolicyRefused || audit.Detail["operation"] != "unit_start" || audit.Detail["command"] != command || audit.Detail["missing_list"] != "odh-agent" {
			t.Fatalf("intent_failed detail = %v, want the typed policy refusal", audit.Detail)
		}
	})
}
