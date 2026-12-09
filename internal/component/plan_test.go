package component_test

import (
	"errors"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter/synthetic"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter/zookeeper"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/component"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const (
	syntheticDirectory = "../adapter/synthetic/testdata"
	definitionSchema   = "../../contracts/definitions/definition.schema.json"
	operationHost      = "host-a.example"
	role               = "synthetic-worker"
	instance           = "syn1"
)

func declaration(t *testing.T) definition.Definition {
	t.Helper()

	registry, err := definition.LoadAll(syntheticDirectory, definitionSchema)
	if err != nil {
		t.Fatalf("load the synthetic definition: %v", err)
	}
	found, declared := registry.Lookup(synthetic.Identity())
	if !declared {
		t.Fatalf("the synthetic definition is not loaded at %s", synthetic.Identity())
	}
	return found
}

func selected(t *testing.T) adapter.Adapter {
	t.Helper()

	registry, err := adapter.NewRegistry(synthetic.New(synthetic.Options{Root: "/opt/odh/synthetic"}))
	if err != nil {
		t.Fatalf("register the synthetic adapter: %v", err)
	}
	found, err := registry.Select(synthetic.Identity())
	if err != nil {
		t.Fatalf("select the synthetic adapter: %v", err)
	}
	return found
}

func requireDenial(t *testing.T, err error, code string, reason string) {
	t.Helper()

	var denial *api.Denial
	if !errors.As(err, &denial) {
		t.Fatalf("error %v is not a denial", err)
	}
	if denial.Code != code {
		t.Fatalf("denial = %q, want %q", denial.Code, code)
	}
	if denial.Params["reason"] != reason {
		t.Fatalf("params = %v, want the reason %q", denial.Params, reason)
	}
}

func TestOneComponentOperationBecomesOneStepCarryingTheAdaptersProbe(t *testing.T) {
	plan, err := component.Plan(declaration(t), selected(t), operationHost, role, instance, adapter.OperationObserve)
	if err != nil {
		t.Fatalf("plan the observe operation: %v", err)
	}
	if len(plan.Steps) != 1 || len(plan.Steps[0].Targets) != 1 {
		t.Fatalf("plan = %+v, want one step with one target", plan)
	}
	if plan.Steps[0].Name != string(adapter.OperationObserve) {
		t.Fatalf("step = %q, want the adapter operation", plan.Steps[0].Name)
	}
	target := plan.Steps[0].Targets[0]
	if target.Ref != "synthetic/"+operationHost+"/"+instance {
		t.Fatalf("ref = %q, want the service/host/instance form", target.Ref)
	}
	if target.Probe != effect.ProbeComponentServing || target.DesiredState != effect.StateServing {
		t.Fatalf("target = %+v, want the adapter's own probe and desired state", target)
	}
	if target.EffectClass != effect.EffectSafelyRetransmittable {
		t.Fatalf("effect class = %q, want the adapter's declared class", target.EffectClass)
	}
}

func TestAnUndeclaredRoleIsRefused(t *testing.T) {
	_, err := component.Plan(declaration(t), selected(t), operationHost, "synthetic-coordinator", instance, adapter.OperationInstall)
	requireDenial(t, err, api.CodeInvalidRequest, component.ReasonRoleUndeclared)
}

func TestAnUndeclaredInstanceIsRefused(t *testing.T) {
	_, err := component.Plan(declaration(t), selected(t), operationHost, role, "syn9", adapter.OperationInstall)
	requireDenial(t, err, api.CodeInvalidRequest, component.ReasonInstanceUndeclared)
}

func TestAnOperationTheAdapterDoesNotDeclareIsRefused(t *testing.T) {
	_, err := component.Plan(declaration(t), selected(t), operationHost, role, instance, adapter.Operation("rebalance"))
	requireDenial(t, err, api.CodePreconditionFailed, component.ReasonActionUndeclared)
}

func zookeeperDefinition(t *testing.T) (definition.Definition, rolemanifest.Manifest) {
	t.Helper()

	registry, err := definition.LoadAll("../../contracts/definitions", definitionSchema)
	if err != nil {
		t.Fatalf("load the shipped definitions: %v", err)
	}
	found, declared := registry.Lookup(definition.Identity{ID: "zookeeper", Major: definition.SupportedMajor})
	if !declared {
		t.Fatalf("the shipped definitions carry no zookeeper")
	}
	manifest, err := rolemanifest.Load("../../contracts/roles/starter-set.json", "../../contracts/roles/role-manifest.schema.json")
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	return found, manifest
}

