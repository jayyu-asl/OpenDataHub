package seama_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
	"time"
)

const objectComponentDefinition = "component_definition"

func definitionPinPathOf(definition string) string {
	return "/api/v1/components/definitions/" + definition
}

type seamAdapter struct {
	adapter.Adapter
	identity definition.Identity
}

func (a seamAdapter) Identity() definition.Identity {
	return a.identity
}

func (a seamAdapter) Actions() []adapter.Action {
	return []adapter.Action{
		{Operation: adapter.OperationInstall, Probe: effect.ProbePackageInstalled, DesiredState: effect.StatePresent, EffectClass: effect.EffectSafelyRetransmittable},
		{Operation: adapter.OperationConfigure, Probe: effect.ProbePathPresent, DesiredState: effect.StatePresent, EffectClass: effect.EffectObserveFirst},
		{Operation: adapter.OperationObserve, Probe: effect.ProbeUnitActive, DesiredState: effect.StateActive, EffectClass: effect.EffectSafelyRetransmittable},
		{Operation: adapter.OperationDrain, Probe: effect.ProbeUnitInactive, DesiredState: effect.StateInactive, EffectClass: effect.EffectObserveFirst},
		{Operation: adapter.OperationChange, Probe: effect.ProbeUnitActive, DesiredState: "restarted", EffectClass: effect.EffectObserveFirst},
		{Operation: adapter.OperationAdopt, Probe: effect.ProbeEffectivePrivileges, DesiredState: effect.StateListed, EffectClass: effect.EffectObserveFirst},
		{Operation: adapter.OperationOffboard, Probe: effect.ProbeUnitInactive, DesiredState: effect.StateAbsent, EffectClass: effect.EffectNonRetryable},
	}
}

func pinnedDefinitionService(t *testing.T, adapters *adapter.Registry) *app.DefinitionPins {
	t.Helper()

	pinned, err := distribution.Load(distributionManifestPath, distributionSchemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}
	registry, err := definition.LoadPinned("../../contracts/definitions", "../../contracts/definitions/definition.schema.json", pinned)
	if err != nil {
		t.Fatalf("load the pinned definitions: %v", err)
	}
	if adapters == nil {
		adapters, err = adapter.NewRegistry()
		if err != nil {
			t.Fatalf("build the adapter registry: %v", err)
		}
	}
	return app.NewDefinitionPins(registry, adapters, pinned)
}

func newDefinitionPinFixture(t *testing.T, db *store.DB, adapters *adapter.Registry) *fixture {
	t.Helper()

	service, err := auth.New(auth.Options{
		DB:              db,
		SessionIdle:     30 * time.Second,
		SessionAbsolute: 2 * time.Minute,
		BootstrapTTL:    time.Minute,
		CookieSecure:    false,
		Epoch:           holdingEpoch{},
	})
	if err != nil {
		t.Fatalf("build the auth service: %v", err)
	}
	inventoryService, err := inventory.New(inventory.Options{DB: db, Epoch: holdingEpoch{}})
	if err != nil {
		t.Fatalf("build the inventory service: %v", err)
	}

	registry := app.Registry(app.Dependencies{Store: db, Auth: service, Inventory: inventoryService, Definitions: pinnedDefinitionService(t, adapters)})
	server := httptest.NewServer(registry.Handler(service))
	t.Cleanup(server.Close)

	return &fixture{db: db, service: service, server: server, client: newClient(t), guest: newClient(t)}
}

func TestTheDefinitionRefusalIsReachableThroughTheAuthenticatedAPI(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDefinitionPinFixture(t, db, nil)
		bootstrapAdministrator(t, f)

		anonymous := f.do(t, f.guest, http.MethodGet, definitionPinPathOf("zookeeper"), nil, nil)
		requireRefusal(t, anonymous, http.StatusUnauthorized, api.CodeUnauthorized)

		readerID := seedIdentity(t, db, "reader@example", readerPassword)
		seedGrant(t, db, readerID, clusterA, "read", objectComponentDefinition)
		signIn(t, f, "reader@example", readerPassword)

		scoped := f.call(t, http.MethodGet, definitionPinPathOf("zookeeper"), nil, nil)
		requireRefusal(t, scoped, http.StatusForbidden, api.CodeForbidden)

		signIn(t, f, managerUsername, managerPassword)
		refused := f.call(t, http.MethodGet, definitionPinPathOf("zookeeper"), nil, nil)
		requireRefusal(t, refused, http.StatusPreconditionFailed, api.CodePreconditionFailed)

		_, params := refusal(t, refused)
		if params["reason"] != adapter.CodeAdapterNotFound || params["definition"] != "zookeeper" || params["adapter"] != "zookeeper" {
			t.Fatalf("params = %v, want the refused pair named", params)
		}
		if params["major"] != "1" || params["required"] != "1" || params["present"] != "" {
			t.Fatalf("params = %v, want the definition major, the required adapter major and no present major", params)
		}
	})
}

func TestTheDefinitionRouteRefusesADefinitionTheDistributionDoesNotPin(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDefinitionPinFixture(t, db, nil)
		bootstrapAdministrator(t, f)
		signIn(t, f, managerUsername, managerPassword)

		refused := f.call(t, http.MethodGet, definitionPinPathOf("spark"), nil, nil)
		requireRefusal(t, refused, http.StatusNotFound, api.CodeNotFound)

		_, params := refusal(t, refused)
		if params["reason"] != app.ReasonDefinitionUnpinned || params["definition"] != "spark" {
			t.Fatalf("params = %v, want the unpinned definition named", params)
		}
	})
}

func TestTheDefinitionRouteRefusesAPinnedDefinitionWhoseAdapterIsAbsent(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newDefinitionPinFixture(t, db, nil)
		bootstrapAdministrator(t, f)
		signIn(t, f, managerUsername, managerPassword)

		refused := f.call(t, http.MethodGet, definitionPinPathOf("hdfs"), nil, nil)
		requireRefusal(t, refused, http.StatusPreconditionFailed, api.CodePreconditionFailed)

		_, params := refusal(t, refused)
		if params["reason"] != adapter.CodeAdapterNotFound || params["definition"] != "hdfs" || params["adapter"] != "hdfs" {
			t.Fatalf("params = %v, want the pair named", params)
		}
		if params["required"] != "1" || params["present"] != "" {
			t.Fatalf("params = %v, want the required adapter major and no present major", params)
		}
	})
}

func TestTheDefinitionRouteServesThePairTheManagerCarries(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		adapters, err := adapter.NewRegistry(seamAdapter{identity: definition.Identity{ID: "zookeeper", Major: 1}})
		if err != nil {
			t.Fatalf("build the adapter registry: %v", err)
		}
		f := newDefinitionPinFixture(t, db, adapters)
		bootstrapAdministrator(t, f)
		signIn(t, f, managerUsername, managerPassword)

		read := f.call(t, http.MethodGet, definitionPinPathOf("zookeeper"), nil, nil)
		if read.Status != http.StatusOK {
			t.Fatalf("status = %d (%s), want the pinned pair", read.Status, read.Raw)
		}
		pair, ok := read.Body["definition"].(map[string]any)
		if !ok || pair["id"] != "zookeeper" || pair["major"] != float64(1) {
			t.Fatalf("definition = %v, want zookeeper at major 1", read.Body["definition"])
		}
		paired, ok := read.Body["adapter"].(map[string]any)
		if !ok || paired["id"] != "zookeeper" || paired["major"] != float64(1) {
			t.Fatalf("adapter = %v, want the compiled zookeeper@1", read.Body["adapter"])
		}
	})
}
