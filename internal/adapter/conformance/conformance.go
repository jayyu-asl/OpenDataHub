package conformance

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/observation"
)

const (
	SubstrateScripted  = "scripted"
	SubstrateContainer = "container"
)

const (
	RuleFixture        = "fixture_supplied"
	RuleAddressable    = "instance_addressed"
	RuleIdentity       = "identity"
	RuleEffectClass    = "effect_class_declared"
	RuleNativeActuator = "native_actuator_literal"
	RulePrerequisites  = "recovery_prerequisites_declared"
	RuleRefusalTyped   = "refusal_typed"
	RuleInstall        = "install_idempotent"
	RuleConfigure      = "configure_idempotent"
	RuleProbe          = "probe_truthful"
	RuleChange         = "change_detects_and_reobserves"
	RuleDrain          = "drain_withdraws_before_reporting"
)

const unchangedConfigureAttempts = 3

type Fixture interface {
	Substrate() string
	Desired(role, instance string, variant int) map[string]string
	Start(ctx context.Context, declaration definition.Definition, role definition.Role, instance string) error
}

type report struct {
	declaration definition.Definition
	role        string
	instance    string
	substrate   string
	failures    []string
	record      []string
}

func Run(t *testing.T, selected adapter.Adapter, declaration definition.Definition, target adapter.Target) {
	t.Helper()

	state := &report{declaration: declaration}
	run(state, selected, declaration, target)
	for _, line := range state.record {
		t.Logf("%s", line)
	}
	if len(state.failures) > 0 {
		t.Fatalf("%s", strings.Join(state.failures, "\n"))
	}
}

func run(state *report, selected adapter.Adapter, declaration definition.Definition, target adapter.Target) {
	fixture, supplied := target.(Fixture)
	if !supplied {
		state.fail(RuleFixture, "start",
			"the target cannot bring an instance up, so the suite would prove nothing; supply a target that implements conformance.Fixture")
		return
	}
	state.substrate = fixture.Substrate()

	role, instance, addressed := addressable(declaration)
	if !addressed {
		state.fail(RuleAddressable, "install",
			"the definition declares no fixed instance for any role, so no instance can be addressed")
		return
	}
	state.role, state.instance = role.Role, instance

	recorder := &recording{target: target}
	if !state.checkIdentity(selected) {
		return
	}
	if !state.checkActions(selected) {
		return
	}
	if !state.checkActuators() {
		return
	}
	if !state.checkPrerequisites(selected) {
		return
	}
	if !state.checkRefusal(selected, recorder, fixture) {
		return
	}
	if !state.checkInstall(selected, recorder) {
		return
	}
	steady, installed := state.checkConfigure(selected, recorder, fixture)
	if !installed {
		return
	}
	if !state.checkNotServing(selected, recorder) {
		return
	}
	if err := fixture.Start(context.Background(), declaration, role, instance); err != nil {
		state.fail(RuleProbe, "observe", "the substrate could not make %s/%s serve: %v", role.Role, instance, err)
		return
	}
	if !state.checkServing(selected, recorder) {
		return
	}
	if !state.checkChange(selected, recorder, fixture, steady) {
		return
	}
	state.checkDrain(selected, recorder)
}

func (r *report) fail(rule, operation, format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf("adapter %s operation %s rule %s: %s",
		r.declaration.Identity(), operation, rule, fmt.Sprintf(format, args...)))
}

func (r *report) pass(rule, operation string) {
	r.record = append(r.record, fmt.Sprintf("pair=%s operation=%s rule=%s substrate=%s verdict=passed",
		r.declaration.Identity(), operation, rule, r.substrate))
}

func (r *report) request(operation adapter.Operation, desired map[string]string) adapter.Request {
	return adapter.Request{
		Definition: r.declaration.Identity(),
		Service:    r.declaration.ID,
		Role:       r.role,
		Instance:   r.instance,
		Operation:  operation,
		Desired:    desired,
	}
}

