package apptest

import (
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/compat"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilegepreflight"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

type EpochAuthority interface {
	Holds() bool
	Value() int64
}

type Parts struct {
	DB        *store.DB
	Epoch     EpochAuthority
	Manifest  rolemanifest.Manifest
	Lease     time.Duration
	Version   string
	Now       func() time.Time
	Preflight bool
}

type Manager struct {
	Attempts   *attempt.Manager
	Operations *operation.Service
	Inventory  *inventory.Service
	Compat     *compat.Service
	Accounts   *auth.Service
	Preflight  *privilegepreflight.Service
}

func New(t *testing.T, parts Parts) *Manager {
	t.Helper()

	manager := &Manager{}
	var recorder attempt.PrivilegeRecorder
	var gate operation.PrivilegeGate
	if parts.Preflight {
		preflight, err := privilegepreflight.New(privilegepreflight.Options{DB: parts.DB, Manifest: parts.Manifest, Epoch: parts.Epoch})
		if err != nil {
			t.Fatalf("build the privilege preflight service: %v", err)
		}
		manager.Preflight = preflight
		recorder = preflight
		gate = preflight
	}

	if parts.Manifest.SchemaVersion != 0 {
		derivation := privilege.NewDerivation(parts.Manifest)
		attempts, err := attempt.New(attempt.Options{DB: parts.DB, Epoch: parts.Epoch, Lease: parts.Lease, Derivation: derivation, Privileges: recorder})
		if err != nil {
			t.Fatalf("build the attempt manager: %v", err)
		}
		manager.Attempts = attempts

		operations, err := operation.New(operation.Options{DB: parts.DB, Epoch: parts.Epoch, Attempts: attempts, Derivation: derivation, Privileges: gate})
		if err != nil {
			t.Fatalf("build the operation service: %v", err)
		}
		manager.Operations = operations

		now := parts.Now
		if now == nil {
			now = func() time.Time { return time.Now().UTC() }
		}
		compatibility, err := compat.New(compat.Options{DB: parts.DB, Epoch: parts.Epoch, Attempts: attempts, Version: parts.Version, Now: now})
		if err != nil {
			t.Fatalf("build the compatibility service: %v", err)
		}
		manager.Compat = compatibility
	}

	inventoryService, err := inventory.New(inventory.Options{DB: parts.DB, Epoch: parts.Epoch})
	if err != nil {
		t.Fatalf("build the inventory service: %v", err)
	}
	manager.Inventory = inventoryService

	accounts, err := auth.New(auth.Options{
		DB:              parts.DB,
		SessionIdle:     30 * time.Second,
		SessionAbsolute: 2 * time.Minute,
		BootstrapTTL:    time.Minute,
		CookieSecure:    false,
		Epoch:           parts.Epoch,
	})
	if err != nil {
		t.Fatalf("build the auth service: %v", err)
	}
	manager.Accounts = accounts

	return manager
}

func (m *Manager) Dependencies() app.Dependencies {
	return app.Dependencies{
		Auth:      m.Accounts,
		Inventory: m.Inventory,
		Operation: m.Operations,
		Compat:    m.Compat,
		Preflight: m.Preflight,
	}
}
