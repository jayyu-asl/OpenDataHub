package privilege_test

import (
	"testing"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

func TestTheManagerDerivesTheUnitOfADispatchedIntentFromTheManifest(t *testing.T) {
	derivation := privilege.NewDerivation(starterSet(t))

	cases := []struct {
		name      string
		probe     string
		desired   string
		service   string
		instance  string
		probeOnly bool
		kind      agentv1.EffectKind
		unit      string
		target    string
	}{
		{name: "a fixed role instance is started", probe: effect.ProbeUnitActive, desired: "running", service: "namenode", instance: "nn1", kind: effect.KindUnitStart, unit: "odh-namenode-nn1.service"},
		{name: "a fixed role instance is stopped", probe: effect.ProbeUnitInactive, desired: "stopped", service: "namenode", instance: "nn2", kind: effect.KindUnitStop, unit: "odh-namenode-nn2.service"},
		{name: "a fixed role instance is restarted", probe: effect.ProbeUnitActive, desired: "restarted", service: "hive-metastore", instance: "hms1", kind: effect.KindUnitRestart, unit: "odh-hive-metastore-hms1.service"},
		{name: "a variable-count role instance", probe: effect.ProbeUnitActive, desired: "running", service: "datanode", instance: "dn7", kind: effect.KindUnitStart, unit: "odh-datanode-dn7.service"},
		{name: "a foundation role instance", probe: effect.ProbeUnitActive, desired: "running", service: "zookeeper-voter", instance: "zk3", kind: effect.KindUnitStart, unit: "odh-zookeeper-voter-zk3.service"},
		{name: "an unmatched desired state only probes", probe: effect.ProbeUnitActive, desired: "leader", service: "namenode", instance: "nn1", kind: effect.KindProbe, unit: "odh-namenode-nn1.service"},
		{name: "an observe-first retry only probes", probe: effect.ProbeUnitActive, desired: "running", service: "namenode", instance: "nn1", probeOnly: true, kind: effect.KindProbe, unit: "odh-namenode-nn1.service"},
		{name: "a native action is started", probe: effect.ProbeActuatorResult, desired: "running", service: "namenode-transition-to-active", instance: "nn1", kind: effect.KindActuatorStart, unit: "odh-hdfs-actuator-namenode-transition-to-active@nn1.service"},
		{name: "a native action is stopped", probe: effect.ProbeActuatorResult, desired: "stopped", service: "namenode-safemode-enter", instance: "nn2", kind: effect.KindActuatorStop, unit: "odh-hdfs-actuator-namenode-safemode-enter@nn2.service"},
		{name: "a native action is only probed", probe: effect.ProbeActuatorResult, desired: "running", service: "namenode-save-namespace", instance: "nn1", probeOnly: true, kind: effect.KindProbe, unit: "odh-hdfs-actuator-namenode-save-namespace@nn1.service"},
		{name: "a Patroni call names no unit", probe: effect.ProbePatroniLeader, desired: "leader", service: "postgres", instance: "patroni", kind: effect.KindPatroniCall, target: effect.PatroniTarget},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			derived, declared := derivation.Effect(tc.probe, tc.desired, tc.service, tc.instance, tc.probeOnly)
			if !declared {
				t.Fatalf("the intent %s/%s was not derived", tc.service, tc.instance)
			}
			if derived.Kind != tc.kind || derived.Unit != tc.unit || derived.Target != tc.target {
				t.Fatalf("derived = %+v, want kind %v, unit %q and target %q", derived, tc.kind, tc.unit, tc.target)
			}
		})
	}
}

func TestAnIntentNamingAnUndeclaredUnitIsNotDerived(t *testing.T) {
	derivation := privilege.NewDerivation(starterSet(t))

	cases := []struct {
		name     string
		probe    string
		desired  string
		service  string
		instance string
	}{
		{name: "a family instead of a role", probe: effect.ProbeUnitActive, desired: "running", service: "hdfs", instance: "nn1"},
		{name: "an undeclared role", probe: effect.ProbeUnitActive, desired: "running", service: "unknown", instance: "nn1"},
		{name: "an instance the role does not declare", probe: effect.ProbeUnitActive, desired: "running", service: "namenode", instance: "nn3"},
		{name: "an instance outside the vocabulary", probe: effect.ProbeUnitActive, desired: "running", service: "namenode", instance: "dn7"},
		{name: "an argv-like instance", probe: effect.ProbeUnitActive, desired: "running", service: "namenode", instance: "$(reboot)"},
		{name: "a role named for an actuator", probe: effect.ProbeActuatorResult, desired: "running", service: "namenode", instance: "nn1"},
		{name: "an undeclared native action", probe: effect.ProbeActuatorResult, desired: "running", service: "namenode-transition-to-passive", instance: "nn1"},
		{name: "an instance the native action does not declare", probe: effect.ProbeActuatorResult, desired: "running", service: "namenode-transition-to-active", instance: "nn3"},
		{name: "an unknown probe", probe: "systemd_active", desired: "running", service: "namenode", instance: "nn1"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if derived, declared := derivation.Effect(tc.probe, tc.desired, tc.service, tc.instance, false); declared {
				t.Fatalf("the intent %s/%s derived %+v", tc.service, tc.instance, derived)
			}
		})
	}
}

