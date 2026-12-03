package app

import (
	"context"
	"errors"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/version"
)

type Dependencies struct {
	Store *store.DB
}

func Registry(deps Dependencies) *api.Registry {
	registry := api.NewRegistry()
	api.RegisterStatus(registry, api.StatusDeps{
		Version: version.Current(),
		Ready:   deps.ready,
	})
	return registry
}

func Spec() ([]byte, error) {
	return Registry(Dependencies{}).Spec()
}

func (d Dependencies) ready(ctx context.Context) error {
	if d.Store == nil {
		return errors.New("app: the management database is not open")
	}
	return d.Store.SQL().PingContext(ctx)
}
