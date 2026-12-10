package adapter_test

import (
	"context"
	"errors"
	"os/exec"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/observation"
)

const evidenceDigest = "523d1c67e933216e5a8fd8cfdef903d9f0a06696e80e4d5b07aa7d0600bda22c"

var zookeeper = definition.Identity{ID: "zookeeper", Major: 1}

type fakeTarget struct {
	argv   []string
	stdin  []byte
	result adapter.Result
}

func (t *fakeTarget) Run(ctx context.Context, argv []string, stdin []byte) (adapter.Result, error) {
	t.argv = argv
	t.stdin = stdin
	return t.result, nil
}

type fakeAdapter struct {
	identity    definition.Identity
	actions     []adapter.Action
	argv        []string
	stdin       []byte
	observation adapter.Observation
	refusal     error
	request     adapter.Request
}

func newFake() *fakeAdapter {
	return &fakeAdapter{
		identity: zookeeper,
		actions:  lifecycleActions(),
		argv:     []string{"/usr/bin/systemctl", "is-active", "zookeeper-voter@zk1.service"},
		stdin:    []byte("root=/opt/odh/zookeeper/conf\nmaxClientCnxns=60\n"),
		observation: adapter.Observation{
			Operation:      string(adapter.OperationObserve),
			Probe:          effect.ProbeUnitActive,
			ObservedState:  effect.StateActive,
			Satisfies:      true,
			EvidenceDigest: evidenceDigest,
		},
	}
}

