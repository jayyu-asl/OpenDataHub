package seamb_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const dispatchedRoleTarget = "namenode/" + hostName + "/nn1"

func repositoryPath(t *testing.T, parts ...string) string {
	t.Helper()
	return filepath.Join(append([]string{repositoryRoot(t)}, parts...)...)
}

func dispatchedUnit(t *testing.T, db *store.DB, operationID string) string {
	t.Helper()

	var detail sql.NullString
	query := db.Rebind("SELECT detail FROM management_audit WHERE action = 'attempt_issue' AND detail LIKE ?")
	if err := db.SQL().QueryRowContext(context.Background(), query, "%"+operationID+"%").Scan(&detail); err != nil {
		t.Fatalf("read the attempt_issue audit row: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(detail.String), &fields); err != nil {
		t.Fatalf("decode the attempt_issue detail: %v", err)
	}
	unit, _ := fields["unit"].(string)
	return unit
}

func recordedOutcome(t *testing.T, db *store.DB, operationID string) (string, string, []string) {
	t.Helper()

	var kind, observed sql.NullString
	var detail sql.NullString
	query := db.Rebind(`SELECT a.refusal_kind, o.observed_state, d.detail
FROM attempt a
JOIN target_intent t ON t.intent_id = a.intent_id
JOIN operation_step s ON s.step_id = t.step_id
LEFT JOIN observation o ON o.attempt_id = a.attempt_id
LEFT JOIN management_audit d ON d.action = 'intent_failed' AND d.object_id = t.intent_id
WHERE s.operation_id = ?`)
	if err := db.SQL().QueryRowContext(context.Background(), query, operationID).Scan(&kind, &observed, &detail); err != nil {
		t.Fatalf("read the recorded outcome: %v", err)
	}
	privileges := []string{}
	if detail.Valid {
		var fields map[string]any
		if err := json.Unmarshal([]byte(detail.String), &fields); err != nil {
			t.Fatalf("decode the intent_failed detail: %v", err)
		}
		if listed, ok := fields["missing_privileges"].([]any); ok {
			for _, item := range listed {
				text, _ := item.(string)
				privileges = append(privileges, text)
			}
		}
	}
	return kind.String, observed.String, privileges
}

func TestAManagerDispatchedRoleEffectReachesTheAgentAsTheReviewedPrivilegeEntry(t *testing.T) {
	controllerBinary := build(t, "controller")
	agentBinary := build(t, "agent")

	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		f := newFixture(t, database.DSN)
		manager := start(t, controllerBinary, []string{"--config", f.config(t)}, []string{"ODH_KEYSTORE_PASSPHRASE=" + passphrase})
		waitForChannel(t, manager, f.agentAddress)

		db := openDatabase(t, database.DSN)
		ready := provision(t, db, f)
		agent := start(t, agentBinary, []string{"run", "--config", ready.agentConfig}, nil)
		t.Cleanup(func() {
			if t.Failed() {
				t.Logf("agent log:\n%s", agent.output())
				t.Logf("manager log:\n%s", manager.output())
			}
		})
		state := agentState(t, ready.agentDir)
		waitForEnrollment(t, db, ready.host.HostID, state.AgentID)

		manifest, err := rolemanifest.Load(
			repositoryPath(t, "contracts", "roles", "starter-set.json"),
			repositoryPath(t, "contracts", "roles", "role-manifest.schema.json"),
		)
		if err != nil {
			t.Fatalf("load the role manifest: %v", err)
		}
		admission := privilege.Admit(manifest)

		submitted := ready.submit(t, "seam-b-dispatch", dispatchedRoleTarget, "unit_active")
		waitFor(t, "the dispatched intent to reach a result", func() bool {
			return unfinishedIntents(t, db, submitted.ID) == 0
		})

		unit := dispatchedUnit(t, db, submitted.ID)
		if unit != "odh-namenode-nn1.service" {
			t.Fatalf("dispatched unit = %q, want the unit the manifest declares", unit)
		}
		control, admitted := admission.UnitControl("start", unit)
		if !admitted {
			t.Fatalf("the dispatched unit %q is not admitted by the Agent's admission", unit)
		}
		reviewed := entry.Systemctl("start", control.Declared).Text()
		if control.Text() != entry.Systemctl("start", unit).Text() {
			t.Fatalf("the executed entry %q is not the reviewed entry for %q", control.Text(), unit)
		}

		kind, observed, privileges := recordedOutcome(t, db, submitted.ID)
		if observed == "refused_target" {
			t.Fatalf("the Agent refused the dispatched unit %q it declares (refusal %q)", unit, kind)
		}
		if kind == "policy_refused" {
			if len(privileges) != 1 || privileges[0] != reviewed {
				t.Fatalf("missing privileges = %v, want the reviewed entry %q", privileges, reviewed)
			}
		}
		if agent.exited() {
			t.Fatalf("the agent stopped: %v\n%s", agent.result(), agent.output())
		}
	})
}