func TestANativeActionDrivesThePrincipalBActuatorUnit(t *testing.T) {
	found, manifest := zookeeperDefinition(t)

	plan, err := component.ActionPlan(found, operationHost, zookeeper.Role, "zk1", "zookeeper-setquota")
	if err != nil {
		t.Fatalf("the declared action was refused: %v", err)
	}
	if len(plan.Steps) != 1 || plan.Steps[0].Name != "zookeeper-setquota" || len(plan.Steps[0].Targets) != 1 {
		t.Fatalf("the action plan = %+v", plan)
	}
	target := plan.Steps[0].Targets[0]
	if target.Ref != "zookeeper-setquota/"+operationHost+"/zk1" || target.Probe != effect.ProbeActuatorResult ||
		target.DesiredState != effect.StateActive || target.EffectClass != effect.EffectObserveFirst {
		t.Fatalf("the action target = %+v", target)
	}

	derived, admitted := privilege.NewDerivation(manifest).Effect(target.Probe, target.DesiredState, "zookeeper-setquota", "zk1", false)
	if !admitted {
		t.Fatal("the privilege derivation refused the action plan")
	}
	if derived.Unit != "odh-zookeeper-actuator-zookeeper-setquota@zk1.service" {
		t.Fatalf("derived unit = %q, want the literal actuator unit", derived.Unit)
	}
	control, ok := privilege.Admit(manifest).ActuatorControl("start", derived.Unit)
	if !ok || control.Principal != privilege.PrincipalB {
		t.Fatalf("the actuator unit admission = %+v, want principal B and nothing else", control)
	}
	if control.Account != "odh-agent" {
		t.Fatalf("the actuator unit is controlled by %q, want the agent account", control.Account)
	}
}

func TestAnActionTheDefinitionDoesNotDeclareIsRefused(t *testing.T) {
	found, _ := zookeeperDefinition(t)

	_, err := component.ActionPlan(found, operationHost, zookeeper.Role, "zk1", "zookeeper-snapshot")
	requireDenial(t, err, api.CodePreconditionFailed, component.ReasonActionUndeclared)
}

func TestAnActionIsRefusedAtAdmissionWhenTheRenderedPortIsNotTheActuatorsLiteral(t *testing.T) {
	selected := zookeeperAdapter(t)
	locator := component.Locator{Cluster: "c1", HostID: "h1", Service: "zookeeper", Role: zookeeper.Role, Instance: "zk1"}

	err := component.RefuseActionPort(locator, selected, map[string]map[string]string{"zk1": {zookeeper.ClientPortKey: "2182"}})
	requireDenial(t, err, api.CodePreconditionFailed, component.ReasonActionPortNotLiteral)
	var denial *api.Denial
	if !errors.As(err, &denial) || denial.Params["port"] != zookeeper.LiteralActionPort || denial.Params["rendered"] != "2182" {
		t.Fatalf("denial = %+v, want the literal port and the rendered value named", denial)
	}

	if err := component.RefuseActionPort(locator, selected, map[string]map[string]string{"zk1": {zookeeper.ClientPortKey: zookeeper.LiteralActionPort}}); err != nil {
		t.Fatalf("the literal port was refused at admission: %v", err)
	}
	if err := component.RefuseActionPort(locator, selected, map[string]map[string]string{}); err != nil {
		t.Fatalf("an instance with no recorded configuration was refused at admission: %v", err)
	}
}

func zookeeperAdapter(t *testing.T) adapter.Adapter {
	t.Helper()

	declaration, _ := zookeeperDefinition(t)
	built, err := zookeeper.New(declaration, zookeeper.Options{PayloadRoot: "/opt/odh"})
	if err != nil {
		t.Fatalf("build the zookeeper adapter: %v", err)
	}
	registry, err := adapter.NewRegistry(built)
	if err != nil {
		t.Fatalf("register the zookeeper adapter: %v", err)
	}
	selected, err := registry.Select(zookeeper.Identity())
	if err != nil {
		t.Fatalf("select the zookeeper adapter: %v", err)
	}
	return selected
}
