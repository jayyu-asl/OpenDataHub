package app_test

import (
	"errors"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
)

const (
	shippedDefinitionSchema     = "../../contracts/definitions/definition.schema.json"
	shippedDistributionManifest = "../../contracts/distribution/distribution-manifest.json"
	shippedDistributionSchema   = "../../contracts/distribution/distribution-manifest.schema.json"
)

type staticAdapter struct {
	adapter.Adapter
	identity definition.Identity
}

func (a staticAdapter) Identity() definition.Identity {
	return a.identity
}

func (a staticAdapter) Actions() []adapter.Action {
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

func pinnedZookeeper(t *testing.T, adapterMajor int) distribution.Manifest {
	t.Helper()

	return distribution.Manifest{Definitions: []definition.Pin{{
		ID:       "zookeeper",
		Major:    1,
		Adapter:  definition.Adapter{ID: "zookeeper", Major: adapterMajor},
		Document: "sha256:0000000000000000000000000000000000000000000000000000000000000000",
	}}}
}

func loadedZookeeper(t *testing.T) definition.Registry {
	t.Helper()

	pinned, err := distribution.Load(shippedDistributionManifest, shippedDistributionSchema)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}
	registry, err := definition.LoadPinned(shippedDefinitionsDir, shippedDefinitionSchema, pinned)
	if err != nil {
		t.Fatalf("load the pinned definitions: %v", err)
	}
	return registry
}

func adaptersOf(t *testing.T, identities ...definition.Identity) *adapter.Registry {
	t.Helper()

	candidates := make([]adapter.Adapter, 0, len(identities))
	for _, identity := range identities {
		candidates = append(candidates, staticAdapter{identity: identity})
	}
	registry, err := adapter.NewRegistry(candidates...)
	if err != nil {
		t.Fatalf("build the adapter registry: %v", err)
	}
	return registry
}

func denial(t *testing.T, err error) *api.Denial {
	t.Helper()

	var refused *api.Denial
	if !errors.As(err, &refused) {
		t.Fatalf("error %v is not an API denial", err)
	}
	return refused
}

func TestAPinnedDefinitionSelectsTheAdapterTheDistributionPairsItWith(t *testing.T) {
	service := app.NewDefinitionPins(loadedZookeeper(t), adaptersOf(t, definition.Identity{ID: "zookeeper", Major: 1}), pinnedZookeeper(t, 1))

	pair, err := service.Read("zookeeper")
	if err != nil {
		t.Fatalf("read the pinned definition: %v", err)
	}
	if pair.Definition.ID != "zookeeper" || pair.Definition.Major != 1 {
		t.Fatalf("definition = %+v, want zookeeper@1", pair.Definition)
	}
	if pair.Adapter.ID != "zookeeper" || pair.Adapter.Major != 1 {
		t.Fatalf("adapter = %+v, want the pinned zookeeper@1", pair.Adapter)
	}
}

func TestAPinnedDefinitionWhoseAdapterIsAbsentIsRefusedNamingThePair(t *testing.T) {
	service := app.NewDefinitionPins(loadedZookeeper(t), adaptersOf(t), pinnedZookeeper(t, 1))

	_, err := service.Read("zookeeper")
	refused := denial(t, err)
	if refused.Code != api.CodePreconditionFailed {
		t.Fatalf("code = %q, want %q", refused.Code, api.CodePreconditionFailed)
	}
	params := refused.Params
	if params["reason"] != adapter.CodeAdapterNotFound || params["definition"] != "zookeeper" || params["adapter"] != "zookeeper" {
		t.Fatalf("params = %v, want the refused pair named", params)
	}
	if params["major"] != "1" || params["required"] != "1" || params["present"] != "" {
		t.Fatalf("params = %v, want the definition major, the required adapter major and no present major", params)
	}
}

func TestAPinnedDefinitionWhoseAdapterIsAtAnotherMajorIsRefusedNamingBothMajors(t *testing.T) {
	service := app.NewDefinitionPins(loadedZookeeper(t), adaptersOf(t, definition.Identity{ID: "zookeeper", Major: 1}), pinnedZookeeper(t, 2))

	_, err := service.Read("zookeeper")
	refused := denial(t, err)
	if refused.Code != api.CodePreconditionFailed || refused.Params["reason"] != adapter.CodeAdapterNotFound {
		t.Fatalf("denial = %+v, want the adapter refused", refused)
	}
	if refused.Params["required"] != "2" || refused.Params["present"] != "1" {
		t.Fatalf("params = %v, want the required and the present major", refused.Params)
	}
}

func TestADefinitionTheDistributionDoesNotPinIsRefused(t *testing.T) {
	service := app.NewDefinitionPins(loadedZookeeper(t), adaptersOf(t, definition.Identity{ID: "hdfs", Major: 1}), pinnedZookeeper(t, 1))

	_, err := service.Read("hdfs")
	refused := denial(t, err)
	if refused.Code != api.CodeNotFound || refused.Params["reason"] != app.ReasonDefinitionUnpinned || refused.Params["definition"] != "hdfs" {
		t.Fatalf("denial = %+v, want the unpinned definition named", refused)
	}
}

func TestAPinnedDefinitionTheManagerNeverLoadedIsRefused(t *testing.T) {
	service := app.NewDefinitionPins(definition.Registry{}, adaptersOf(t, definition.Identity{ID: "zookeeper", Major: 1}), pinnedZookeeper(t, 1))

	_, err := service.Read("zookeeper")
	refused := denial(t, err)
	if refused.Code != api.CodeUnavailable || refused.Params["reason"] != app.ReasonDefinitionsNotLoaded {
		t.Fatalf("denial = %+v, want the pinned definition refused as not loaded", refused)
	}
}
