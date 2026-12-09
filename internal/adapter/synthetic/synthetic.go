package synthetic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
)

const (
	ID      = "synthetic"
	Version = definition.SupportedMajor

	Executable = "bin/synthetic-component"

	CodeTargetRefused  = "target_refused"
	CodeNotInstalled   = "not_installed"
	CodeNotConfigured  = "not_configured"
	CodeStillServing   = "still_serving"
	CodeStillAdmitting = "still_admitting"
	CodeUnknownVerb    = "unknown_verb"

	verbInstall   = "install"
	verbConfigure = "configure"
	verbObserve   = "observe"
	verbDrain     = "drain"
	verbChange    = "change"
	verbAdopt     = "adopt"
	verbOffboard  = "offboard"

	configSeparator = " = "
)

type Options struct {
	Root string
}

type Adapter struct {
	root string
}

func Identity() definition.Identity {
	return definition.Identity{ID: ID, Major: Version}
}

func New(opts Options) *Adapter {
	return &Adapter{root: strings.TrimSuffix(opts.Root, "/")}
}

func (a *Adapter) Identity() definition.Identity {
	return Identity()
}

func (a *Adapter) Actions() []adapter.Action {
	return []adapter.Action{
		{Operation: adapter.OperationInstall, Probe: effect.ProbeComponentInstalled, DesiredState: effect.StateInstalled, EffectClass: effect.EffectSafelyRetransmittable},
		{Operation: adapter.OperationConfigure, Probe: effect.ProbeComponentConfigured, DesiredState: effect.StateConfigured, EffectClass: effect.EffectObserveFirst},
		{Operation: adapter.OperationObserve, Probe: effect.ProbeComponentServing, DesiredState: effect.StateServing, EffectClass: effect.EffectSafelyRetransmittable},
		{Operation: adapter.OperationDrain, Probe: effect.ProbeComponentDrained, DesiredState: effect.StateDrained, EffectClass: effect.EffectObserveFirst},
		{Operation: adapter.OperationChange, Probe: effect.ProbeComponentServing, DesiredState: effect.StateServing, EffectClass: effect.EffectObserveFirst},
		{Operation: adapter.OperationAdopt, Probe: effect.ProbeComponentServing, DesiredState: effect.StateServing, EffectClass: effect.EffectObserveFirst},
		{Operation: adapter.OperationOffboard, Probe: effect.ProbeComponentInstalled, DesiredState: effect.StateAbsent, EffectClass: effect.EffectNonRetryable},
	}
}

func (a *Adapter) Install(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	return a.execute(ctx, request, target, adapter.OperationInstall, verbInstall, nil)
}

func (a *Adapter) Configure(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	return a.execute(ctx, request, target, adapter.OperationConfigure, verbConfigure, rendered(request.Desired))
}

func (a *Adapter) Observe(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	return a.execute(ctx, request, target, adapter.OperationObserve, verbObserve, nil)
}

func (a *Adapter) Drain(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	return a.execute(ctx, request, target, adapter.OperationDrain, verbDrain, nil)
}

func (a *Adapter) Change(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	return a.execute(ctx, request, target, adapter.OperationChange, verbChange, rendered(request.Desired))
}

func (a *Adapter) Adopt(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	return a.execute(ctx, request, target, adapter.OperationAdopt, verbAdopt, nil)
}

func (a *Adapter) Offboard(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	return a.execute(ctx, request, target, adapter.OperationOffboard, verbOffboard, nil)
}

func (a *Adapter) RecoveryPrerequisites(request adapter.Request) []adapter.Prerequisite {
	return []adapter.Prerequisite{
		{Code: "state_dir_retained", Description: "the instance's state directory survives the loss of the Manager"},
		{Code: "predecessor_drained", Description: "the replaced instance reports drained before the successor is adopted"},
	}
}

func (a *Adapter) execute(ctx context.Context, request adapter.Request, target adapter.Target, operation adapter.Operation, verb string, stdin []byte) (adapter.Observation, error) {
	action, declared := a.action(operation)
	if !declared {
		return adapter.Observation{}, &adapter.Refusal{
			Code:       CodeUnknownVerb,
			Definition: request.Service,
			Operation:  string(operation),
			Field:      "actions",
			Detail:     verb,
		}
	}

	argv := []string{a.root + "/" + Executable, verb, request.Instance}
	result, err := target.Run(ctx, argv, stdin)
	if err != nil {
		return adapter.Observation{}, &adapter.Refusal{
			Code:       CodeTargetRefused,
			Definition: request.Service,
			Operation:  string(operation),
			Field:      strings.Join(argv, " "),
			Detail:     err.Error(),
		}
	}
	if result.ExitCode != 0 {
		return adapter.Observation{}, &adapter.Refusal{
			Code:       refusalCode(result.Stderr),
			Definition: request.Service,
			Operation:  string(operation),
			Field:      strings.Join(argv, " "),
			Detail:     strings.TrimSpace(result.Stderr),
		}
	}

	observed := observedState(action, result.Stdout)
	return adapter.Observation{
		Operation:      string(operation),
		Probe:          action.Probe,
		ObservedState:  observed,
		Satisfies:      effect.Satisfies(action.Probe, action.DesiredState, observed),
		EvidenceDigest: evidenceDigest(action.Probe, observed, result),
	}, nil
}

func (a *Adapter) action(operation adapter.Operation) (adapter.Action, bool) {
	for _, declared := range a.Actions() {
		if declared.Operation == operation {
			return declared, true
		}
	}
	return adapter.Action{}, false
}

func observedState(action adapter.Action, stdout string) string {
	token := firstToken(stdout)
	switch action.Probe {
	case effect.ProbeComponentInstalled:
		if token == effect.StateAbsent {
			return effect.StateAbsent
		}
		return effect.StateInstalled
	case effect.ProbeComponentConfigured:
		switch token {
		case effect.StateConfigured, "unchanged":
			return effect.StateConfigured
		}
		return effect.StateUnconfigured
	case effect.ProbeComponentServing:
		if token == effect.StateServing {
			return effect.StateServing
		}
		return effect.StateStopped
	case effect.ProbeComponentDrained:
		if token == effect.StateDrained {
			return effect.StateDrained
		}
		return effect.StateAdmitting
	}
	return token
}

func refusalCode(stderr string) string {
	token := firstToken(stderr)
	switch token {
	case CodeNotInstalled, CodeNotConfigured, CodeStillServing, CodeStillAdmitting, CodeUnknownVerb:
		return token
	}
	return CodeTargetRefused
}

func firstToken(text string) string {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func rendered(desired map[string]string) []byte {
	if len(desired) == 0 {
		return nil
	}
	keys := make([]string, 0, len(desired))
	for key := range desired {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	lines := make([]string, 0, len(keys)+1)
	for _, key := range keys {
		lines = append(lines, key+configSeparator+desired[key])
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

func evidenceDigest(probe, observed string, result adapter.Result) string {
	encoded := strings.Join([]string{probe, observed, strings.TrimSpace(result.Stdout), strings.TrimSpace(result.Stderr)}, "\n")
	sum := sha256.Sum256([]byte(encoded))
	return hex.EncodeToString(sum[:])
}
