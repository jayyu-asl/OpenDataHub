package seama_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/cli"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

func deploymentManifest(t *testing.T) rolemanifest.Manifest {
	t.Helper()

	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	return manifest
}

func emittedEntries(t *testing.T, emitted privilege.Emitted) map[string]bool {
	t.Helper()

	carried := map[string]bool{}
	for _, list := range emitted.Lists {
		for _, item := range list.Entries {
			carried[item.Text()] = true
		}
	}
	return carried
}

func TestAManagerDispatchedEffectCarriesTheReviewedPrivilegeEntry(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)
		manifest := deploymentManifest(t)
		emitted := deploymentEmitted(t)
		admission := privilege.Admit(manifest)
		carried := emittedEntries(t, emitted)

		plan := map[string]any{"steps": []any{
			map[string]any{"name": "start-namenode", "targets": []any{
				operationTarget("namenode/"+operationHostA+"/nn1", "running", operation.ProbeUnitActive, operation.EffectObserveFirst),
			}},
			map[string]any{"name": "start-datanode", "targets": []any{
				operationTarget("datanode/"+operationHostA+"/dn7", "running", operation.ProbeUnitActive, operation.EffectObserveFirst),
			}},
			map[string]any{"name": "transition-namenode", "targets": []any{
				operationTarget("namenode-transition-to-active/"+operationHostA+"/nn1", "running", operation.ProbeActuatorResult, operation.EffectObserveFirst),
			}},
		}}
		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-derivation", plan))
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit status = %d (%s)", submitted.Status, submitted.Raw)
		}

		claimed := map[string]attempt.Claimed{}
		for range 3 {
			work, err := f.attempts.Claim(context.Background(), attempt.ClaimInput{AgentID: "agent-derivation", Host: operationHostA})
			if err != nil {
				t.Fatalf("claim: %v", err)
			}
			if !work.HasWork {
				t.Fatal("the approved operation carries work that no claim received")
			}
			claimed[work.TargetRef] = work
		}

		wanted := map[string]struct {
			kind     string
			unit     string
			actuator bool
		}{
			"namenode/" + operationHostA + "/nn1":                      {kind: "unit_start", unit: "odh-namenode-nn1.service"},
			"datanode/" + operationHostA + "/dn7":                      {kind: "unit_start", unit: "odh-datanode-dn7.service"},
			"namenode-transition-to-active/" + operationHostA + "/nn1": {kind: "actuator_start", unit: "odh-hdfs-actuator-namenode-transition-to-active@nn1.service", actuator: true},
		}
		for ref, want := range wanted {
			work, dispatched := claimed[ref]
			if !dispatched {
				t.Fatalf("the intent %q was never dispatched", ref)
			}
			if effect.KindName(work.Effect.Kind) != want.kind || work.Effect.Unit != want.unit || work.Effect.Target != "" {
				t.Fatalf("dispatched effect for %q = %+v, want %s on %s", ref, work.Effect, want.kind, want.unit)
			}

			verb, _ := effect.SystemctlVerb(work.Effect.Kind)
			var control privilege.Control
			var admitted bool
			if want.actuator {
				control, admitted = admission.ActuatorControl(verb, work.Effect.Unit)
			} else {
				control, admitted = admission.UnitControl(verb, work.Effect.Unit)
			}
			if !admitted {
				t.Fatalf("the dispatched unit %q is not admitted by the shared privilege views", work.Effect.Unit)
			}
			if control.Unit != work.Effect.Unit {
				t.Fatalf("admitted control = %+v, want the dispatched unit", control)
			}
			reviewed := entry.Systemctl(verb, control.Declared).Text()
			if !carried[reviewed] {
				t.Fatalf("the reviewed entry %q is in no emitted list", reviewed)
			}
			if control.Text() != entry.Systemctl(verb, work.Effect.Unit).Text() {
				t.Fatalf("the executed entry %q is not the reviewed entry for the dispatched unit", control.Text())
			}
		}
	})
}

