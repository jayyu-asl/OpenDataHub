package adapter_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
)

func asRefusal(t *testing.T, err error) *adapter.Refusal {
	t.Helper()

	var refusal *adapter.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("error %v is not a typed adapter refusal", err)
	}
	return refusal
}

func TestARegistrySelectsTheAdapterItsIdentityDeclares(t *testing.T) {
	zookeeperAdapter := newFake()
	hdfs := newFake()
	hdfs.identity = definition.Identity{ID: "hdfs", Major: 1}

	registry, err := adapter.NewRegistry(zookeeperAdapter, hdfs)
	if err != nil {
		t.Fatalf("build the registry: %v", err)
	}

	selected, err := registry.Select(zookeeper)
	if err != nil {
		t.Fatalf("select zookeeper: %v", err)
	}
	if selected != adapter.Adapter(zookeeperAdapter) {
		t.Fatalf("selected %+v, want the adapter pinned to %s", selected, zookeeper)
	}
	selected, err = registry.Select(hdfs.identity)
	if err != nil {
		t.Fatalf("select hdfs: %v", err)
	}
	if selected != adapter.Adapter(hdfs) {
		t.Fatalf("selected %+v, want the adapter pinned to hdfs", selected)
	}
}

func TestARegistryRefusesAnIdentityNoAdapterDeclaresNamingBothMajors(t *testing.T) {
	registry, err := adapter.NewRegistry(newFake())
	if err != nil {
		t.Fatalf("build the registry: %v", err)
	}

	selected, err := registry.Select(definition.Identity{ID: "zookeeper", Major: 2})
	if selected != nil {
		t.Fatalf("selected %+v, want no adapter for a major no adapter implements", selected)
	}
	refusal := asRefusal(t, err)
	if refusal.Code != adapter.CodeAdapterNotFound || refusal.Definition != "zookeeper" {
		t.Fatalf("refusal = %+v, want %s naming zookeeper", refusal, adapter.CodeAdapterNotFound)
	}
	if !strings.Contains(refusal.Detail, "required=2") || !strings.Contains(refusal.Detail, "present=1") {
		t.Fatalf("detail = %q, want the required and the present major named", refusal.Detail)
	}
	if refusal.Params[adapter.ParamRequired] != "2" || refusal.Params[adapter.ParamPresent] != "1" {
		t.Fatalf("params = %v, want the required and the present major as tokens", refusal.Params)
	}
}

func TestARegistryNamesNoPresentMajorForADefinitionItNeverCarries(t *testing.T) {
	registry, err := adapter.NewRegistry(newFake())
	if err != nil {
		t.Fatalf("build the registry: %v", err)
	}

	_, err = registry.Select(definition.Identity{ID: "hdfs", Major: 1})
	refusal := asRefusal(t, err)
	if refusal.Code != adapter.CodeAdapterNotFound || refusal.Definition != "hdfs" {
		t.Fatalf("refusal = %+v, want %s naming hdfs", refusal, adapter.CodeAdapterNotFound)
	}
	if !strings.Contains(refusal.Detail, "required=1") || strings.Contains(refusal.Detail, "present=") {
		t.Fatalf("detail = %q, want the required major alone when no major is present", refusal.Detail)
	}
	if refusal.Params[adapter.ParamRequired] != "1" || refusal.Params[adapter.ParamPresent] != "" {
		t.Fatalf("params = %v, want the required major and an empty present major", refusal.Params)
	}
}

func TestARegistryRefusesTwoAdaptersForOneIdentity(t *testing.T) {
	registry, err := adapter.NewRegistry(newFake(), newFake())
	if registry != nil {
		t.Fatalf("registry = %+v, want none after a refused pair", registry)
	}
	refusal := asRefusal(t, err)
	if refusal.Code != adapter.CodeDuplicateAdapter || refusal.Definition != "zookeeper" {
		t.Fatalf("refusal = %+v, want %s naming zookeeper", refusal, adapter.CodeDuplicateAdapter)
	}
}

func TestARegistryRefusesAnAdapterWhoseActionsAreIncomplete(t *testing.T) {
	incomplete := newFake()
	incomplete.actions = lifecycleActions()[:6]

	if _, err := adapter.NewRegistry(incomplete); err == nil {
		t.Fatal("the registry admitted an adapter with no action for offboard")
	} else {
		refusal := asRefusal(t, err)
		if refusal.Code != adapter.CodeEffectClassMissing || refusal.Operation != string(adapter.OperationOffboard) {
			t.Fatalf("refusal = %+v, want %s naming offboard", refusal, adapter.CodeEffectClassMissing)
		}
	}
}

func TestARegistryRefusesTwoActionsForOneLifecycleOperation(t *testing.T) {
	twinned := newFake()
	twinned.actions = append(lifecycleActions(), adapter.Action{
		Operation:    adapter.OperationOffboard,
		Probe:        effect.ProbePathPresent,
		DesiredState: effect.StateAbsent,
		EffectClass:  effect.EffectNonRetryable,
	})

	_, err := adapter.NewRegistry(twinned)
	refusal := asRefusal(t, err)
	if refusal.Code != adapter.CodeEffectClassMissing || refusal.Operation != string(adapter.OperationOffboard) {
		t.Fatalf("refusal = %+v, want %s naming the operation declared twice", refusal, adapter.CodeEffectClassMissing)
	}
}

func TestARegistryRefusesAnActionWhoseEffectClassIsUnknown(t *testing.T) {
	unknown := newFake()
	unknown.actions = lifecycleActions()
	unknown.actions[0].EffectClass = "best_effort"

	_, err := adapter.NewRegistry(unknown)
	refusal := asRefusal(t, err)
	if refusal.Code != adapter.CodeEffectClassMissing || refusal.Operation != string(adapter.OperationInstall) || refusal.Detail != "best_effort" {
		t.Fatalf("refusal = %+v, want %s naming the unknown class", refusal, adapter.CodeEffectClassMissing)
	}
}
