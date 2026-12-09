package roleprep_test

import (
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/roleprep"
)

const (
	manifestPath     = "../../contracts/roles/starter-set.json"
	schemaPath       = "../../contracts/roles/role-manifest.schema.json"
	distributionPath = "../../contracts/distribution/distribution-manifest.json"
	distributionSch  = "../../contracts/distribution/distribution-manifest.schema.json"
	cluster          = "cluster-a"
)

func deployment(t *testing.T) (rolemanifest.Manifest, privilege.Emitted) {
	t.Helper()

	manifest, err := rolemanifest.Load(manifestPath, schemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	pinned, err := distribution.Load(distributionPath, distributionSch)
	if err != nil {
		t.Fatalf("load the distribution manifest: %v", err)
	}
	emitted, err := privilege.Emit(manifest, privilege.DistributionResolver(pinned))
	if err != nil {
		t.Fatalf("emit the shared lists: %v", err)
	}
	return manifest, emitted
}

func TestPlacementsCoverDeclaredAndVariableCountRolesAndSkipManagementRoles(t *testing.T) {
	manifest, _ := deployment(t)

	placements, err := roleprep.Placements(manifest, cluster, []inventory.IntendedRole{
		{Role: "namenode", Instance: "nn1"},
		{Role: "datanode", Instance: "dn7"},
		{Role: "manager", Instance: ""},
	})
	if err != nil {
		t.Fatalf("resolve the placements: %v", err)
	}
	if len(placements) != 2 {
		t.Fatalf("placements = %+v, want the two role instances", placements)
	}
	if placements[0].Role != "datanode" || placements[0].ID != cluster+"-datanode-dn7" || placements[0].Account != "odh-hdfs" {
		t.Fatalf("the variable-count placement = %+v", placements[0])
	}
	if !placements[0].HomeRequired || placements[0].Home != "/var/lib/odh-hdfs" {
		t.Fatalf("the variable-count placement carries no declared home: %+v", placements[0])
	}
	if placements[1].Role != "namenode" || placements[1].ID != cluster+"-namenode-nn1" {
		t.Fatalf("the fixed placement = %+v", placements[1])
	}
}

func TestAnUndeclaredRoleIsRefusedBeforeAnyPlanExists(t *testing.T) {
	manifest, _ := deployment(t)

	_, err := roleprep.Placements(manifest, cluster, []inventory.IntendedRole{{Role: "spark-driver", Instance: "sd1"}})
	if err == nil {
		t.Fatal("an undeclared role was admitted")
	}
	denial, ok := err.(*api.Denial)
	if !ok {
		t.Fatalf("refusal is not an api.Denial: %v", err)
	}
	if denial.Code != api.CodeConflict || denial.Params["reason"] != roleprep.ReasonRoleNotDeclared {
		t.Fatalf("denial = %+v", denial)
	}
}

func TestEveryEntryOnePlacementRequiresIsCarriedByTheManagersList(t *testing.T) {
	manifest, emitted := deployment(t)
	list, declared := emitted.List(rolemanifest.Manager)
	if !declared {
		t.Fatal("the emitted lists carry no manager's list")
	}

	placements, err := roleprep.Placements(manifest, cluster, []inventory.IntendedRole{
		{Role: "namenode", Instance: "nn1"},
		{Role: "zookeeper-voter", Instance: "zk1"},
	})
	if err != nil {
		t.Fatalf("resolve the placements: %v", err)
	}

	for _, placement := range placements {
		for _, directory := range placement.Directories {
			command := privilege.DirectoryEntry(privilege.DirectoryPlacementOf(directory.Kind, placement.Account, placement.Group), directory.Path)
			if !list.Admits(command.Text()) {
				t.Fatalf("the manager's list does not admit %q", command.Text())
			}
		}
		home := privilege.HomeEntry(placement.Account, placement.Group, placement.Home)
		if placement.HomeRequired && !list.Admits(home.Text()) {
			t.Fatalf("the manager's list does not admit the home entry %q", home.Text())
		}
	}
}

func TestTheConfigurationDirectoryOfAPlacementIsNeverOwnedByARoleAccount(t *testing.T) {
	manifest, emitted := deployment(t)
	list, _ := emitted.List(rolemanifest.Manager)

	placements, err := roleprep.Placements(manifest, cluster, []inventory.IntendedRole{
		{Role: "namenode", Instance: "nn1"},
		{Role: "zookeeper-voter", Instance: "zk1"},
	})
	if err != nil {
		t.Fatalf("resolve the placements: %v", err)
	}

	paths := make([]string, 0, len(placements))
	for _, placement := range placements {
		for _, directory := range placement.Directories {
			if directory.Kind != rolemanifest.DirectoryConfiguration {
				continue
			}
			paths = append(paths, directory.Path)
			found := false
			for _, item := range list.Entries {
				if !strings.HasSuffix(item.Text(), " "+directory.Path) {
					continue
				}
				found = true
				if !strings.Contains(item.Text(), "-o root -g root") {
					t.Fatalf("the configuration directory entry %q is not root-owned", item.Text())
				}
			}
			if !found {
				t.Fatalf("the manager's list carries no entry for the configuration directory %s", directory.Path)
			}
		}
	}
	if len(paths) != 2 {
		t.Fatalf("configuration directories = %v, want one per placement", paths)
	}
}
