package synthetic_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter/synthetic"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/observation"
)

const (
	definitionDirectory = "testdata"
	definitionSchema    = "../../../contracts/definitions/definition.schema.json"
	role                = "synthetic-worker"
	instance            = "syn1"
)

type host struct {
	root   string
	script string
}

func newHost(t *testing.T) *host {
	t.Helper()

	root := t.TempDir()
	script := filepath.Join(root, "payload", "bin", "synthetic-component")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatalf("create the payload directory: %v", err)
	}
	source, err := os.ReadFile(filepath.Join("testdata", "component.sh"))
	if err != nil {
		t.Fatalf("read the scripted component: %v", err)
	}
	if err := os.WriteFile(script, source, 0o755); err != nil {
		t.Fatalf("place the scripted component: %v", err)
	}
	return &host{root: root, script: script}
}

func (h *host) adapter() *synthetic.Adapter {
	return synthetic.New(synthetic.Options{Root: filepath.Join(h.root, "payload")})
}

func (h *host) request(operation adapter.Operation, desired map[string]string) adapter.Request {
	return adapter.Request{
		Definition: synthetic.Identity(),
		Service:    synthetic.ID,
		Role:       role,
		Instance:   instance,
		Operation:  operation,
		Desired:    desired,
	}
}

func (h *host) marker(name string) string {
	return filepath.Join(h.root, "state", instance, name)
}

func (h *host) exists(t *testing.T, name string) bool {
	t.Helper()

	_, err := os.Stat(h.marker(name))
	switch {
	case err == nil:
		return true
	case errors.Is(err, os.ErrNotExist):
		return false
	}
	t.Fatalf("read the state marker %s: %v", name, err)
	return false
}

func (h *host) serve(t *testing.T) {
	t.Helper()

	result, err := (synthetic.LocalTarget{}).Run(context.Background(), []string{h.script, "serve", instance}, nil)
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("start the scripted component: %+v %v", result, err)
	}
}

func loadedDefinition(t *testing.T) definition.Definition {
	t.Helper()

	registry, err := definition.LoadAll(definitionDirectory, definitionSchema)
	if err != nil {
		t.Fatalf("load the synthetic definition: %v", err)
	}
	found, declared := registry.Lookup(synthetic.Identity())
	if !declared {
		t.Fatalf("the synthetic definition is not loaded at %s", synthetic.Identity())
	}
	return found
}

func observed(t *testing.T, operate func() (adapter.Observation, error)) adapter.Observation {
	t.Helper()

	found, err := operate()
	if err != nil {
		t.Fatalf("the adapter refused the operation: %v", err)
	}
	if !observation.DigestValid(found.EvidenceDigest) {
		t.Fatalf("evidence digest = %q, want 64 hex characters", found.EvidenceDigest)
	}
	return found
}

func TestTheSyntheticDefinitionIsValidAtMajorOne(t *testing.T) {
	declaration := loadedDefinition(t)

	if declaration.Identity() != synthetic.Identity() || declaration.ID != synthetic.ID {
		t.Fatalf("identity = %s, want the synthetic definition", declaration.Identity())
	}
	worker, declared := declaration.Role(role)
	if !declared {
		t.Fatalf("the definition declares no role %q", role)
	}
	if !slices.Contains(worker.Instances.Values, instance) {
		t.Fatalf("the role declares the instances %v, want %q", worker.Instances.Values, instance)
	}
	if worker.Configuration.EffectiveProbe != "synthetic_serving" {
		t.Fatalf("effective probe = %q, want the declared serving probe", worker.Configuration.EffectiveProbe)
	}
	if len(worker.HA) == 0 {
		t.Fatal("the definition declares no recovery prerequisite")
	}
	adapterRegistry, err := adapter.NewRegistry(newHost(t).adapter())
	if err != nil {
		t.Fatalf("register the synthetic adapter: %v", err)
	}
	selected, err := adapterRegistry.Select(declaration.Identity())
	if err != nil {
		t.Fatalf("select the synthetic adapter: %v", err)
	}
	if len(selected.Actions()) != 7 {
		t.Fatalf("the adapter declares %d actions, want the seven lifecycle operations", len(selected.Actions()))
	}
}

