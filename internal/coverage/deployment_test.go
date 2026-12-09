package coverage_test

import (
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/coverage"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

func deployment(t *testing.T) (rolemanifest.Manifest, privilege.Emitted) {
	t.Helper()

	manifest, err := rolemanifest.Load("../../contracts/roles/starter-set.json", "../../contracts/roles/role-manifest.schema.json")
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	pinned, err := distribution.Load("../../contracts/distribution/distribution-manifest.json", "../../contracts/distribution/distribution-manifest.schema.json")
	if err != nil {
		t.Fatalf("load the distribution manifest: %v", err)
	}
	emitted, err := privilege.Emit(manifest, privilege.DistributionResolver(pinned))
	if err != nil {
		t.Fatalf("emit the shared lists: %v", err)
	}
	return manifest, emitted
}

func withoutEntry(emitted privilege.Emitted, key, text string) privilege.Emitted {
	selected, declared := emitted.List(key)
	lists := make([]privilege.List, 0, len(emitted.Lists))
	for _, list := range emitted.Lists {
		if declared && list.Account == selected.Account {
			kept := make([]privilege.Entry, 0, len(list.Entries))
			for _, item := range list.Entries {
				if item.Text() == text {
					continue
				}
				kept = append(kept, item)
			}
			list.Entries = kept
		}
		lists = append(lists, list)
	}
	emitted.Lists = lists
	return emitted
}

func TestEveryRoleInstanceTheManifestCanPlaceIsCoveredByTheEmittedLists(t *testing.T) {
	manifest, emitted := deployment(t)

	if gaps := coverage.Deployment(manifest, emitted); len(gaps) != 0 {
		t.Fatalf("the declared starter set is not covered by its own emitted lists: %+v", gaps)
	}
}

func TestAnUncoveredRoleInstanceIsReportedByName(t *testing.T) {
	manifest, emitted := deployment(t)

	fixed := withoutEntry(emitted, rolemanifest.Agent, "/usr/bin/systemctl restart odh-namenode-nn1.service")
	gaps := coverage.Deployment(manifest, fixed)
	if len(gaps) != 1 {
		t.Fatalf("gaps = %+v, want the one uncovered fixed instance", gaps)
	}
	if gaps[0].Role != "namenode" || gaps[0].Instance != "nn1" || gaps[0].Entry != "/usr/bin/systemctl restart odh-namenode-nn1.service" {
		t.Fatalf("gap = %+v", gaps[0])
	}

	variable := withoutEntry(emitted, rolemanifest.Agent, "/usr/bin/systemctl stop odh-datanode-*.service")
	gaps = coverage.Deployment(manifest, variable)
	if len(gaps) != 1 || gaps[0].Role != "datanode" || gaps[0].Instance != "*" {
		t.Fatalf("gaps = %+v, want the one uncovered variable-count pattern", gaps)
	}

	management := withoutEntry(emitted, rolemanifest.Manager, "/usr/bin/systemctl start odh-manager.service")
	gaps = coverage.Deployment(manifest, management)
	if len(gaps) != 1 || gaps[0].Role != "manager" || gaps[0].Account != manifest.Accounts[rolemanifest.Manager].Name {
		t.Fatalf("gaps = %+v, want the one uncovered management singleton", gaps)
	}
}
