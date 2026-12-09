package app

import (
	"context"
	"errors"
	"net/http"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/bootstrap"
	"github.com/jayyu-asl/OpenDataHub/internal/compat"
	"github.com/jayyu-asl/OpenDataHub/internal/component"
	"github.com/jayyu-asl/OpenDataHub/internal/configuration"
	"github.com/jayyu-asl/OpenDataHub/internal/coverage"
	"github.com/jayyu-asl/OpenDataHub/internal/delivery"
	"github.com/jayyu-asl/OpenDataHub/internal/epoch"
	"github.com/jayyu-asl/OpenDataHub/internal/handoff"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilegepreflight"
	"github.com/jayyu-asl/OpenDataHub/internal/roleprep"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/version"
)

type Dependencies struct {
	Store         *store.DB
	Auth          *auth.Service
	Identity      *keystore.Identity
	UI            http.Handler
	Epoch         *epoch.Service
	Inventory     *inventory.Service
	Operation     *operation.Service
	Coverage      *coverage.Service
	Preflight     *privilegepreflight.Service
	Bootstrap     *bootstrap.Service
	RolePrep      *roleprep.Service
	Delivery      *delivery.Service
	Configuration *configuration.Service
	Component     *component.Service
	Handoff       *handoff.Service
	Compat        *compat.Service
	Definitions   *DefinitionPins
}

func Registry(deps Dependencies) *api.Registry {
	return assemble(deps, false)
}

func Spec() ([]byte, error) {
	return assemble(Dependencies{}, true).Spec()
}

func assemble(deps Dependencies, document bool) *api.Registry {
	registry := api.NewRegistry()
	api.RegisterStatus(registry, api.StatusDeps{
		Version: version.Current(),
		Ready:   deps.ready,
	})
	api.RegisterAudit(registry, api.AuditDeps{Verify: deps.verifyAudit})
	auth.Register(registry, deps.Auth)
	epoch.Register(registry, deps.Epoch)
	inventory.Register(registry, deps.Inventory)
	operation.Register(registry, deps.Operation)
	coverage.Register(registry, deps.Coverage)
	privilegepreflight.Register(registry, deps.Preflight)
	bootstrap.Register(registry, deps.Bootstrap)
	roleprep.Register(registry, deps.RolePrep)
	if deps.Delivery != nil || document {
		delivery.Register(registry, deps.Delivery)
	}
	if deps.Component != nil || document {
		component.Register(registry, deps.Component)
	}
	configuration.Register(registry, deps.Configuration)
	handoff.Register(registry, deps.Handoff)
	compat.Register(registry, deps.Compat)
	registerDefinitionPins(registry, deps.Definitions)
	if deps.UI != nil {
		registry.SetFallback(deps.UI)
	}
	return registry
}

func (d Dependencies) Authorizer() api.Authorizer {
	if d.Auth == nil {
		return nil
	}
	return d.Auth
}

func (d Dependencies) ready(ctx context.Context) error {
	if d.Store == nil {
		return errors.New("app: the management database is not open")
	}
	return d.Store.SQL().PingContext(ctx)
}

func (d Dependencies) verifyAudit(ctx context.Context) (audit.Result, error) {
	if d.Store == nil {
		return audit.Result{}, errors.New("app: the management database is not open")
	}
	return audit.Verify(ctx, d.Store)
}
