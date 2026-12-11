package seama_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/cli"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilegepreflight"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
	"net/http/httptest"
)

const preflightAgentID = "agent-preflight"

func newPreflightFixture(t *testing.T, db *store.DB) *fixture {
	t.Helper()

	service, err := auth.New(auth.Options{
		DB:              db,
		SessionIdle:     30 * time.Second,
		SessionAbsolute: 2 * time.Minute,
		BootstrapTTL:    time.Minute,
		CookieSecure:    false,
		Epoch:           holdingEpoch{},
	})
	if err != nil {
		t.Fatalf("build the auth service: %v", err)
	}
	inventoryService, err := inventory.New(inventory.Options{DB: db, Epoch: holdingEpoch{}})
	if err != nil {
		t.Fatalf("build the inventory service: %v", err)
	}
	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	preflight, err := privilegepreflight.New(privilegepreflight.Options{DB: db, Manifest: manifest, Epoch: holdingEpoch{}})
	if err != nil {
		t.Fatalf("build the privilege preflight service: %v", err)
	}
	attempts, err := attempt.New(attempt.Options{DB: db, Epoch: holdingEpoch{}, Derivation: privilege.NewDerivation(manifest), Privileges: preflight})
	if err != nil {
		t.Fatalf("build the attempt engine: %v", err)
	}
	operations, err := operation.New(operation.Options{DB: db, Epoch: holdingEpoch{}, Attempts: attempts, Derivation: privilege.NewDerivation(manifest), Privileges: preflight})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}

	registry := app.Registry(app.Dependencies{
		Store:     db,
		Auth:      service,
		Inventory: inventoryService,
		Operation: operations,
		Preflight: preflight,
	})
	server := httptest.NewServer(registry.Handler(service))
	t.Cleanup(server.Close)

	return &fixture{db: db, service: service, server: server, client: newClient(t), guest: newClient(t), attempts: attempts}
}

func hostPreflightPath(cluster, hostID string) string {
	return hostsPath(cluster) + "/" + hostID + "/privilege-preflight"
}

func preflightPlan(host string) map[string]any {
	return map[string]any{
		"steps": []any{
			map[string]any{
				"name": "read-effective-privileges",
				"targets": []any{
					operationTarget(operation.PreflightService+"/"+host+"/"+operation.PreflightInstance, operation.PreflightDesiredState, operation.ProbeEffectivePrivileges, operation.EffectObserveFirst),
				},
			},
		},
	}
}

func rolePlan(targets ...map[string]any) map[string]any {
	return map[string]any{"steps": []any{map[string]any{"name": "start", "targets": targets}}}
}

func grantedAgentsList(t *testing.T) []string {
	t.Helper()

	emitted := deploymentEmitted(t)
	list, declared := emitted.List(rolemanifest.Agent)
	if !declared {
		t.Fatal("the emitted lists carry no agent's list")
	}
	granted := make([]string, 0, len(list.Entries))
	for _, item := range list.Entries {
		granted = append(granted, item.Text())
	}
	return granted
}

func withoutText(granted []string, text string) []string {
	kept := make([]string, 0, len(granted))
	for _, item := range granted {
		if item == text {
			continue
		}
		kept = append(kept, item)
	}
	return kept
}

func recordEffectivePrivileges(t *testing.T, f *fixture, db *store.DB, token string, host string, state string, granted []string) {
	t.Helper()

	submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("preflight-"+state, preflightPlan(host)))
	if submitted.Status != http.StatusCreated {
		t.Fatalf("submit the effective privileges read = %d (%s)", submitted.Status, submitted.Raw)
	}

	ctx := context.Background()
	claimed, err := f.attempts.Claim(ctx, attempt.ClaimInput{AgentID: preflightAgentID, Host: host})
	if err != nil {
		t.Fatalf("claim the effective privileges read: %v", err)
	}
	if !claimed.HasWork {
		t.Fatal("the effective privileges read was not claimed")
	}
	if claimed.Effect.Kind != effect.KindPrivilegeList || claimed.Effect.Unit != "" {
		t.Fatalf("the claimed effect = %+v, want a read that names no unit", claimed.Effect)
	}
	decision, err := f.attempts.Result(ctx, attempt.ResultInput{
		AgentID:             preflightAgentID,
		AttemptID:           claimed.AttemptID,
		Fence:               claimed.Fence,
		Outcome:             effect.OutcomeObserved,
		Probe:               effect.ProbeEffectivePrivileges,
		ObservedState:       state,
		EffectivePrivileges: granted,
	})
	if err != nil {
		t.Fatalf("record the effective privileges read: %v", err)
	}
	if !decision.Accepted || decision.Reason != operation.StateCompleted {
		t.Fatalf("the read recorded %+v, want a completed observation", decision)
	}
}