func lifecycleActions() []adapter.Action {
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

func (f *fakeAdapter) Identity() definition.Identity { return f.identity }

func (f *fakeAdapter) Actions() []adapter.Action { return f.actions }

func (f *fakeAdapter) execute(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	f.request = request
	if _, err := target.Run(ctx, f.argv, f.stdin); err != nil {
		return adapter.Observation{}, err
	}
	if f.refusal != nil {
		return adapter.Observation{}, f.refusal
	}
	return f.observation, nil
}

func (f *fakeAdapter) Install(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	return f.execute(ctx, request, target)
}

func (f *fakeAdapter) Configure(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	return f.execute(ctx, request, target)
}

func (f *fakeAdapter) Observe(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	return f.execute(ctx, request, target)
}

func (f *fakeAdapter) Drain(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	return f.execute(ctx, request, target)
}

func (f *fakeAdapter) Change(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	return f.execute(ctx, request, target)
}

func (f *fakeAdapter) Adopt(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	return f.execute(ctx, request, target)
}

func (f *fakeAdapter) Offboard(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	return f.execute(ctx, request, target)
}

func (f *fakeAdapter) RecoveryPrerequisites(request adapter.Request) []adapter.Prerequisite {
	return []adapter.Prerequisite{{Code: "quorum_survives", Description: "the remaining voters still form a quorum"}}
}

func zookeeperRequest() adapter.Request {
	return adapter.Request{
		Definition: zookeeper,
		Service:    "zookeeper",
		Role:       "zookeeper-voter",
		Instance:   "zk1",
		Operation:  adapter.OperationObserve,
		Desired:    map[string]string{"clientPort": "2181"},
		Observed:   effect.StateInactive,
	}
}

func TestAnAdapterReturnsTheObservationItReadThroughTheTarget(t *testing.T) {
	fake := newFake()
	target := &fakeTarget{result: adapter.Result{ExitCode: 0, Stdout: effect.StateActive}}

	registry, err := adapter.NewRegistry(fake)
	if err != nil {
		t.Fatalf("build the registry: %v", err)
	}
	selected, err := registry.Select(zookeeper)
	if err != nil {
		t.Fatalf("select the adapter: %v", err)
	}

	found, err := selected.Observe(context.Background(), zookeeperRequest(), target)
	if err != nil {
		t.Fatalf("observe through the adapter: %v", err)
	}
	if !sameObservation(found, fake.observation) {
		t.Fatalf("observation = %+v, want the adapter's own reading %+v", found, fake.observation)
	}
	if found.Satisfies != fake.observation.Satisfies {
		t.Fatalf("satisfies = %v, want the adapter's reading carried unchanged", found.Satisfies)
	}
	if !observation.DigestValid(found.EvidenceDigest) {
		t.Fatalf("evidence digest = %q, want the sha256 the adapter reported", found.EvidenceDigest)
	}
	if !slices.Equal(target.argv, fake.argv) || string(target.stdin) != string(fake.stdin) {
		t.Fatalf("target ran %q with %q, want the adapter's own command", target.argv, target.stdin)
	}
	want := zookeeperRequest()
	if fake.request.Definition != want.Definition || fake.request.Service != want.Service ||
		fake.request.Role != want.Role || fake.request.Instance != want.Instance ||
		fake.request.Operation != want.Operation || fake.request.Observed != want.Observed ||
		!reflect.DeepEqual(fake.request.Desired, want.Desired) {
		t.Fatalf("request = %+v, want the typed request carried to the adapter", fake.request)
	}
}

func TestARefusalIsTypedAndCarriesNoObservation(t *testing.T) {
	fake := newFake()
	fake.refusal = &adapter.Refusal{
		Code:       "precondition_unsatisfied",
		Definition: "zookeeper",
		Operation:  string(adapter.OperationDrain),
		Field:      "quorum_survives",
		Detail:     "two of three voters",
	}

	registry, err := adapter.NewRegistry(fake)
	if err != nil {
		t.Fatalf("build the registry: %v", err)
	}
	selected, err := registry.Select(zookeeper)
	if err != nil {
		t.Fatalf("select the adapter: %v", err)
	}

	var refusal error = fake.refusal
	found, err := selected.Drain(context.Background(), zookeeperRequest(), &fakeTarget{})
	if err == nil {
		t.Fatalf("drain = %+v, want the adapter's refusal", found)
	}
	if !sameObservation(found, adapter.Observation{}) {
		t.Fatalf("observation = %+v, want none beside a refusal", found)
	}
	var typed *adapter.Refusal
	if !errors.As(err, &typed) {
		t.Fatalf("error %v is not a typed refusal", err)
	}
	if !errors.As(refusal, &typed) {
		t.Fatal("a refusal is not usable as an error value")
	}
	if typed.Code != "precondition_unsatisfied" || typed.Definition != "zookeeper" ||
		typed.Operation != string(adapter.OperationDrain) || typed.Field != "quorum_survives" || typed.Detail != "two of three voters" {
		t.Fatalf("refusal = %+v, want the adapter's own fields", typed)
	}
	if typed.Error() == "" {
		t.Fatal("a refusal renders no text for the log")
	}
}

func TestTheAdapterCarriesTheSameObservationTypeAsTheOperationRecord(t *testing.T) {
	if reflect.TypeOf(adapter.Observation{}) != reflect.TypeOf(observation.Observation{}) {
		t.Fatal("the adapter carries its own observation type rather than the record's")
	}

	fields := make([]string, 0, 8)
	typed := reflect.TypeOf(adapter.Observation{})
	for index := 0; index < typed.NumField(); index++ {
		fields = append(fields, typed.Field(index).Name)
	}
	sort.Strings(fields)
	if want := []string{"ActuatorState", "CommandDigest", "EvidenceDigest", "ExitStatus", "ObservedState", "Operation", "Probe", "Satisfies", "Stderr", "StderrTruncated", "Stdout", "StdoutTruncated"}; !slices.Equal(fields, want) {
		t.Fatalf("observation fields = %v, want exactly %v: the command's own answer, no success flag, no terminal state", fields, want)
	}
}

func TestTheAdapterInterfaceHasNoSuccessFlagNoTerminalStateAndNoRetry(t *testing.T) {
	contract := reflect.TypeOf((*adapter.Adapter)(nil)).Elem()

	methods := make([]string, 0, 10)
	for index := 0; index < contract.NumMethod(); index++ {
		methods = append(methods, contract.Method(index).Name)
	}
	sort.Strings(methods)
	if want := []string{"Actions", "Adopt", "Change", "Configure", "Drain", "Identity", "Install", "Observe", "Offboard", "RecoveryPrerequisites"}; !slices.Equal(methods, want) {
		t.Fatalf("adapter methods = %v, want exactly %v", methods, want)
	}

	contextType := reflect.TypeOf((*context.Context)(nil)).Elem()
	requestType := reflect.TypeOf(adapter.Request{})
	targetType := reflect.TypeOf((*adapter.Target)(nil)).Elem()
	observationType := reflect.TypeOf(adapter.Observation{})
	errorType := reflect.TypeOf((*error)(nil)).Elem()

	for _, operation := range []string{"Install", "Configure", "Observe", "Drain", "Change", "Adopt", "Offboard"} {
		method, found := contract.MethodByName(operation)
		if !found {
			t.Fatalf("%s is not part of the adapter contract", operation)
		}
		signature := method.Type
		if signature.NumIn() != 3 || signature.In(0) != contextType || signature.In(1) != requestType || signature.In(2) != targetType {
			t.Fatalf("%s = %v, want (context.Context, Request, Target)", operation, signature)
		}
		if signature.NumOut() != 2 || signature.Out(0) != observationType || signature.Out(1) != errorType {
			t.Fatalf("%s = %v, want (Observation, error) and nothing else", operation, signature)
		}
	}

	target := reflect.TypeOf((*adapter.Target)(nil)).Elem()
	if target.NumMethod() != 1 {
		t.Fatalf("target methods = %d, want Run as the only execution surface", target.NumMethod())
	}
	run, found := target.MethodByName("Run")
	if !found {
		t.Fatal("the target has no Run method")
	}
	stdinType := reflect.TypeOf([]byte(nil))
	argvType := reflect.TypeOf([]string(nil))
	resultType := reflect.TypeOf(adapter.Result{})
	signature := run.Type
	if signature.NumIn() != 3 || signature.In(0) != contextType || signature.In(1) != argvType || signature.In(2) != stdinType {
		t.Fatalf("target Run = %v, want (context.Context, []string, []byte)", signature)
	}
	if signature.NumOut() != 2 || signature.Out(0) != resultType || signature.Out(1) != errorType {
		t.Fatalf("target Run = %v, want (Result, error)", signature)
	}
}

func TestTheAdapterPackageReachesNeitherTheStoreNorTheAttemptNorTheOperationLayer(t *testing.T) {
	output, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("list the package dependencies: %v", err)
	}

	reached := map[string]bool{}
	for _, dependency := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		reached[dependency] = true
	}
	for _, forbidden := range []string{
		"github.com/jayyu-asl/OpenDataHub/internal/store",
		"github.com/jayyu-asl/OpenDataHub/internal/attempt",
		"github.com/jayyu-asl/OpenDataHub/internal/operation",
	} {
		if reached[forbidden] {
			t.Fatalf("internal/adapter imports %s, want no route to management state", forbidden)
		}
	}
	if !reached["github.com/jayyu-asl/OpenDataHub/internal/observation"] {
		t.Fatal("internal/adapter does not carry the operation record's observation type")
	}
}

func sameObservation(left, right adapter.Observation) bool {
	return left.Operation == right.Operation && left.Probe == right.Probe && left.ObservedState == right.ObservedState &&
		left.Satisfies == right.Satisfies && left.EvidenceDigest == right.EvidenceDigest &&
		left.ActuatorState == right.ActuatorState && left.CommandDigest == right.CommandDigest &&
		left.ExitStatus == right.ExitStatus && string(left.Stdout) == string(right.Stdout) &&
		string(left.Stderr) == string(right.Stderr) && left.StdoutTruncated == right.StdoutTruncated &&
		left.StderrTruncated == right.StderrTruncated
}
