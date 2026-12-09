package privilegepreflight_test

import (
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/coverage"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilegepreflight"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const (
	manifestPath = "../../contracts/roles/starter-set.json"
	schemaPath   = "../../contracts/roles/role-manifest.schema.json"
)

func starterSet(t *testing.T) rolemanifest.Manifest {
	t.Helper()

	manifest, err := rolemanifest.Load(manifestPath, schemaPath)
	if err != nil {
		t.Fatalf("load the declared starter set: %v", err)
	}
	return manifest
}

func intended(role, instance string) coverage.Intended {
	return coverage.Intended{Role: role, Instance: instance, Hosts: []string{"node-a.example.test"}}
}

var namenodeNn1Lines = []string{
	"/usr/bin/systemctl start odh-namenode-nn1.service",
	"/usr/bin/systemctl stop odh-namenode-nn1.service",
	"/usr/bin/systemctl restart odh-namenode-nn1.service",
	"/usr/bin/systemctl start odh-hdfs-actuator-namenode-transition-to-active@nn1.service",
	"/usr/bin/systemctl stop odh-hdfs-actuator-namenode-transition-to-active@nn1.service",
	"/usr/bin/systemctl start odh-hdfs-actuator-namenode-safemode-enter@nn1.service",
	"/usr/bin/systemctl stop odh-hdfs-actuator-namenode-safemode-enter@nn1.service",
	"/usr/bin/systemctl start odh-hdfs-actuator-namenode-safemode-leave@nn1.service",
	"/usr/bin/systemctl stop odh-hdfs-actuator-namenode-safemode-leave@nn1.service",
	"/usr/bin/systemctl start odh-hdfs-actuator-namenode-save-namespace@nn1.service",
	"/usr/bin/systemctl stop odh-hdfs-actuator-namenode-save-namespace@nn1.service",
	"/usr/bin/systemctl start odh-hdfs-actuator-namenode-refresh-nodes@nn1.service",
	"/usr/bin/systemctl stop odh-hdfs-actuator-namenode-refresh-nodes@nn1.service",
}

func withoutLine(lines []string, text string) []string {
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if line == text {
			continue
		}
		kept = append(kept, line)
	}
	return kept
}

func TestTheRequiredSetComesFromTheCoverageOfTheIntendedRoles(t *testing.T) {
	manifest := starterSet(t)
	granted := append([]string{
		"/usr/bin/systemctl start odh-datanode-*.service",
		"/usr/bin/systemctl stop odh-datanode-*.service",
		"/usr/bin/systemctl restart odh-datanode-*.service",
	}, namenodeNn1Lines...)

	placements, gaps := privilegepreflight.Compare(manifest, []coverage.Intended{
		intended("namenode", "nn1"),
		intended("datanode", "dn7"),
	}, privilegepreflight.Read{State: effect.StateListed, Granted: granted})

	if len(gaps) != 0 {
		t.Fatalf("gaps = %+v, want none", gaps)
	}
	if len(placements) != 2 {
		t.Fatalf("placements = %+v, want both intended role instances", placements)
	}
	if placements[1].Unit != "odh-datanode-dn7.service" || placements[0].Unit != "odh-namenode-nn1.service" {
		t.Fatalf("placements = %+v", placements)
	}
}

func TestEveryMissingLineNamesTheEntryAndTheListItBelongsTo(t *testing.T) {
	manifest := starterSet(t)
	granted := withoutLine(namenodeNn1Lines, "/usr/bin/systemctl restart odh-namenode-nn1.service")

	_, gaps := privilegepreflight.Compare(manifest, []coverage.Intended{intended("namenode", "nn1")},
		privilegepreflight.Read{State: effect.StateListed, Granted: granted})

	if len(gaps) != 1 {
		t.Fatalf("gaps = %+v, want the single missing line", gaps)
	}
	gap := gaps[0]
	if gap.Entry != "/usr/bin/systemctl restart odh-namenode-nn1.service" || gap.Account != "odh-agent" || gap.Reason != privilegepreflight.ReasonNoListEntry {
		t.Fatalf("gap = %+v", gap)
	}
	if gap.Role != "namenode" || gap.Instance != "nn1" || gap.Unit != "odh-namenode-nn1.service" {
		t.Fatalf("gap = %+v", gap)
	}
}

func TestAMissingActuatorLineIsReportedBesideTheRoleUnit(t *testing.T) {
	manifest := starterSet(t)
	granted := withoutLine(namenodeNn1Lines, "/usr/bin/systemctl stop odh-hdfs-actuator-namenode-refresh-nodes@nn1.service")

	_, gaps := privilegepreflight.Compare(manifest, []coverage.Intended{intended("namenode", "nn1")},
		privilegepreflight.Read{State: effect.StateListed, Granted: granted})

	if len(gaps) != 1 {
		t.Fatalf("gaps = %+v, want the single missing actuator line", gaps)
	}
	gap := gaps[0]
	if gap.Entry != "/usr/bin/systemctl stop odh-hdfs-actuator-namenode-refresh-nodes@nn1.service" {
		t.Fatalf("gap = %+v, want the exact actuator line to add", gap)
	}
	if gap.Account != "odh-agent" || gap.Reason != privilegepreflight.ReasonNoListEntry {
		t.Fatalf("gap = %+v", gap)
	}
	if gap.Role != "namenode" || gap.Instance != "nn1" || gap.Unit != "odh-namenode-nn1.service" {
		t.Fatalf("gap = %+v, want it reported beside the role unit of the placed instance", gap)
	}
}

func TestAListingThatProvesNothingLeavesEveryEntryMissing(t *testing.T) {
	manifest := starterSet(t)

	for _, state := range []string{effect.StateNoEffectivePrivileges, effect.StateListingUnreadable} {
		_, gaps := privilegepreflight.Compare(manifest, []coverage.Intended{intended("namenode", "nn1")},
			privilegepreflight.Read{State: state})

		if len(gaps) != len(namenodeNn1Lines) {
			t.Fatalf("%s left %d gaps, want every required entry", state, len(gaps))
		}
		for _, gap := range gaps {
			if gap.Reason != state || gap.Entry == "" {
				t.Fatalf("%s reported %+v", state, gap)
			}
		}
	}
}

func TestARoleTheManifestDoesNotDeclareIsReportedRatherThanCovered(t *testing.T) {
	manifest := starterSet(t)

	_, gaps := privilegepreflight.Compare(manifest, []coverage.Intended{intended("namenode", "nn9")},
		privilegepreflight.Read{State: effect.StateListed, Granted: []string{"/usr/bin/systemctl start odh-namenode-*.service"}})

	if len(gaps) != 1 || gaps[0].Reason != privilegepreflight.ReasonUndeclaredRole {
		t.Fatalf("gaps = %+v, want the undeclared role instance", gaps)
	}
}

func TestAPlacementOnTheManagersListIsReportedAsUnreadByTheAgent(t *testing.T) {
	manifest := starterSet(t)

	_, gaps := privilegepreflight.Compare(manifest, []coverage.Intended{intended("manager", "")},
		privilegepreflight.Read{State: effect.StateListed, Granted: []string{"/usr/bin/systemctl restart odh-manager.service"}})

	if len(gaps) != 3 {
		t.Fatalf("gaps = %+v, want every entry of the list the agent cannot read", gaps)
	}
	for _, gap := range gaps {
		if gap.Reason != privilegepreflight.ReasonManagerNotRead || gap.Account != "odh-manager" {
			t.Fatalf("gap = %+v", gap)
		}
	}
}
