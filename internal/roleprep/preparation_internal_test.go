package roleprep

import (
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

func TestTheManagersListAdmitsEveryEntryHostPreparationExecutes(t *testing.T) {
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
	list, declared := emitted.List(rolemanifest.Manager)
	if !declared {
		t.Fatal("the emitted lists carry no manager's list")
	}

	placements, err := Placements(manifest, "cluster-a", []inventory.IntendedRole{
		{Role: "namenode", Instance: "nn1"},
		{Role: "datanode", Instance: "dn7"},
	})
	if err != nil {
		t.Fatalf("resolve the placements: %v", err)
	}
	required := requiredEntries(manifest, placements)
	if len(required) == 0 {
		t.Fatal("host preparation requires no entry, so the list was never exercised")
	}
	for _, command := range required {
		if !list.Admits(command) {
			t.Fatalf("the manager's list does not admit the host-preparation entry %q", command)
		}
	}
}