func TestTheSyntheticComponentIsNeverShipped(t *testing.T) {
	shipped, err := definition.LoadAll("../../../contracts/definitions", definitionSchema)
	if err != nil {
		t.Fatalf("load the shipped definitions: %v", err)
	}
	if _, declared := shipped.Lookup(synthetic.Identity()); declared {
		t.Fatalf("the shipped definitions carry %s", synthetic.Identity())
	}

	manifest, err := os.ReadFile("../../../contracts/distribution/distribution-manifest.json")
	if err != nil {
		t.Fatalf("read the distribution manifest: %v", err)
	}
	if bytes.Contains(manifest, []byte("\""+synthetic.ID+"\"")) {
		t.Fatal("the distribution manifest names the synthetic component")
	}
}

func TestTheSyntheticAdapterInstallsItsFilesIdempotently(t *testing.T) {
	host := newHost(t)
	selected := host.adapter()
	target := synthetic.LocalTarget{}

	first := observed(t, func() (adapter.Observation, error) { return selected.Install(context.Background(), host.request(adapter.OperationInstall, nil), target) })
	if first.Probe != effect.ProbeComponentInstalled || first.ObservedState != effect.StateInstalled || !first.Satisfies {
		t.Fatalf("install observation = %+v, want an installed component that satisfies the probe", first)
	}
	if !host.exists(t, "installed") {
		t.Fatal("install wrote no installed marker")
	}

	second := observed(t, func() (adapter.Observation, error) { return selected.Install(context.Background(), host.request(adapter.OperationInstall, nil), target) })
	if second.EvidenceDigest != first.EvidenceDigest {
		t.Fatalf("the second install rests on %q, want the first install's evidence %q", second.EvidenceDigest, first.EvidenceDigest)
	}
}

func TestConfigureRewritesOnlyWhenTheRenderedConfigurationChanges(t *testing.T) {
	host := newHost(t)
	selected := host.adapter()
	target := synthetic.LocalTarget{}
	ctx := context.Background()

	observed(t, func() (adapter.Observation, error) { return selected.Install(ctx, host.request(adapter.OperationInstall, nil), target) })
	desired := map[string]string{"listen": "18080"}

	first := observed(t, func() (adapter.Observation, error) { return selected.Configure(ctx, host.request(adapter.OperationConfigure, desired), target) })
	if first.Probe != effect.ProbeComponentConfigured || first.ObservedState != effect.StateConfigured || !first.Satisfies {
		t.Fatalf("configure observation = %+v, want a configured component", first)
	}
	content, err := os.ReadFile(host.marker("config"))
	if err != nil {
		t.Fatalf("read the rendered configuration: %v", err)
	}
	if string(content) != "listen = 18080\n" {
		t.Fatalf("rendered configuration = %q, want the adapter's desired values", content)
	}

	second := observed(t, func() (adapter.Observation, error) { return selected.Configure(ctx, host.request(adapter.OperationConfigure, desired), target) })
	third := observed(t, func() (adapter.Observation, error) { return selected.Configure(ctx, host.request(adapter.OperationConfigure, desired), target) })
	if second.EvidenceDigest != third.EvidenceDigest {
		t.Fatalf("the steady state rests on %q then %q, want the same evidence", second.EvidenceDigest, third.EvidenceDigest)
	}
	if first.EvidenceDigest == second.EvidenceDigest {
		t.Fatal("the first configure rests on the same evidence as a configuration that rewrote nothing")
	}

	changed := observed(t, func() (adapter.Observation, error) { return selected.Configure(ctx, host.request(adapter.OperationConfigure, map[string]string{"listen": "18081"}), target) })
	if changed.EvidenceDigest == second.EvidenceDigest {
		t.Fatal("a different rendered configuration rests on the unchanged evidence")
	}
}

