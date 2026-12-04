package privilege_test

import (
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

func admittedTexts(t *testing.T, manifest rolemanifest.Manifest, emitted privilege.Emitted) map[string]bool {
	t.Helper()

	admitted := make(map[string]bool)
	for _, list := range emitted.Lists {
		for _, item := range list.Entries {
			if item.Command.Command != entry.SystemctlPath {
				continue
			}
			switch item.Command.Arguments[0] {
			case "start", "stop", "restart":
			default:
				continue
			}
			if item.Command.Arguments[len(item.Command.Arguments)-1] == manifest.Bootstrap.Agent.EnrollmentUnit {
				continue
			}
			admitted[list.Principal+"\x00"+item.Text()] = true
		}
	}
	return admitted
}

func TestAdmissionIsExactlyTheControlEntriesTheGeneratorEmits(t *testing.T) {
	manifest := starterSet(t)
	emitted := emit(t, manifest)
	admission := privilege.Admit(manifest)

	want := admittedTexts(t, manifest, emitted)
	got := make(map[string]bool)
	for _, control := range admission.Controls() {
		got[control.Principal+"\x00"+control.Text()] = true
	}

	for key := range want {
		if !got[key] {
			t.Fatalf("the emitted entry %q is not admitted", strings.ReplaceAll(key, "\x00", " "))
		}
	}
	for key := range got {
		if !want[key] {
			t.Fatalf("the admitted entry %q is not emitted", strings.ReplaceAll(key, "\x00", " "))
		}
	}
}

func TestTheListAnEntryBelongsToComesFromTheManifestAuthority(t *testing.T) {
	admission := privilege.Admit(starterSet(t))

	management, admitted := admission.UnitControl("restart", "odh-manager.service")
	if !admitted {
		t.Fatal("the management unit is not admitted")
	}
	if management.Principal != privilege.PrincipalA || management.Account != "odh-manager" {
		t.Fatalf("management control = %+v, want List A on the odh-manager account", management)
	}

	dataPlane, admitted := admission.UnitControl("start", "odh-namenode-nn1.service")
	if !admitted {
		t.Fatal("the data-plane unit is not admitted")
	}
	if dataPlane.Principal != privilege.PrincipalB || dataPlane.Account != "odh-agent" {
		t.Fatalf("data-plane control = %+v, want List B on the odh-agent account", dataPlane)
	}

	actuator, admitted := admission.ActuatorControl("start", "odh-hdfs-actuator-namenode-transition-to-active@nn1.service")
	if !admitted {
		t.Fatal("the actuator unit is not admitted")
	}
	if actuator.Principal != privilege.PrincipalB || actuator.Account != "odh-agent" {
		t.Fatalf("actuator control = %+v, want List B on the odh-agent account", actuator)
	}
}

func TestAnAdmittedControlCarriesTheEntryTheAgentRuns(t *testing.T) {
	admission := privilege.Admit(starterSet(t))

	control, admitted := admission.UnitControl("restart", "odh-namenode-nn1.service")
	if !admitted {
		t.Fatal("the declared unit is not admitted")
	}
	if control.Text() != "/usr/bin/systemctl restart odh-namenode-nn1.service" {
		t.Fatalf("control text = %q, want the literal entry", control.Text())
	}
	if control.Declared != control.Unit {
		t.Fatalf("control = %+v, want a literal entry that declares its own unit", control)
	}
	if got := strings.Join(control.SudoArgv()[2:], " "); got != control.Text() {
		t.Fatalf("the executed command line %q is not the entry %q", got, control.Text())
	}
}

func TestAVariableCountUnitIsAdmittedOnlyThroughTheDeclaredFamilyWildcard(t *testing.T) {
	admission := privilege.Admit(starterSet(t))

	control, admitted := admission.UnitControl("start", "odh-datanode-dn7.service")
	if !admitted {
		t.Fatal("a variable-count unit is not admitted through its family wildcard")
	}
	if control.Declared != "odh-datanode-*.service" || control.Unit != "odh-datanode-dn7.service" {
		t.Fatalf("control = %+v, want the concrete unit admitted by the declared wildcard", control)
	}
	if control.Text() != "/usr/bin/systemctl start odh-datanode-dn7.service" {
		t.Fatalf("control text = %q, want the concrete command line", control.Text())
	}
	if _, admitted := admission.UnitControl("start", "odh-datanode-.service"); admitted {
		t.Fatal("an empty instance was admitted by the family wildcard")
	}
}

func TestAnUndeclaredUnitIsNotAdmitted(t *testing.T) {
	admission := privilege.Admit(starterSet(t))

	undeclared := []string{
		"odh-hdfs-datanode.service",
		"odh-namenode-nn3.service",
		"odh-hdfs-actuator@nn1.service",
		"odh-unknown-nn1.service",
		"odh-namenode-$(reboot).service",
		"odh-namenode-nn1.service; reboot",
		"/bin/sh",
		"datanode",
		"",
	}
	for _, unit := range undeclared {
		if _, admitted := admission.UnitControl("start", unit); admitted {
			t.Fatalf("the undeclared unit %q was admitted as a unit", unit)
		}
		if _, admitted := admission.ActuatorControl("start", unit); admitted {
			t.Fatalf("the undeclared unit %q was admitted as an actuator unit", unit)
		}
		if admission.Declares(unit) {
			t.Fatalf("the undeclared unit %q is declared", unit)
		}
	}

	declared := []string{"odh-namenode-nn1.service", "odh-datanode-dn7.service", "odh-manager.service", "odh-hdfs-actuator-namenode-transition-to-active@nn2.service"}
	for _, unit := range declared {
		if !admission.Declares(unit) {
			t.Fatalf("the declared unit %q is not admitted for a probe", unit)
		}
	}

	if _, admitted := admission.UnitControl("enable", "odh-namenode-nn1.service"); admitted {
		t.Fatal("a verb the lists do not grant for unit control was admitted")
	}
	if _, admitted := admission.ActuatorControl("restart", "odh-hdfs-actuator-namenode-transition-to-active@nn1.service"); admitted {
		t.Fatal("an actuator unit was admitted for a verb the Agent may not use")
	}
	if _, admitted := admission.UnitControl("start", "odh-hdfs-actuator-namenode-transition-to-active@nn1.service"); admitted {
		t.Fatal("an actuator unit was admitted as a role unit")
	}
}

func TestTheEnrollmentUnitIsNeverAdmittedToAnAgent(t *testing.T) {
	manifest := starterSet(t)
	admission := privilege.Admit(manifest)

	for _, verb := range []string{"start", "stop", "restart"} {
		if control, admitted := admission.UnitControl(verb, manifest.Bootstrap.Agent.EnrollmentUnit); admitted {
			t.Fatalf("the Agent was admitted to %s %s on the %s list", verb, manifest.Bootstrap.Agent.EnrollmentUnit, control.Account)
		}
	}
	if !admission.Declares("odh-agent.service") {
		t.Fatal("the Agent is not admitted to read its own unit")
	}
}