func missingEntries(t *testing.T, report map[string]any) []map[string]any {
	t.Helper()

	list, ok := report["missing"].([]any)
	if !ok {
		t.Fatalf("missing = %v, want a list", report["missing"])
	}
	gaps := make([]map[string]any, 0, len(list))
	for _, item := range list {
		gaps = append(gaps, object(t, item))
	}
	return gaps
}

func TestEveryMissingLineIsReportedBeforeTheFirstOperation(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newPreflightFixture(t, db)
		token := operatorToken(t, f)
		seedHostWithIntendedRoles(t, f, token, hostA, fingerprintA,
			intendedRole("namenode", "nn1"),
			intendedRole("datanode", "dn7"),
		)
		hostID := hostIDOf(t, f, token)

		unread := read(t, f, token, hostPreflightPath(clusterA, hostID))
		requireRefusal(t, unread, http.StatusNotFound, api.CodeNotFound)

		first := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("first-role-operation", rolePlan(
			operationTarget("namenode/"+hostA+"/nn1", "running", operation.ProbeUnitActive, operation.EffectObserveFirst),
		)))
		requireRefusal(t, first, http.StatusPreconditionFailed, api.CodePreconditionFailed)
		if _, params := refusal(t, first); params["reason"] != privilegepreflight.ReasonPreflightRequired || params["host"] != hostA {
			t.Fatalf("the refusal names %v, want the host that was never read", params)
		}
		if n := count(t, db, "SELECT count(*) FROM operation"); n != 0 {
			t.Fatalf("operations = %d, want none before the effective privileges are read", n)
		}

		granted := withoutText(grantedAgentsList(t), "/usr/bin/systemctl restart odh-namenode-nn1.service")
		recordEffectivePrivileges(t, f, db, token, hostA, effect.StateListed, granted)

		report := read(t, f, token, hostPreflightPath(clusterA, hostID))
		if report.Status != http.StatusOK {
			t.Fatalf("read the report = %d (%s)", report.Status, report.Raw)
		}
		if field(t, report, "state") != effect.StateListed || field(t, report, "account") != "odh-agent" {
			t.Fatalf("report = %s", report.Raw)
		}

		gaps := missingEntries(t, report.Body)
		if len(gaps) != 1 {
			t.Fatalf("missing entries = %v, want the single removed line", gaps)
		}
		gap := gaps[0]
		if gap["role"] != "namenode" || gap["instance"] != "nn1" || gap["reason"] != privilegepreflight.ReasonNoListEntry {
			t.Fatalf("the reported gap = %v", gap)
		}
		if gap["entry"] != "/usr/bin/systemctl restart odh-namenode-nn1.service" || gap["account"] != "odh-agent" {
			t.Fatalf("the reported gap names %v, want the exact line to add and the list it belongs to", gap)
		}

		placements := items(t, report.Body["placements"])
		if len(placements) != 1 || object(t, placements[0])["role"] != "datanode" {
			t.Fatalf("placements = %v, want the role instance that is covered", placements)
		}

		recorded := auditsWithAction(auditChain(t, db), "privilege_preflight_record")
		if len(recorded) != 1 || recorded[0].ObjectID != hostID {
			t.Fatalf("audit rows recording the report = %+v", recorded)
		}
	})
}

