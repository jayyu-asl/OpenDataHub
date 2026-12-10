package app

import (
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/agentcommand"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

type componentSourceEpoch struct{}

func (componentSourceEpoch) Holds() bool { return true }

func (componentSourceEpoch) Value() int64 { return 1 }

func TestTheComponentServiceIsBoundWithNoSSHKeyConfigured(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		hosts, err := inventory.New(inventory.Options{DB: db, Epoch: componentSourceEpoch{}})
		if err != nil {
			t.Fatalf("build the inventory service: %v", err)
		}
		attempts, err := attempt.New(attempt.Options{DB: db, Epoch: componentSourceEpoch{}})
		if err != nil {
			t.Fatalf("build the attempt engine: %v", err)
		}
		operations, err := operation.New(operation.Options{DB: db, Epoch: componentSourceEpoch{}, Attempts: attempts})
		if err != nil {
			t.Fatalf("build the operation service: %v", err)
		}
		commands, err := agentcommand.New(agentcommand.Options{Operations: operations, Attempts: attempts})
		if err != nil {
			t.Fatalf("build the command service: %v", err)
		}

		service, err := componentSource(db, definition.Registry{}, hosts, attempts, operations, "", nil, commands)
		if err != nil {
			t.Fatalf("build the component service: %v", err)
		}
		if !service.Bound() {
			t.Fatal("the component service is unbound with no SSH key configured, so configuration's effective probe has no target")
		}
	})
}
