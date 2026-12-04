package effect_test

import (
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/effect"
)

func TestAnAdmittedUnitCarriesOneFamilyAndOneLiteralInstance(t *testing.T) {
	admitted := []string{
		"odh-hdfs-datanode.service",
		"odh-yarn-nodemanager.service",
		"odh-hive-hms1.service",
		"odh-trino-coordinator.service",
	}
	for _, unit := range admitted {
		if !effect.AdmittedUnit(unit) {
			t.Fatalf("%s = not admitted, want admitted", unit)
		}
		if got := effect.UnitFamily(unit); got == "" {
			t.Fatalf("%s carries no family", unit)
		}
	}

	refused := map[string]string{
		"odh-unknownfamily-datanode.service": "an unknown family",
		"odh-hdfs-$(reboot).service":         "an argv",
		"odh-hdfs-/bin/sh.service":           "a path",
		"odh-hdfs-datanode":                  "no unit suffix",
		"hdfs-datanode.service":              "no product prefix",
		"odh-hdfs-actuator@nn1.service":      "an actuator unit",
		"odh--datanode.service":              "an empty family",
		"odh-hdfs-.service":                  "an empty instance",
		"/usr/bin/systemctl start x":         "a command line",
		"systemctl start odh-hdfs-a.service": "a command line",
		"odh-hdfs-data node.service":         "a space",
	}
	for unit, description := range refused {
		if effect.AdmittedUnit(unit) {
			t.Fatalf("%s (%s) = admitted, want refused", unit, description)
		}
	}
}

func TestAnActuatorUnitIsAdmittedOnlyThroughItsOwnPattern(t *testing.T) {
	if !effect.AdmittedActuatorUnit(effect.ActuatorUnitName("hdfs", "nn1")) {
		t.Fatal("the derived actuator unit is not admitted")
	}
	if effect.AdmittedActuatorUnit(effect.UnitName("hdfs", "datanode")) {
		t.Fatal("a plain unit was admitted as an actuator unit")
	}
	if effect.AdmittedActuatorUnit("odh-hdfs-actuator@;reboot.service") {
		t.Fatal("an argv-like actuator instance was admitted")
	}
}

func TestAnEffectKindIsDerivedFromTheDeclaredProbeAndDesiredState(t *testing.T) {
	cases := []struct {
		probe   string
		desired string
		kind    string
	}{
		{probe: effect.ProbeUnitActive, desired: "running", kind: "unit_start"},
		{probe: effect.ProbeUnitActive, desired: "restarted", kind: "unit_restart"},
		{probe: effect.ProbeUnitActive, desired: "leader", kind: "probe"},
		{probe: effect.ProbeUnitInactive, desired: "stopped", kind: "unit_stop"},
		{probe: effect.ProbeUnitInactive, desired: "running", kind: "probe"},
		{probe: effect.ProbeActuatorResult, desired: "running", kind: "actuator_start"},
		{probe: effect.ProbeActuatorResult, desired: "stopped", kind: "actuator_stop"},
		{probe: effect.ProbeActuatorResult, desired: "leader", kind: "probe"},
		{probe: effect.ProbePatroniLeader, desired: "leader", kind: "patroni_call"},
		{probe: effect.ProbePatroniReplica, desired: "replica", kind: "patroni_call"},
	}
	for _, tc := range cases {
		kind, ok := effect.Kind(tc.probe, tc.desired)
		if !ok {
			t.Fatalf("%s/%s derived no effect kind", tc.probe, tc.desired)
		}
		if got := effect.KindName(kind); got != tc.kind {
			t.Fatalf("%s/%s kind = %s, want %s", tc.probe, tc.desired, got, tc.kind)
		}
	}

	if _, ok := effect.Kind("no_such_probe", "running"); ok {
		t.Fatal("an unknown probe derived an effect kind")
	}
}

func TestSatisfactionComesFromTheProbeAndTheDesiredState(t *testing.T) {
	cases := []struct {
		probe    string
		desired  string
		observed string
		want     bool
	}{
		{probe: effect.ProbeUnitActive, desired: "running", observed: "active", want: true},
		{probe: effect.ProbeUnitActive, desired: "running", observed: "inactive", want: false},
		{probe: effect.ProbeUnitActive, desired: "running", observed: "failed", want: false},
		{probe: effect.ProbeUnitActive, desired: "stopped", observed: "active", want: false},
		{probe: effect.ProbeUnitInactive, desired: "stopped", observed: "inactive", want: true},
		{probe: effect.ProbeUnitInactive, desired: "stopped", observed: "active", want: false},
		{probe: effect.ProbeActuatorResult, desired: "running", observed: "active", want: true},
		{probe: effect.ProbeActuatorResult, desired: "stopped", observed: "inactive", want: true},
		{probe: effect.ProbePatroniLeader, desired: "leader", observed: "leader", want: true},
		{probe: effect.ProbePatroniLeader, desired: "leader", observed: "replica", want: false},
		{probe: effect.ProbePatroniReplica, desired: "replica", observed: "replica", want: true},
		{probe: "no_such_probe", desired: "running", observed: "active", want: false},
	}
	for _, tc := range cases {
		if got := effect.Satisfies(tc.probe, tc.desired, tc.observed); got != tc.want {
			t.Fatalf("Satisfies(%s, %s, %s) = %v, want %v", tc.probe, tc.desired, tc.observed, got, tc.want)
		}
	}
}