func TestAMissingEntryBlocksOnlyTheAffectedRole(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newPreflightFixture(t, db)
		token := operatorToken(t, f)
		seedHostWithIntendedRoles(t, f, token, hostA, fingerprintA,
			intendedRole("namenode", "nn1"),
			intendedRole("datanode", "dn7"),
		)

		granted := withoutText(grantedAgentsList(t), "/usr/bin/systemctl restart odh-namenode-nn1.service")
		recordEffectivePrivileges(t, f, db, token, hostA, effect.StateListed, granted)

		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("two-roles", rolePlan(
			operationTarget("namenode/"+hostA+"/nn1", "running", operation.ProbeUnitActive, operation.EffectObserveFirst),
			operationTarget("datanode/"+hostA+"/dn7", "running", operation.ProbeUnitActive, operation.EffectObserveFirst),
		)))
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit = %d (%s)", submitted.Status, submitted.Raw)
		}
		operationID := field(t, submitted, "operation_id")

		detail := read(t, f, token, clusterOperationPath(clusterA, operationID))
		if detail.Status != http.StatusOK {
			t.Fatalf("read the operation = %d (%s)", detail.Status, detail.Raw)
		}
		intents := items(t, object(t, items(t, detail.Body["steps"])[0])["intents"])
		if len(intents) != 2 {
			t.Fatalf("intents = %v, want both role instances", intents)
		}
		covered := object(t, intents[0])
		refused := object(t, intents[1])
		if covered["ref"] != "datanode/"+hostA+"/dn7" || refused["ref"] != "namenode/"+hostA+"/nn1" {
			t.Fatalf("intents are ordered %v then %v", covered["ref"], refused["ref"])
		}
		if covered["state"] != operation.StateNotRun || covered["preflight_refusal"] != "" {
			t.Fatalf("the covered role instance = %v, want an open intent", covered)
		}
		if refused["state"] != operation.StateFailed || refused["preflight_refusal"] != privilegepreflight.ReasonNoListEntry {
			t.Fatalf("the role instance with a missing entry = %v, want it refused", refused)
		}

		ctx := context.Background()
		claimed, err := f.attempts.Claim(ctx, attempt.ClaimInput{AgentID: preflightAgentID, Host: hostA})
		if err != nil {
			t.Fatalf("claim: %v", err)
		}
		if !claimed.HasWork || claimed.TargetRef != "datanode/"+hostA+"/dn7" {
			t.Fatalf("the claim received %+v, want only the covered role instance", claimed)
		}
		if _, err := f.attempts.Result(ctx, attempt.ResultInput{
			AgentID:       preflightAgentID,
			AttemptID:     claimed.AttemptID,
			Fence:         claimed.Fence,
			Outcome:       effect.OutcomeObserved,
			Probe:         operation.ProbeUnitActive,
			ObservedState: effect.StateActive,
		}); err != nil {
			t.Fatalf("record the covered role instance: %v", err)
		}

		again, err := f.attempts.Claim(ctx, attempt.ClaimInput{AgentID: preflightAgentID, Host: hostA})
		if err != nil {
			t.Fatalf("claim again: %v", err)
		}
		if again.HasWork {
			t.Fatalf("the refused role instance was claimed as %+v", again)
		}

		refusals := auditsWithAction(auditChain(t, db), "intent_refused")
		if len(refusals) != 1 {
			t.Fatalf("audit rows refusing an intent = %+v", refusals)
		}
		if refusals[0].Detail["reason"] != privilegepreflight.ReasonNoListEntry || refusals[0].Detail["entry"] != "/usr/bin/systemctl restart odh-namenode-nn1.service" {
			t.Fatalf("the refusal row = %s", detailText(t, refusals[0]))
		}
	})
}

