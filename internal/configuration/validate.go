package configuration

import (
	"sort"

	"github.com/jayyu-asl/OpenDataHub/internal/definition"
)

func ValidateEntry(role definition.Role, templates Templates, layer, instance string, values map[string]string) *Refusal {
	surface := surfaceOf(role)
	rendered := renderedKeys(role, templates)

	for _, name := range sortedKeys(values) {
		key, declared := surface[name]
		if !declared {
			return &Refusal{Reason: ReasonKeyOutsideSurface, Role: role.Role, Instance: instance, Key: name, Layer: layer}
		}
		if _, bound := rendered[name]; !bound {
			return &Refusal{Reason: ReasonKeyNotRendered, Role: role.Role, Instance: instance, Key: name, Layer: layer}
		}
		if refusal := checkValue(key, values[name]); refusal != nil {
			return &Refusal{
				Reason:   refusal.reason,
				Role:     role.Role,
				Instance: instance,
				Key:      name,
				Layer:    layer,
				Params:   refusal.params,
			}
		}
	}
	return nil
}

func validateLayers(role definition.Role, templates Templates, values Values) *Refusal {
	if refusal := ValidateEntry(role, templates, LayerBaseline, "", values.Baseline); refusal != nil {
		return refusal
	}
	for _, instance := range sortedKeys(values.Overrides) {
		if refusal := ValidateEntry(role, templates, LayerOverride, instance, values.Overrides[instance]); refusal != nil {
			return refusal
		}
	}
	return nil
}

func resolve(role definition.Role, values Values, instances []Instance) ([]RenderedInstance, *Refusal) {
	placed := make(map[string]bool, len(instances))
	for _, instance := range instances {
		placed[instance.Instance] = true
	}
	for _, name := range sortedKeys(values.Overrides) {
		if !placed[name] {
			return nil, &Refusal{Reason: ReasonOverrideInstanceNotPlaced, Role: role.Role, Instance: name, Layer: LayerOverride}
		}
	}

	resolved := make([]RenderedInstance, 0, len(instances))
	for _, instance := range instances {
		merged := make(map[string]string, len(values.Baseline))
		layers := make(map[string]string, len(values.Baseline))
		for key, value := range values.Baseline {
			merged[key] = value
			layers[key] = LayerBaseline
		}
		for key, value := range values.Overrides[instance.Instance] {
			merged[key] = value
			layers[key] = LayerOverride
		}
		for _, key := range role.Configuration.Surface {
			if !key.Required {
				continue
			}
			if _, given := merged[key.Key]; !given {
				return nil, &Refusal{Reason: ReasonKeyRequired, Role: role.Role, Instance: instance.Instance, Key: key.Key}
			}
		}
		resolved = append(resolved, RenderedInstance{
			Instance: instance.Instance,
			Host:     instance.Host,
			Values:   merged,
			Layers:   layers,
		})
	}
	return resolved, nil
}

func previousResolved(role definition.Role, values Values, instances []Instance) []RenderedInstance {
	resolved := make([]RenderedInstance, 0, len(instances))
	for _, instance := range instances {
		merged := make(map[string]string, len(values.Baseline))
		layers := make(map[string]string, len(values.Baseline))
		for key, value := range values.Baseline {
			merged[key] = value
			layers[key] = LayerBaseline
		}
		for key, value := range values.Overrides[instance.Instance] {
			merged[key] = value
			layers[key] = LayerOverride
		}
		resolved = append(resolved, RenderedInstance{
			Instance: instance.Instance,
			Host:     instance.Host,
			Values:   merged,
			Layers:   layers,
		})
	}
	return resolved
}

func checkConstraints(role definition.Role, instances []RenderedInstance) *Refusal {
	for _, constraint := range role.Configuration.Constraints {
		switch constraint.Kind {
		case ConstraintDistinctOnSharedHost:
			if refusal := checkDistinctOnSharedHost(role, constraint.Keys, instances); refusal != nil {
				return refusal
			}
		default:
			return &Refusal{
				Reason: ReasonConstraintUnknown,
				Role:   role.Role,
				Params: map[string]string{ParamConstraint: constraint.Kind},
			}
		}
	}
	return nil
}

func checkDistinctOnSharedHost(role definition.Role, keys []string, instances []RenderedInstance) *Refusal {
	for _, key := range keys {
		held := map[string]map[string]string{}
		for _, instance := range instances {
			value, given := instance.Values[key]
			if !given {
				continue
			}
			if held[instance.Host] == nil {
				held[instance.Host] = map[string]string{}
			}
			if other, taken := held[instance.Host][value]; taken {
				return &Refusal{
					Reason:   ReasonValueRepeatedOnSharedHost,
					Role:     role.Role,
					Instance: instance.Instance,
					Key:      key,
					Params: map[string]string{
						ParamHost:     instance.Host,
						ParamInstance: instance.Instance,
						ParamOther:    other,
						ParamValue:    value,
					},
				}
			}
			held[instance.Host][value] = instance.Instance
		}
	}
	return nil
}

func checkPrerequisites(role definition.Role, instances []RenderedInstance) *Refusal {
	for _, declared := range role.HA {
		switch declared.Prerequisite {
		case PrerequisiteQuorumOfVoters:
			if len(instances) < quorumVoters {
				return prerequisiteRefusal(role, declared.Prerequisite)
			}
		case PrerequisiteOddVoterCount:
			if len(instances)%2 == 0 {
				return prerequisiteRefusal(role, declared.Prerequisite)
			}
		case PrerequisiteDistinctHosts:
			hosts := map[string]bool{}
			for _, instance := range instances {
				if hosts[instance.Host] {
					return prerequisiteRefusal(role, declared.Prerequisite)
				}
				hosts[instance.Host] = true
			}
		default:
			return &Refusal{
				Reason: ReasonPrerequisiteUnknown,
				Role:   role.Role,
				Params: map[string]string{ParamPrerequisite: declared.Prerequisite},
			}
		}
	}
	return nil
}

func prerequisiteRefusal(role definition.Role, prerequisite string) *Refusal {
	return &Refusal{
		Reason: ReasonPrerequisiteUnsatisfied,
		Role:   role.Role,
		Params: map[string]string{ParamPrerequisite: prerequisite},
	}
}

func sortedKeys[T any](values map[string]T) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
