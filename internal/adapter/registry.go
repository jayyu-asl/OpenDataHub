package adapter

import (
	"fmt"

	"github.com/jayyu-asl/OpenDataHub/internal/definition"
)

type Registry struct {
	adapters   []Adapter
	byIdentity map[definition.Identity]Adapter
}

func NewRegistry(adapters ...Adapter) (*Registry, error) {
	registry := &Registry{
		adapters:   make([]Adapter, 0, len(adapters)),
		byIdentity: make(map[definition.Identity]Adapter, len(adapters)),
	}
	for _, candidate := range adapters {
		identity := candidate.Identity()
		if _, declared := registry.byIdentity[identity]; declared {
			return nil, &Refusal{
				Code:       CodeDuplicateAdapter,
				Definition: identity.ID,
				Field:      "identity",
				Detail:     identity.String(),
			}
		}
		if err := declaredActions(identity, candidate.Actions()); err != nil {
			return nil, err
		}
		registry.byIdentity[identity] = candidate
		registry.adapters = append(registry.adapters, candidate)
	}
	return registry, nil
}

func (r *Registry) Select(identity definition.Identity) (Adapter, error) {
	if found, declared := r.byIdentity[identity]; declared {
		return found, nil
	}

	detail := "required=" + fmt.Sprint(identity.Major)
	params := map[string]string{ParamRequired: fmt.Sprint(identity.Major), ParamPresent: ""}
	for _, known := range r.adapters {
		if known.Identity().ID == identity.ID {
			detail += " present=" + fmt.Sprint(known.Identity().Major)
			params[ParamPresent] = fmt.Sprint(known.Identity().Major)
			break
		}
	}
	return nil, &Refusal{
		Code:       CodeAdapterNotFound,
		Definition: identity.ID,
		Field:      "major",
		Detail:     detail,
		Params:     params,
	}
}

func (r *Registry) Len() int {
	return len(r.adapters)
}

func declaredActions(identity definition.Identity, actions []Action) error {
	declared := make(map[Operation]struct{}, len(actions))
	for _, action := range actions {
		if _, twice := declared[action.Operation]; twice {
			return &Refusal{
				Code:       CodeEffectClassMissing,
				Definition: identity.ID,
				Operation:  string(action.Operation),
				Field:      "actions",
				Detail:     "duplicate",
			}
		}
		declared[action.Operation] = struct{}{}
		if !effectClassKnown(action.EffectClass) {
			return &Refusal{
				Code:       CodeEffectClassMissing,
				Definition: identity.ID,
				Operation:  string(action.Operation),
				Field:      "effect_class",
				Detail:     action.EffectClass,
			}
		}
	}
	for _, operation := range lifecycleOperations {
		if _, found := declared[operation]; !found {
			return &Refusal{
				Code:       CodeEffectClassMissing,
				Definition: identity.ID,
				Operation:  string(operation),
				Field:      "actions",
				Detail:     "missing",
			}
		}
	}
	return nil
}