func TestAnUndeclaredUnitIsRefusedAtPlanTimeAndNeverDispatched(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		undeclared := []struct {
			name     string
			ref      string
			probe    string
			service  string
			instance string
		}{
			{name: "a family instead of a role", ref: "hdfs/" + operationHostA + "/nn1", probe: operation.ProbeUnitActive, service: "hdfs", instance: "nn1"},
			{name: "an instance the role does not declare", ref: "namenode/" + operationHostA + "/nn3", probe: operation.ProbeUnitActive, service: "namenode", instance: "nn3"},
			{name: "an argv-like instance", ref: "namenode/" + operationHostA + "/$(reboot)", probe: operation.ProbeUnitActive, service: "namenode", instance: "$(reboot)"},
			{name: "an undeclared native action", ref: "namenode-transition-to-passive/" + operationHostA + "/nn1", probe: operation.ProbeActuatorResult, service: "namenode-transition-to-passive", instance: "nn1"},
		}

		for _, tc := range undeclared {
			t.Run(tc.name, func(t *testing.T) {
				plan := map[string]any{"steps": []any{
					map[string]any{"name": "start-role", "targets": []any{
						operationTarget(tc.ref, "running", tc.probe, operation.EffectObserveFirst),
					}},
				}}

				refused := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-"+tc.service+"-"+tc.instance, plan))
				requireRefusal(t, refused, http.StatusConflict, api.CodeConflict)
				_, params := refusal(t, refused)
				if params["reason"] != operation.ReasonUnitNotDeclared || params["service"] != tc.service || params["instance"] != tc.instance || params["probe"] != tc.probe {
					t.Fatalf("refusal params = %v, want the undeclared target named", params)
				}

				wide := submit(t, f, token, managerOperationsPath, submitBody("key-wide-"+tc.service+"-"+tc.instance, plan))
				requireRefusal(t, wide, http.StatusConflict, api.CodeConflict)

				if got := count(t, db, "SELECT count(*) FROM operation"); got != 0 {
					t.Fatalf("operations = %d, want none", got)
				}
				if got := count(t, db, "SELECT count(*) FROM operation_step"); got != 0 {
					t.Fatalf("steps = %d, want none", got)
				}
				if got := count(t, db, "SELECT count(*) FROM target_intent"); got != 0 {
					t.Fatalf("target intents = %d, want none", got)
				}
				if rows := auditsWithAction(auditChain(t, db), "operation_submit"); len(rows) != 0 {
					t.Fatalf("operation_submit rows = %v, want none", rows)
				}

				claimed, err := f.attempts.Claim(context.Background(), attempt.ClaimInput{AgentID: "agent-derivation", Host: operationHostA})
				if err != nil {
					t.Fatalf("claim: %v", err)
				}
				if claimed.HasWork {
					t.Fatalf("claim = %+v, want no work for a refused plan", claimed)
				}
				if got := count(t, db, "SELECT count(*) FROM attempt"); got != 0 {
					t.Fatalf("attempts = %d, want none", got)
				}
			})
		}
	})
}

func TestTheCommandLineRefusesAnUndeclaredUnitAtPlanTime(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		body, err := json.Marshal(submitBody("key-cli-undeclared", map[string]any{"steps": []any{
			map[string]any{"name": "start-role", "targets": []any{
				operationTarget("namenode/"+operationHostA+"/nn3", "running", operation.ProbeUnitActive, operation.EffectObserveFirst),
			}},
		}}))
		if err != nil {
			t.Fatalf("encode the plan: %v", err)
		}

		out := &bytes.Buffer{}
		errOut := &bytes.Buffer{}
		err = cli.Execute([]string{
			"submitClusterOperation",
			"--cluster", clusterA,
			"--body", string(body),
			"--server", f.server.URL,
			"--token", token,
			"--json",
		}, out, errOut)
		if err == nil {
			t.Fatalf("submitClusterOperation accepted an undeclared unit: %s", out.String())
		}
		if !strings.Contains(out.String(), api.CodeConflict) || !strings.Contains(out.String(), operation.ReasonUnitNotDeclared) {
			t.Fatalf("refusal output = %s", out.String())
		}
		if got := count(t, db, "SELECT count(*) FROM operation"); got != 0 {
			t.Fatalf("operations = %d, want none", got)
		}
	})
}
