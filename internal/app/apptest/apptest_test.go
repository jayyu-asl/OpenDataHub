package apptest

import (
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	testManifest = "../../../contracts/roles/starter-set.json"
	testSchema   = "../../../contracts/roles/role-manifest.schema.json"
)

type holdingEpoch struct{}

func (holdingEpoch) Holds() bool { return true }

func (holdingEpoch) Value() int64 { return 1 }

func TestTheManagerAssemblyBuildsEveryServiceTheTiersShare(t *testing.T) {
	manifest, err := rolemanifest.Load(testManifest, testSchema)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		manager := New(t, Parts{
			DB:        db,
			Epoch:     holdingEpoch{},
			Manifest:  manifest,
			Lease:     time.Minute,
			Version:   "2.0.0",
			Preflight: true,
		})

		if manager.Accounts == nil || manager.Inventory == nil || manager.Attempts == nil || manager.Operations == nil || manager.Compat == nil || manager.Preflight == nil {
			t.Fatalf("the assembly built %+v, want every service the tiers share", manager)
		}
		dependencies := manager.Dependencies()
		if dependencies.Auth != manager.Accounts || dependencies.Inventory != manager.Inventory || dependencies.Operation != manager.Operations || dependencies.Compat != manager.Compat || dependencies.Preflight != manager.Preflight {
			t.Fatalf("the dependencies = %+v, want the assembled services", dependencies)
		}
	})
}

func TestTheAssemblyBuildsTheSameServicesTheManagerServes(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		manager := New(t, Parts{DB: db, Epoch: holdingEpoch{}})

		if manager.Accounts == nil || manager.Inventory == nil {
			t.Fatalf("the assembly built %+v, want the account and inventory services", manager)
		}
		if manager.Attempts == nil || manager.Operations == nil || manager.Compat == nil {
			t.Fatalf("the assembly built %+v, want the services the manager serves even when the tier declares no role manifest", manager)
		}
		if manager.Preflight != nil {
			t.Fatalf("the assembly built the privilege preflight %+v for a tier that did not ask for it", manager.Preflight)
		}
	})
}