func TestEveryDerivedUnitIsOneTheAgentAdmitsFromTheEmittedLists(t *testing.T) {
	manifest := starterSet(t)
	derivation := privilege.NewDerivation(manifest)
	emitted := emit(t, manifest)
	admission := privilege.Admit(manifest)

	for _, declared := range manifest.RoleInstances() {
		for _, verb := range []struct {
			probe   string
			desired string
		}{
			{probe: effect.ProbeUnitActive, desired: "running"},
			{probe: effect.ProbeUnitActive, desired: "restarted"},
			{probe: effect.ProbeUnitInactive, desired: "stopped"},
		} {
			derived, ok := derivation.Effect(verb.probe, verb.desired, declared.Role, declared.Instance, false)
			if !ok {
				t.Fatalf("the declared role instance %s/%s was not derived", declared.Role, declared.Instance)
			}
			if derived.Unit != declared.Unit {
				t.Fatalf("derived unit = %q, want the declared %q", derived.Unit, declared.Unit)
			}
			if !admission.Declares(derived.Unit) {
				t.Fatalf("the derived unit %q is not admitted", derived.Unit)
			}
			verb, _ := effect.SystemctlVerb(derived.Kind)
			control, admitted := admission.UnitControl(verb, derived.Unit)
			if !admitted {
				t.Fatalf("the derived unit %q is not admitted for control", derived.Unit)
			}
			if !listsCarry(emitted, control.Text()) {
				t.Fatalf("the entry %q is in no emitted list", control.Text())
			}
		}
	}

	for _, action := range manifest.NativeActions {
		for _, instance := range action.Instances {
			derived, ok := derivation.Effect(effect.ProbeActuatorResult, "running", action.ID, instance, false)
			if !ok {
				t.Fatalf("the declared native action %s/%s was not derived", action.ID, instance)
			}
			if derived.Unit != action.ActuatorUnitName(instance) {
				t.Fatalf("derived unit = %q, want the declared %q", derived.Unit, action.ActuatorUnitName(instance))
			}
			control, admitted := admission.ActuatorControl("start", derived.Unit)
			if !admitted {
				t.Fatalf("the derived actuator unit %q is not admitted", derived.Unit)
			}
			if !listsCarry(emitted, control.Text()) {
				t.Fatalf("the entry %q is in no emitted list", control.Text())
			}
		}
	}

	for _, variable := range manifest.VariableCountRoles() {
		derived, ok := derivation.Effect(effect.ProbeUnitActive, "running", variable.Role, "dn7", false)
		if !ok {
			t.Fatalf("the variable-count role %s was not derived", variable.Role)
		}
		control, admitted := admission.UnitControl("start", derived.Unit)
		if !admitted {
			t.Fatalf("the derived unit %q is not admitted", derived.Unit)
		}
		if control.Declared != variable.UnitPattern {
			t.Fatalf("control = %+v, want the declared pattern %q", control, variable.UnitPattern)
		}
		if !listsCarry(emitted, "/usr/bin/systemctl start "+variable.UnitPattern) {
			t.Fatalf("the wildcard entry for %q is in no emitted list", variable.UnitPattern)
		}
	}
}

func TestTheDerivationOfAnEmptyManifestNamesNoUnit(t *testing.T) {
	derivation := privilege.NewDerivation(rolemanifest.Manifest{})

	if derived, declared := derivation.Effect(effect.ProbeUnitActive, "running", "namenode", "nn1", false); declared {
		t.Fatalf("an empty manifest derived %+v", derived)
	}
}

func listsCarry(emitted privilege.Emitted, text string) bool {
	for _, list := range emitted.Lists {
		for _, item := range list.Entries {
			if item.Text() == text {
				return true
			}
		}
	}
	return false
}
