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
	"github.com/jayyu-asl/OpenDataHub/internal/privilegepreflight"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

type Parts struct {
	DB        *store.DB
	Epoch     app.EpochAuthority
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

	services, err := app.NewServices(app.ServiceOptions{
		DB:        parts.DB,
		Epoch:     parts.Epoch,
		Manifest:  parts.Manifest,
		Preflight: parts.Preflight,
		Lease:     parts.Lease,
		Version:   parts.Version,
		Now:       parts.Now,
		Session: app.SessionPolicy{
			Idle:      30 * time.Second,
			Absolute:  2 * time.Minute,
			Bootstrap: time.Minute,
			Secure:    false,
		},
	})
	if err != nil {
		t.Fatalf("build the manager's services: %v", err)
	}

	return &Manager{
		Attempts:   services.Attempts,
		Operations: services.Operations,
		Inventory:  services.Inventory,
		Compat:     services.Compat,
		Accounts:   services.Accounts,
		Preflight:  services.Preflight,
	}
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