func TestALiteralTargetNeverCarriesAnArgument(t *testing.T) {
	literal := []string{"datanode", "nn1", "af-sch1", "rng2", "hms1"}
	for _, token := range literal {
		if !effect.Literal(token) {
			t.Fatalf("%q = not literal, want literal", token)
		}
	}
	refused := []string{"", "-rf", "a b", "a/b", "a;b", "a|b", "$(id)", "`id`", "a&b", "a>b", "*", "a'b", "a\"b", "../etc"}
	for _, token := range refused {
		if effect.Literal(token) {
			t.Fatalf("%q = literal, want refused", token)
		}
	}
}

func TestOnlyAMeasuredStateCanProveTheEffectIsNotInPlace(t *testing.T) {
	if !effect.ObservedNotApplied(effect.ProbeUnitActive, "running", effect.StateInactive) {
		t.Fatal("an inactive unit after a start does not prove the effect is absent")
	}
	if !effect.ObservedNotApplied(effect.ProbeUnitInactive, "stopped", effect.StateActive) {
		t.Fatal("an active unit after a stop does not prove the effect is absent")
	}
	if effect.ObservedNotApplied(effect.ProbeUnitActive, "running", effect.StateActive) {
		t.Fatalf("%s after a start proved the effect absent", effect.StateActive)
	}
	if effect.ObservedNotApplied(effect.ProbeUnitInactive, "stopped", effect.StateInactive) {
		t.Fatalf("%s after a stop proved the effect absent", effect.StateInactive)
	}
	for _, observed := range []string{"", "unknown", "inactive; reboot"} {
		if effect.ObservedNotApplied(effect.ProbeUnitActive, "running", observed) {
			t.Fatalf("%q proved the effect absent", observed)
		}
	}
}

func TestReadingEffectivePrivilegesIsAnEffectThatRunsNoCommand(t *testing.T) {
	if !effect.ProbeKnown(effect.ProbeEffectivePrivileges) {
		t.Fatal("the effective privileges probe is outside the vocabulary")
	}
	kind, ok := effect.Kind(effect.ProbeEffectivePrivileges, "listed")
	if !ok {
		t.Fatal("the effective privileges probe derived no effect")
	}
	if got := effect.KindName(kind); got != "privilege_list" {
		t.Fatalf("kind = %s, want privilege_list", got)
	}
	if verb, runs := effect.SystemctlVerb(kind); runs {
		t.Fatalf("the read carries the systemctl verb %q, want none", verb)
	}
}

func TestTheEffectivePrivilegesReadSatisfiesWhateverItReports(t *testing.T) {
	for _, observed := range []string{effect.StateListed, effect.StateNoEffectivePrivileges, effect.StateListingUnreadable} {
		if !effect.Satisfies(effect.ProbeEffectivePrivileges, "listed", observed) {
			t.Fatalf("%s did not satisfy the read", observed)
		}
		if !effect.ProbeSatisfied(effect.ProbeEffectivePrivileges, observed) {
			t.Fatalf("%s was not a satisfied read", observed)
		}
		if effect.ObservedNotApplied(effect.ProbeEffectivePrivileges, "listed", observed) {
			t.Fatalf("%s proved an effect absent", observed)
		}
	}
	for _, observed := range []string{"", "active", "native_error=abc"} {
		if effect.Satisfies(effect.ProbeEffectivePrivileges, "listed", observed) {
			t.Fatalf("%q satisfied the read", observed)
		}
	}
}

func TestEachProbeCarriesOneVocabularyOfDesiredStates(t *testing.T) {
	cases := []struct {
		probe    string
		desired  string
		observed string
	}{
		{probe: effect.ProbePathPresent, desired: "installed", observed: effect.StatePresent},
		{probe: effect.ProbeAccountPresent, desired: "installed", observed: effect.StatePresent},
		{probe: effect.ProbePackageInstalled, desired: "installed", observed: effect.StatePresent},
		{probe: effect.ProbeAgentEnrolled, desired: "present", observed: effect.StateEnrolled},
	}
	for _, tc := range cases {
		if effect.Satisfies(tc.probe, tc.desired, tc.observed) {
			t.Fatalf("the %s probe accepted the activation-state word %q", tc.probe, tc.desired)
		}
	}

	if !effect.Satisfies(effect.ProbePathPresent, "present", effect.StatePresent) {
		t.Fatal("the path probe refused its own vocabulary")
	}
	if !effect.Satisfies(effect.ProbeAgentEnrolled, "enrolled", effect.StateEnrolled) {
		t.Fatal("the enrolled probe refused its own vocabulary")
	}
}

func TestALiteralAbsolutePathCarriesNoSegmentAWildcardCouldWiden(t *testing.T) {
	admitted := []string{
		"/var/lib/odh-manager/bootstrap",
		"/etc/hadoop/namenode/conf",
		"/var/log/odh-hdfs",
	}
	for _, path := range admitted {
		if !effect.LiteralAbsolutePath(path) {
			t.Fatalf("%s = not a literal absolute path, want admitted", path)
		}
	}

	refused := map[string]string{
		"":                 "an empty path",
		"/":                "the filesystem root",
		"etc/odh-agent":    "no leading separator",
		"/etc/odh/*":       "a wildcard segment",
		"/etc/odh/bundle?": "a wildcard segment",
		"/etc/../etc/odh":  "traversal",
		"/etc//odh":        "an empty segment",
		"/etc/odh agent":   "a space",
	}
	for path, description := range refused {
		if effect.LiteralAbsolutePath(path) {
			t.Fatalf("%s (%s) = admitted, want refused", path, description)
		}
	}
}