func TestAPlacementOnAnotherPrincipalsListIsReportedAsUnread(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newPreflightFixture(t, db)
		token := operatorToken(t, f)
		seedHostWithIntendedRoles(t, f, token, hostA, fingerprintA, intendedRole("manager", ""))
		hostID := hostIDOf(t, f, token)

		recordEffectivePrivileges(t, f, db, token, hostA, effect.StateListed, grantedAgentsList(t))

		report := read(t, f, token, hostPreflightPath(clusterA, hostID))
		if report.Status != http.StatusOK {
			t.Fatalf("read the report = %d (%s)", report.Status, report.Raw)
		}
		gaps := missingEntries(t, report.Body)
		if len(gaps) != 3 {
			t.Fatalf("missing entries = %v, want every entry of the list the Agent cannot read", gaps)
		}
		for _, gap := range gaps {
			if gap["reason"] != privilegepreflight.ReasonManagerNotRead || gap["account"] != "odh-manager" {
				t.Fatalf("the reported gap = %v", gap)
			}
		}
	})
}

func TestAPrincipalWithoutEffectivePrivilegesReportsEveryEntryMissing(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newPreflightFixture(t, db)
		token := operatorToken(t, f)
		seedHostWithIntendedRoles(t, f, token, hostA, fingerprintA, intendedRole("namenode", "nn1"))
		hostID := hostIDOf(t, f, token)

		recordEffectivePrivileges(t, f, db, token, hostA, effect.StateNoEffectivePrivileges, nil)

		report := read(t, f, token, hostPreflightPath(clusterA, hostID))
		if report.Status != http.StatusOK || field(t, report, "state") != effect.StateNoEffectivePrivileges {
			t.Fatalf("read the report = %d (%s)", report.Status, report.Raw)
		}
		gaps := missingEntries(t, report.Body)
		if len(gaps) != 13 {
			t.Fatalf("missing entries = %v, want every required entry", gaps)
		}
		for _, gap := range gaps {
			if gap["reason"] != privilegepreflight.ReasonNoEffectivePrivileges || gap["entry"] == "" {
				t.Fatalf("the reported gap = %v", gap)
			}
		}
	})
}

func TestTheReportIsReadableThroughTheCommandLine(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newPreflightFixture(t, db)
		token := operatorToken(t, f)
		seedHostWithIntendedRoles(t, f, token, hostA, fingerprintA, intendedRole("namenode", "nn1"))
		hostID := hostIDOf(t, f, token)

		granted := withoutText(grantedAgentsList(t), "/usr/bin/systemctl start odh-namenode-nn1.service")
		recordEffectivePrivileges(t, f, db, token, hostA, effect.StateListed, granted)

		out := &bytes.Buffer{}
		errOut := &bytes.Buffer{}
		if err := cli.Execute([]string{
			"getClusterHostPrivilegePreflight",
			"--cluster", clusterA,
			"--host", hostID,
			"--server", f.server.URL,
			"--token", token,
			"--json",
		}, out, errOut); err != nil {
			t.Fatalf("getClusterHostPrivilegePreflight: %v (%s)", err, errOut.String())
		}

		var report struct {
			State   string `json:"state"`
			Account string `json:"account"`
			Missing []struct {
				Role   string `json:"role"`
				Entry  string `json:"entry"`
				Reason string `json:"reason"`
			} `json:"missing"`
		}
		if err := json.Unmarshal(out.Bytes(), &report); err != nil {
			t.Fatalf("the command line output %q is not JSON: %v", out.String(), err)
		}
		if report.State != effect.StateListed || report.Account != "odh-agent" {
			t.Fatalf("the command line read %s", out.String())
		}
		if len(report.Missing) != 1 || report.Missing[0].Entry != "/usr/bin/systemctl start odh-namenode-nn1.service" {
			t.Fatalf("the command line read %s", out.String())
		}
	})
}

func hostIDOf(t *testing.T, f *fixture, token string) string {
	t.Helper()

	listed := read(t, f, token, hostsPath(clusterA))
	if listed.Status != http.StatusOK {
		t.Fatalf("list hosts = %d (%s)", listed.Status, listed.Raw)
	}
	hosts := items(t, listed.Body["hosts"])
	if len(hosts) != 1 {
		t.Fatalf("hosts = %v, want the single seeded host", hosts)
	}
	return field(t, apiResponse{Body: object(t, hosts[0]), Raw: listed.Raw}, "host_id")
}
