package app

import (
	"context"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/agentcommand"
	"github.com/jayyu-asl/OpenDataHub/internal/agenttarget"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/config"
	"github.com/jayyu-asl/OpenDataHub/internal/configuration"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

type standingEpoch struct{}

func (standingEpoch) Holds() bool { return true }

func (standingEpoch) Value() int64 { return 1 }

func shippedManifest(t *testing.T) rolemanifest.Manifest {
	t.Helper()

	manifest, err := rolemanifest.Load("../../contracts/roles/starter-set.json", "../../contracts/roles/role-manifest.schema.json")
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	return manifest
}

func TestTheConfigurationServiceIsBoundToTheAgentWithoutAnyManagerKey(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		manifest := shippedManifest(t)
		definitions, err := definition.LoadAll("../../contracts/definitions", "../../contracts/definitions/definition.schema.json")
		if err != nil {
			t.Fatalf("load the shipped definitions: %v", err)
		}
		attempts, err := attempt.New(attempt.Options{DB: db, Epoch: standingEpoch{}, Derivation: privilege.NewDerivation(manifest)})
		if err != nil {
			t.Fatalf("build the attempt engine: %v", err)
		}
		operations, err := operation.New(operation.Options{DB: db, Epoch: standingEpoch{}, Attempts: attempts, Derivation: privilege.NewDerivation(manifest)})
		if err != nil {
			t.Fatalf("build the operation service: %v", err)
		}
		hosts, err := inventory.New(inventory.Options{DB: db, Epoch: standingEpoch{}})
		if err != nil {
			t.Fatalf("build the inventory service: %v", err)
		}
		commands, err := agentcommand.New(agentcommand.Options{Operations: operations, Attempts: attempts})
		if err != nil {
			t.Fatalf("build the command service: %v", err)
		}

		unkeyed := config.Config{Bootstrap: config.Bootstrap{SSHKeyPath: ""}}
		options := configurationOptions(db, nil, unkeyed, definitions, manifest, true, &privilegeSources{manifest: manifest}, hosts, attempts, operations, commands)
		if options.Manifest == nil {
			t.Fatal("the configuration service carries no placed role manifest")
		}
		if options.Target == nil {
			t.Fatal("the configuration service carries no target, so placement would have no executor")
		}
		target, err := options.Target(context.Background(), configuration.TargetRequest{Cluster: "cluster-a", Host: inventory.Host{DNSName: "a.example.test"}})
		if err != nil {
			t.Fatalf("bind the target: %v", err)
		}
		if _, bound := target.(*agenttarget.Target); !bound {
			t.Fatalf("the bound target = %T, want the agent target that runs a command through the command service", target)
		}
	})
}

func TestTheConfigurationServiceCarriesNoTargetWithoutTheCommandService(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		manifest := shippedManifest(t)
		unkeyed := config.Config{Bootstrap: config.Bootstrap{SSHKeyPath: ""}}
		options := configurationOptions(db, nil, unkeyed, definition.Registry{}, manifest, true, &privilegeSources{manifest: manifest}, nil, nil, nil, nil)
		if options.Manifest != nil || options.Target != nil {
			t.Fatalf("options = %+v, want no placement binding without the command service", options)
		}
	})
}