func TestObserveReportsServingOnlyWhenTheServingMarkerIsSet(t *testing.T) {
	host := newHost(t)
	selected := host.adapter()
	target := synthetic.LocalTarget{}
	ctx := context.Background()

	stopped := observed(t, func() (adapter.Observation, error) { return selected.Observe(ctx, host.request(adapter.OperationObserve, nil), target) })
	if stopped.Probe != effect.ProbeComponentServing || stopped.ObservedState != effect.StateStopped || stopped.Satisfies {
		t.Fatalf("observe on a stopped role = %+v, want a stopped component that does not satisfy", stopped)
	}

	observed(t, func() (adapter.Observation, error) { return selected.Install(ctx, host.request(adapter.OperationInstall, nil), target) })
	installed := observed(t, func() (adapter.Observation, error) { return selected.Observe(ctx, host.request(adapter.OperationObserve, nil), target) })
	if installed.ObservedState != effect.StateStopped || installed.Satisfies {
		t.Fatalf("observe on an installed but stopped role = %+v, want it not reported healthy", installed)
	}

	host.serve(t)
	serving := observed(t, func() (adapter.Observation, error) { return selected.Observe(ctx, host.request(adapter.OperationObserve, nil), target) })
	if serving.ObservedState != effect.StateServing || !serving.Satisfies {
		t.Fatalf("observe on a serving role = %+v, want it reported serving", serving)
	}
}

func TestDrainReportsDrainedOnlyAfterTheAdmittingMarkerIsOff(t *testing.T) {
	host := newHost(t)
	selected := host.adapter()
	target := synthetic.LocalTarget{}
	ctx := context.Background()

	observed(t, func() (adapter.Observation, error) { return selected.Install(ctx, host.request(adapter.OperationInstall, nil), target) })
	host.serve(t)

	drained := observed(t, func() (adapter.Observation, error) { return selected.Drain(ctx, host.request(adapter.OperationDrain, nil), target) })
	if drained.Probe != effect.ProbeComponentDrained || drained.ObservedState != effect.StateDrained || !drained.Satisfies {
		t.Fatalf("drain observation = %+v, want a drained component", drained)
	}
	if host.exists(t, "admitting") || host.exists(t, "serving") {
		t.Fatal("drain reported drained while the instance still admits work")
	}

	after := observed(t, func() (adapter.Observation, error) { return selected.Observe(ctx, host.request(adapter.OperationObserve, nil), target) })
	if after.Satisfies {
		t.Fatalf("observe after drain = %+v, want a stopped component", after)
	}
}

func TestARefusalIsTypedAndCarriesNoObservation(t *testing.T) {
	host := newHost(t)
	selected := host.adapter()

	found, err := selected.Configure(context.Background(), host.request(adapter.OperationConfigure, map[string]string{"listen": "18080"}), synthetic.LocalTarget{})
	if err == nil {
		t.Fatalf("configure before install = %+v, want a refusal", found)
	}
	if found != (adapter.Observation{}) {
		t.Fatalf("observation = %+v, want none beside a refusal", found)
	}
	var refusal *adapter.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("error %v is not a typed refusal", err)
	}
	if refusal.Code != synthetic.CodeNotInstalled || refusal.Operation != string(adapter.OperationConfigure) || refusal.Definition != synthetic.ID {
		t.Fatalf("refusal = %+v, want the typed not_installed token for configure", refusal)
	}
}

func TestRecoveryPrerequisitesAreDeclaredByTheAdapter(t *testing.T) {
	host := newHost(t)

	prerequisites := host.adapter().RecoveryPrerequisites(host.request(adapter.OperationAdopt, nil))
	codes := make([]string, 0, len(prerequisites))
	for _, prerequisite := range prerequisites {
		if prerequisite.Description == "" {
			t.Fatalf("prerequisite %+v carries no description", prerequisite)
		}
		codes = append(codes, prerequisite.Code)
	}
	if !slices.Contains(codes, "predecessor_drained") {
		t.Fatalf("prerequisites = %v, want the declared recovery prerequisites", codes)
	}
}
