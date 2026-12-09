package conformance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter/synthetic"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
)

type planted struct {
	adapter.Adapter
	install  func(context.Context, adapter.Request, adapter.Target) (adapter.Observation, error)
	observe  func(context.Context, adapter.Request, adapter.Target) (adapter.Observation, error)
	drain    func(context.Context, adapter.Request, adapter.Target) (adapter.Observation, error)
	rewrites int
}

func (p *planted) Install(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	if p.install == nil {
		return p.Adapter.Install(ctx, request, target)
	}
	return p.install(ctx, request, target)
}

func (p *planted) Observe(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	if p.observe == nil {
		return p.Adapter.Observe(ctx, request, target)
	}
	return p.observe(ctx, request, target)
}

func (p *planted) Drain(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
	if p.drain == nil {
		return p.Adapter.Drain(ctx, request, target)
	}
	return p.drain(ctx, request, target)
}

type watching struct {
	scriptedPoint
	unitState string
}

func (w watching) Run(ctx context.Context, argv []string, stdin []byte) (adapter.Result, error) {
	for _, field := range argv {
		if strings.HasSuffix(field, "systemctl") {
			return adapter.Result{Stdout: w.unitState + "\n"}, nil
		}
	}
	return w.scriptedPoint.Run(ctx, argv, stdin)
}

type defect struct {
	name      string
	rule      string
	operation adapter.Operation
	fragment  string
	adapter   func(*testing.T, adapter.Adapter, definition.Definition) adapter.Adapter
	target    func(*testing.T, scriptedPoint, definition.Definition) adapter.Target
}

func actionOf(selected adapter.Adapter, operation adapter.Operation) adapter.Action {
	for _, action := range selected.Actions() {
		if action.Operation == operation {
			return action
		}
	}
	return adapter.Action{}
}

func digested(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:])
}

func plantedDefects() []defect {
	return []defect{
		{
			name:      "an install that is not idempotent",
			rule:      RuleInstall,
			operation: adapter.OperationInstall,
			fragment:  "idempotent install",
			adapter: func(t *testing.T, inner adapter.Adapter, declaration definition.Definition) adapter.Adapter {
				p := &planted{Adapter: inner}
				p.install = func(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
					found, err := inner.Install(ctx, request, target)
					if err != nil {
						return found, err
					}
					p.rewrites++
					found.EvidenceDigest = digested(found.EvidenceDigest, fmt.Sprint(p.rewrites))
					return found, nil
				}
				return p
			},
			target: func(t *testing.T, point scriptedPoint, declaration definition.Definition) adapter.Target {
				return point
			},
		},
		{
			name:      "a probe that reports healthy from unit state alone",
			rule:      RuleProbe,
			operation: adapter.OperationObserve,
			fragment:  "never served",
			adapter: func(t *testing.T, inner adapter.Adapter, declaration definition.Definition) adapter.Adapter {
				action := actionOf(inner, adapter.OperationObserve)
				p := &planted{Adapter: inner}
				p.observe = func(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
					installed, err := target.Run(ctx, []string{"true"}, nil)
					if err != nil {
						return adapter.Observation{}, err
					}
					unit, err := target.Run(ctx, []string{"systemctl", "is-active", request.Role + "-" + request.Instance + ".service"}, nil)
					if err != nil {
						return adapter.Observation{}, err
					}
					observed := effect.StateStopped
					if strings.Contains(unit.Stdout, effect.StateActive) {
						observed = action.DesiredState
					}
					return adapter.Observation{
						Operation:      string(adapter.OperationObserve),
						Probe:          action.Probe,
						ObservedState:  observed,
						Satisfies:      effect.Satisfies(action.Probe, action.DesiredState, observed),
						EvidenceDigest: digested(installed.Stdout, unit.Stdout),
					}, nil
				}
				return p
			},
			target: func(t *testing.T, point scriptedPoint, declaration definition.Definition) adapter.Target {
				return watching{scriptedPoint: point, unitState: effect.StateActive}
			},
		},
		{
			name:      "a drain that reports drained before admitting stops",
			rule:      RuleDrain,
			operation: adapter.OperationDrain,
			fragment:  "before the instance stopped admitting work",
			adapter: func(t *testing.T, inner adapter.Adapter, declaration definition.Definition) adapter.Adapter {
				action := actionOf(inner, adapter.OperationDrain)
				p := &planted{Adapter: inner}
				p.drain = func(ctx context.Context, request adapter.Request, target adapter.Target) (adapter.Observation, error) {
					if _, err := target.Run(ctx, []string{"true"}, nil); err != nil {
						return adapter.Observation{}, err
					}
					return adapter.Observation{
						Operation:      string(adapter.OperationDrain),
						Probe:          action.Probe,
						ObservedState:  effect.StateDrained,
						Satisfies:      true,
						EvidenceDigest: digested(request.Instance, effect.StateDrained),
					}, nil
				}
				return p
			},
			target: func(t *testing.T, point scriptedPoint, declaration definition.Definition) adapter.Target {
				return point
			},
		},
	}
}

func TestTheSuiteTurnsRedOnAPlantedDefect(t *testing.T) {
	for _, defect := range plantedDefects() {
		t.Run(defect.name, func(t *testing.T) {
			registry := loadedDefinitions(t, syntheticDirectory)
			declaration, declared := registry.Lookup(synthetic.Identity())
			if !declared {
				t.Fatalf("the scripted definitions carry no %s", synthetic.Identity())
			}
			point := newScriptedPoint(t)
			inner := synthetic.New(synthetic.Options{Root: point.root + "/payload"})

			state := &report{declaration: declaration}
			run(state, defect.adapter(t, inner, declaration), declaration, defect.target(t, point, declaration))

			if len(state.failures) != 1 {
				t.Fatalf("the suite reported %v, want the single first failure", state.failures)
			}
			prefix := fmt.Sprintf("adapter %s operation %s rule %s: ", declaration.Identity(), defect.operation, defect.rule)
			if !strings.HasPrefix(state.failures[0], prefix) {
				t.Fatalf("failure = %q, want the adapter, the operation and the rule: %q", state.failures[0], prefix)
			}
			if !strings.Contains(state.failures[0], defect.fragment) {
				t.Fatalf("failure = %q, want the observed fact %q", state.failures[0], defect.fragment)
			}
			if !strings.Contains(state.substrate, SubstrateScripted) {
				t.Fatalf("substrate = %q, want the planted defect to run on a scripted substrate", state.substrate)
			}
			t.Logf("%s", state.failures[0])
		})
	}
}

func TestTheSuitePassesTheSyntheticFixedPointOnAScriptedSubstrate(t *testing.T) {
	registry := loadedDefinitions(t, syntheticDirectory)
	declaration, declared := registry.Lookup(synthetic.Identity())
	if !declared {
		t.Fatalf("the scripted definitions carry no %s", synthetic.Identity())
	}
	point := newScriptedPoint(t)

	state := &report{declaration: declaration}
	run(state, synthetic.New(synthetic.Options{Root: point.root + "/payload"}), declaration, point)
	for _, line := range state.record {
		t.Logf("%s", line)
	}
	if len(state.failures) > 0 {
		t.Fatalf("%s", strings.Join(state.failures, "\n"))
	}
	if state.substrate != SubstrateScripted {
		t.Fatalf("substrate = %q, want the scripted one", state.substrate)
	}
	if len(state.record) != 10 {
		t.Fatalf("the suite recorded %d rules, want every rule of the suite:\n%s", len(state.record), strings.Join(state.record, "\n"))
	}
}