func (r *report) action(selected adapter.Adapter, operation adapter.Operation) (adapter.Action, error) {
	found := make([]adapter.Action, 0, 1)
	for _, action := range selected.Actions() {
		if action.Operation == operation {
			found = append(found, action)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return adapter.Action{}, fmt.Errorf("the adapter declares no action for %s", operation)
	}
	return adapter.Action{}, fmt.Errorf("the adapter declares %d actions for %s", len(found), operation)
}

func (r *report) checkIdentity(selected adapter.Adapter) bool {
	found := selected.Identity()
	declared := r.declaration.Adapter
	if found.Major != r.declaration.SchemaVersion || found.ID != declared.ID || found.Major != declared.Major {
		r.fail(RuleIdentity, "identity",
			"the adapter is %s, but the definition is at major %d and declares the adapter %s@%d",
			found, r.declaration.SchemaVersion, declared.ID, declared.Major)
		return false
	}
	r.pass(RuleIdentity, "identity")
	return true
}

func (r *report) checkActions(selected adapter.Adapter) bool {
	for _, operation := range adapter.Operations() {
		action, err := r.action(selected, operation)
		if err != nil {
			r.fail(RuleEffectClass, string(operation), "%v", err)
			return false
		}
		if !classKnown(action.EffectClass) {
			r.fail(RuleEffectClass, string(operation),
				"the action declares the effect class %q, want one of %s, %s, %s",
				action.EffectClass, effect.EffectSafelyRetransmittable, effect.EffectObserveFirst, effect.EffectNonRetryable)
			return false
		}
		if action.Probe == "" || action.DesiredState == "" {
			r.fail(RuleEffectClass, string(operation),
				"the action declares probe=%q desired_state=%q, want both", action.Probe, action.DesiredState)
			return false
		}
	}
	for _, operation := range adapter.Operations() {
		action, _ := r.action(selected, operation)
		if !componentProbe(action.Probe) {
			r.fail(RuleProbe, string(operation),
				"the action declares the probe %q; a component action reads the component, not the unit state",
				action.Probe)
			return false
		}
	}
	r.pass(RuleEffectClass, "actions")
	return true
}

func (r *report) checkActuators() bool {
	declared := 0
	for _, role := range r.declaration.Roles {
		for _, action := range role.Actions {
			declared++
			if !effect.Literal(action.ID) {
				r.fail(RuleNativeActuator, action.ID, "the action id is not a literal token")
				return false
			}
			if !classKnown(action.EffectClass) {
				r.fail(RuleNativeActuator, action.ID, "the action declares no known effect class: %q", action.EffectClass)
				return false
			}
			if len(action.Instances) == 0 {
				r.fail(RuleNativeActuator, action.ID, "the action declares no instance")
				return false
			}
			for _, instance := range action.Instances {
				if !declaredInstance(role, instance) {
					r.fail(RuleNativeActuator, action.ID,
						"the action addresses the instance %q, which the role %s does not declare", instance, role.Role)
					return false
				}
			}
			if !literalExecutable(action.Actuator.Executable) {
				r.fail(RuleNativeActuator, action.ID,
					"the actuator executable %q is not a literal path under the payload", action.Actuator.Executable)
				return false
			}
			for _, argument := range action.Actuator.Arguments {
				literal := strings.ReplaceAll(argument, "{instance}", action.Instances[0])
				if !literalArgument(literal) {
					r.fail(RuleNativeActuator, action.ID,
						"the actuator argument %q is not a literal token, so the action cannot resolve to one actuator unit",
						argument)
					return false
				}
			}
			if action.Actuator.User != role.Account.Name {
				r.fail(RuleNativeActuator, action.ID,
					"the actuator runs as %q, but the role account is %q", action.Actuator.User, role.Account.Name)
				return false
			}
		}
	}
	r.pass(RuleNativeActuator, fmt.Sprintf("%d-actions", declared))
	return true
}

func (r *report) checkPrerequisites(selected adapter.Adapter) bool {
	declared := selected.RecoveryPrerequisites(r.request(adapter.OperationAdopt, nil))
	if len(declared) == 0 {
		r.fail(RulePrerequisites, string(adapter.OperationAdopt),
			"the adapter declares no recovery prerequisite, so a recovery cannot be prepared")
		return false
	}
	seen := make(map[string]struct{}, len(declared))
	for _, prerequisite := range declared {
		if !effect.Literal(prerequisite.Code) {
			r.fail(RulePrerequisites, string(adapter.OperationAdopt),
				"the prerequisite code %q is not a literal token", prerequisite.Code)
			return false
		}
		if strings.TrimSpace(prerequisite.Description) == "" {
			r.fail(RulePrerequisites, string(adapter.OperationAdopt),
				"the prerequisite %q carries no description", prerequisite.Code)
			return false
		}
		if _, twice := seen[prerequisite.Code]; twice {
			r.fail(RulePrerequisites, string(adapter.OperationAdopt),
				"the prerequisite %q is declared twice", prerequisite.Code)
			return false
		}
		seen[prerequisite.Code] = struct{}{}
	}
	r.pass(RulePrerequisites, string(adapter.OperationAdopt))
	return true
}

func (r *report) checkRefusal(selected adapter.Adapter, target adapter.Target, fixture Fixture) bool {
	read, err := selected.Configure(context.Background(),
		r.request(adapter.OperationConfigure, fixture.Desired(r.role, r.instance, 0)), target)
	refusal, typed := asRefusal(err)
	if err == nil {
		r.fail(RuleRefusalTyped, string(adapter.OperationConfigure),
			"configure before install returned the observation %+v, want a refusal", read)
		return false
	}
	if !typed {
		r.fail(RuleRefusalTyped, string(adapter.OperationConfigure),
			"configure before install failed with %v, which is not a typed refusal", err)
		return false
	}
	if !effect.Literal(refusal.Code) {
		r.fail(RuleRefusalTyped, string(adapter.OperationConfigure),
			"the refusal code %q is not a stable literal token", refusal.Code)
		return false
	}
	if refusal.Operation != string(adapter.OperationConfigure) || refusal.Definition != r.declaration.ID {
		r.fail(RuleRefusalTyped, string(adapter.OperationConfigure),
			"the refusal names %s/%s, want %s/%s",
			refusal.Definition, refusal.Operation, r.declaration.ID, adapter.OperationConfigure)
		return false
	}
	if !emptyObservation(read) {
		r.fail(RuleRefusalTyped, string(adapter.OperationConfigure),
			"the refusal carries the observation %+v, want none", read)
		return false
	}
	r.pass(RuleRefusalTyped, string(adapter.OperationConfigure))
	return true
}

func emptyObservation(read adapter.Observation) bool {
	return read.Operation == "" && read.Probe == "" && read.ObservedState == "" && !read.Satisfies &&
		read.EvidenceDigest == "" && read.ActuatorState == "" && read.CommandDigest == "" &&
		read.ExitStatus == 0 && len(read.Stdout) == 0 && len(read.Stderr) == 0 &&
		!read.StdoutTruncated && !read.StderrTruncated
}

func (r *report) checkInstall(selected adapter.Adapter, target adapter.Target) bool {
	action, err := r.action(selected, adapter.OperationInstall)
	if err != nil {
		r.fail(RuleInstall, string(adapter.OperationInstall), "%v", err)
		return false
	}
	first, ok := r.read(RuleInstall, adapter.OperationInstall, action, "the first install",
		collect(selected.Install(context.Background(), r.request(adapter.OperationInstall, nil), target)))
	if !ok {
		return false
	}
	if first.ObservedState != action.DesiredState {
		r.fail(RuleInstall, string(adapter.OperationInstall),
			"the first install reported %q, want the declared %q", first.ObservedState, action.DesiredState)
		return false
	}
	second, ok := r.read(RuleInstall, adapter.OperationInstall, action, "the second install",
		collect(selected.Install(context.Background(), r.request(adapter.OperationInstall, nil), target)))
	if !ok {
		return false
	}
	if second.ObservedState != effect.StateUnchanged &&
		(second.ObservedState != first.ObservedState || second.EvidenceDigest != first.EvidenceDigest) {
		r.fail(RuleInstall, string(adapter.OperationInstall),
			"the second install reported %q with the evidence %s, where the first reported %q with %s; an idempotent install either reports %q or rests on the evidence it already holds",
			second.ObservedState, second.EvidenceDigest, first.ObservedState, first.EvidenceDigest, effect.StateUnchanged)
		return false
	}
	r.pass(RuleInstall, string(adapter.OperationInstall))
	return true
}

func (r *report) checkConfigure(selected adapter.Adapter, target adapter.Target, fixture Fixture) (string, bool) {
	action, err := r.action(selected, adapter.OperationConfigure)
	if err != nil {
		r.fail(RuleConfigure, string(adapter.OperationConfigure), "%v", err)
		return "", false
	}
	desired := fixture.Desired(r.role, r.instance, 0)
	if len(desired) == 0 {
		r.fail(RuleConfigure, string(adapter.OperationConfigure),
			"the substrate supplies no desired state, so configure cannot be proven")
		return "", false
	}

	steady := ""
	for attempt := range unchangedConfigureAttempts {
		read, ok := r.read(RuleConfigure, adapter.OperationConfigure, action,
			fmt.Sprintf("configure attempt %d", attempt+1),
			collect(selected.Configure(context.Background(), r.request(adapter.OperationConfigure, desired), target)))
		if !ok {
			return "", false
		}
		if read.ObservedState != action.DesiredState {
			r.fail(RuleConfigure, string(adapter.OperationConfigure),
				"configure attempt %d reported %q, want the declared %q", attempt+1, read.ObservedState, action.DesiredState)
			return "", false
		}
		if attempt > 1 && read.EvidenceDigest != steady {
			r.fail(RuleConfigure, string(adapter.OperationConfigure),
				"configure attempt %d rests on the evidence %s, where the same desired state rested on %s at attempt %d; a repeated configure must change nothing",
				attempt+1, read.EvidenceDigest, steady, attempt)
			return "", false
		}
		steady = read.EvidenceDigest
	}
	r.pass(RuleConfigure, string(adapter.OperationConfigure))
	return steady, true
}

func (r *report) checkNotServing(selected adapter.Adapter, target *recording) bool {
	action, err := r.action(selected, adapter.OperationObserve)
	if err != nil {
		r.fail(RuleProbe, string(adapter.OperationObserve), "%v", err)
		return false
	}
	target.reset()
	read, ok := r.read(RuleProbe, adapter.OperationObserve, action, "observe before the instance serves",
		collect(selected.Observe(context.Background(), r.request(adapter.OperationObserve, nil), target)))
	if !ok {
		return false
	}
	issued := target.commands()
	if len(issued) == 0 {
		r.fail(RuleProbe, string(adapter.OperationObserve),
			"observe issued no command, so its reading rests on nothing the target said")
		return false
	}
	only := true
	for _, command := range issued {
		if !unitStateQuery(command) {
			only = false
			break
		}
	}
	if only {
		r.fail(RuleProbe, string(adapter.OperationObserve),
			"observe read only the unit state (%s), which cannot tell a serving component from an installed one",
			strings.Join(issued, "; "))
		return false
	}
	if read.Satisfies {
		r.fail(RuleProbe, string(adapter.OperationObserve),
			"observe reported %q and satisfied the probe while %s/%s was installed and had never served",
			read.ObservedState, r.role, r.instance)
		return false
	}
	return true
}

func (r *report) checkServing(selected adapter.Adapter, target *recording) bool {
	action, err := r.action(selected, adapter.OperationObserve)
	if err != nil {
		r.fail(RuleProbe, string(adapter.OperationObserve), "%v", err)
		return false
	}
	read, ok := r.read(RuleProbe, adapter.OperationObserve, action, "observe while the instance serves",
		collect(selected.Observe(context.Background(), r.request(adapter.OperationObserve, nil), target)))
	if !ok {
		return false
	}
	if !read.Satisfies || read.ObservedState != action.DesiredState {
		r.fail(RuleProbe, string(adapter.OperationObserve),
			"observe reported %q and satisfied=%t while %s/%s serves, want %q and a satisfied probe",
			read.ObservedState, read.Satisfies, r.role, r.instance, action.DesiredState)
		return false
	}
	r.pass(RuleProbe, string(adapter.OperationObserve))
	return true
}

func (r *report) checkChange(selected adapter.Adapter, target adapter.Target, fixture Fixture, steady string) bool {
	action, err := r.action(selected, adapter.OperationChange)
	if err != nil {
		r.fail(RuleChange, string(adapter.OperationChange), "%v", err)
		return false
	}
	desired := fixture.Desired(r.role, r.instance, 1)
	if len(desired) == 0 || sameDesired(desired, fixture.Desired(r.role, r.instance, 0)) {
		r.fail(RuleChange, string(adapter.OperationChange),
			"the substrate supplies the same desired state for both variants, so change cannot be proven")
		return false
	}

	changed, ok := r.read(RuleChange, adapter.OperationChange, action, "change to a different desired state",
		collect(selected.Change(context.Background(), r.request(adapter.OperationChange, desired), target)))
	if !ok {
		return false
	}
	if changed.ObservedState != action.DesiredState {
		r.fail(RuleChange, string(adapter.OperationChange),
			"change reported %q, want the declared %q", changed.ObservedState, action.DesiredState)
		return false
	}
	if changed.EvidenceDigest == steady {
		r.fail(RuleChange, string(adapter.OperationChange),
			"change rests on the evidence %s, the same evidence the previous desired state rested on, so it did not detect the difference",
			steady)
		return false
	}

	again, ok := r.read(RuleChange, adapter.OperationChange, action, "change to the desired state already in place",
		collect(selected.Change(context.Background(), r.request(adapter.OperationChange, desired), target)))
	if !ok {
		return false
	}
	if again.EvidenceDigest != changed.EvidenceDigest {
		r.fail(RuleChange, string(adapter.OperationChange),
			"change to the desired state already in place rests on the evidence %s, where the first change rested on %s; a change with nothing to change must rest on the evidence it holds",
			again.EvidenceDigest, changed.EvidenceDigest)
		return false
	}

	observe, err := r.action(selected, adapter.OperationObserve)
	if err != nil {
		r.fail(RuleChange, string(adapter.OperationChange), "%v", err)
		return false
	}
	read, ok := r.read(RuleChange, adapter.OperationObserve, observe, "observe after the change",
		collect(selected.Observe(context.Background(), r.request(adapter.OperationObserve, nil), target)))
	if !ok {
		return false
	}
	if !read.Satisfies || read.ObservedState != observe.DesiredState {
		r.fail(RuleChange, string(adapter.OperationObserve),
			"observe after the change reported %q and satisfied=%t, want %q and a satisfied probe",
			read.ObservedState, read.Satisfies, observe.DesiredState)
		return false
	}
	r.pass(RuleChange, string(adapter.OperationChange))
	return true
}

func (r *report) checkDrain(selected adapter.Adapter, target *recording) bool {
	action, err := r.action(selected, adapter.OperationDrain)
	if err != nil {
		r.fail(RuleDrain, string(adapter.OperationDrain), "%v", err)
		return false
	}
	observe, err := r.action(selected, adapter.OperationObserve)
	if err != nil {
		r.fail(RuleDrain, string(adapter.OperationDrain), "%v", err)
		return false
	}

	target.reset()
	drained, ok := r.read(RuleDrain, adapter.OperationDrain, action, "drain",
		collect(selected.Drain(context.Background(), r.request(adapter.OperationDrain, nil), target)))
	if !ok {
		return false
	}
	issued := target.commands()
	if len(issued) == 0 {
		r.fail(RuleDrain, string(adapter.OperationDrain),
			"drain reported %q without issuing a command to withdraw the instance", drained.ObservedState)
		return false
	}
	if drained.ObservedState != action.DesiredState {
		r.fail(RuleDrain, string(adapter.OperationDrain),
			"drain reported %q, want the declared %q", drained.ObservedState, action.DesiredState)
		return false
	}

	after, ok := r.read(RuleDrain, adapter.OperationObserve, observe, "observe after the drain",
		collect(selected.Observe(context.Background(), r.request(adapter.OperationObserve, nil), target)))
	if !ok {
		return false
	}
	if after.Satisfies {
		r.fail(RuleDrain, string(adapter.OperationDrain),
			"observe after the drain reported %q and still satisfied the serving probe: drain reported drained before the instance stopped admitting work (drain issued %s)",
			after.ObservedState, strings.Join(issued, "; "))
		return false
	}
	r.pass(RuleDrain, string(adapter.OperationDrain))
	return true
}

type reading struct {
	found adapter.Observation
	err   error
}

func collect(found adapter.Observation, err error) reading {
	return reading{found: found, err: err}
}

func (r *report) read(rule string, operation adapter.Operation, action adapter.Action, what string, collected reading) (adapter.Observation, bool) {
	found := collected.found
	if collected.err != nil {
		r.fail(rule, string(operation), "%s was refused: %v", what, collected.err)
		return found, false
	}
	if found.Operation != string(operation) {
		r.fail(rule, string(operation),
			"%s reported the operation %q, want %q", what, found.Operation, operation)
		return found, false
	}
	if found.Probe != action.Probe {
		r.fail(rule, string(operation),
			"%s reported the probe %q, want the declared %q", what, found.Probe, action.Probe)
		return found, false
	}
	if !componentState(found.ObservedState) {
		r.fail(rule, string(operation),
			"%s reported the state %q, which is not a component state", what, found.ObservedState)
		return found, false
	}
	if !observation.DigestValid(found.EvidenceDigest) {
		r.fail(rule, string(operation),
			"%s rests on the evidence %q, want 64 hex characters", what, found.EvidenceDigest)
		return found, false
	}
	if found.Satisfies != effect.Satisfies(found.Probe, action.DesiredState, found.ObservedState) {
		r.fail(rule, string(operation),
			"%s reported satisfies=%t for %s=%s, which the declared probe %s and desired state %q do not bear out",
			what, found.Satisfies, found.Probe, found.ObservedState, found.Probe, action.DesiredState)
		return found, false
	}
	return found, true
}

type recording struct {
	target adapter.Target
	issued []string
}

func (r *recording) Run(ctx context.Context, argv []string, stdin []byte) (adapter.Result, error) {
	r.issued = append(r.issued, strings.Join(argv, " "))
	return r.target.Run(ctx, argv, stdin)
}

func (r *recording) reset() {
	r.issued = nil
}

func (r *recording) commands() []string {
	commands := make([]string, len(r.issued))
	copy(commands, r.issued)
	return commands
}

func addressable(declaration definition.Definition) (definition.Role, string, bool) {
	for _, role := range declaration.Roles {
		if role.Instances.Kind != definition.InstancesFixed || len(role.Instances.Values) == 0 {
			continue
		}
		return role, role.Instances.Values[0], true
	}
	return definition.Role{}, "", false
}

func declaredInstance(role definition.Role, instance string) bool {
	for _, declared := range role.Instances.Values {
		if declared == instance {
			return true
		}
	}
	return false
}

func classKnown(class string) bool {
	switch class {
	case effect.EffectSafelyRetransmittable, effect.EffectObserveFirst, effect.EffectNonRetryable:
		return true
	}
	return false
}

func componentProbe(probe string) bool {
	switch probe {
	case effect.ProbeComponentInstalled, effect.ProbeComponentConfigured, effect.ProbeComponentServing,
		effect.ProbeComponentDrained:
		return true
	}
	return false
}

func componentState(state string) bool {
	switch state {
	case effect.StateInstalled, effect.StateConfigured, effect.StateServing,
		effect.StateStopped, effect.StateDrained, effect.StateAdmitting, effect.StateUnchanged, effect.StateUnconfigured:
		return true
	}
	return false
}

func literalExecutable(path string) bool {
	if path == "" || strings.HasPrefix(path, "/") || strings.Contains(path, "..") {
		return false
	}
	for _, segment := range strings.Split(path, "/") {
		if !effect.Literal(segment) {
			return false
		}
	}
	return true
}

func literalArgument(argument string) bool {
	if argument == "" || strings.Contains(argument, "..") {
		return false
	}
	for _, char := range argument {
		switch char {
		case '\'', '"', '`', '$', ';', '&', '|', '<', '>', '(', ')', '{', '}', '\\', '*', '?', '~', ' ', '\t':
			return false
		}
	}
	return true
}

func unitStateQuery(command string) bool {
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return false
	}
	for _, field := range fields {
		switch {
		case strings.HasSuffix(field, "systemctl"):
			return true
		case strings.HasSuffix(field, "systemd-run"):
			return true
		}
	}
	return false
}

func asRefusal(err error) (*adapter.Refusal, bool) {
	var refusal *adapter.Refusal
	if errors.As(err, &refusal) {
		return refusal, true
	}
	return nil, false
}

func sameDesired(left, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		if right[key] != value {
			return false
		}
	}
	return true
}
