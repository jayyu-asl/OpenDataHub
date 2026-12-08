package configuration

import (
	"fmt"

	"github.com/jayyu-asl/OpenDataHub/internal/definition"
)

func Render(role definition.Role, templates Templates, instances []RenderedInstance) ([]RenderedFile, *Refusal) {
	files := make([]RenderedFile, 0, len(instances)*len(role.Configuration.Files))
	rendered := renderedKeys(role, templates)
	for _, instance := range instances {
		additions, refusal := unmodelledNativeKeys(role, rendered, instance)
		if refusal != nil {
			return nil, refusal
		}
		for _, declared := range role.Configuration.Files {
			source, readable := templates[declared.Template]
			if !readable {
				return nil, &Refusal{
					Reason:   ReasonTemplateUnreadable,
					Role:     role.Role,
					Instance: instance.Instance,
					Params:   map[string]string{ParamTemplate: declared.Template},
				}
			}
			content := renderTemplate(source, instance.Values, additions)
			files = append(files, RenderedFile{
				Instance: instance.Instance,
				Host:     instance.Host,
				Path:     declared.Path,
				Mode:     declared.Mode,
				Owner:    declared.Owner,
				Group:    declared.Group,
				Digest:   digestOf(content),
				Content:  content,
			})
		}
	}
	return files, nil
}

func Diff(instances []Instance, before Values, after Values) []DiffEntry {
	entries := make([]DiffEntry, 0)
	for _, instance := range instances {
		keys := map[string]bool{}
		for _, values := range []Values{before, after} {
			for _, layer := range []map[string]map[string]string{values.Overrides, values.Native} {
				for key := range layer[instance.Instance] {
					keys[key] = true
				}
			}
			for key := range values.Baseline {
				keys[key] = true
			}
		}
		for _, key := range sortedKeys(keys) {
			afterValue, afterLayer := layerValue(after, instance.Instance, key)
			beforeValue, _ := layerValue(before, instance.Instance, key)
			if beforeValue == afterValue {
				continue
			}
			entries = append(entries, DiffEntry{
				Instance: instance.Instance,
				Host:     instance.Host,
				Key:      key,
				Layer:    afterLayer,
				Before:   beforeValue,
				After:    afterValue,
				Baseline: after.Baseline[key],
				Override: after.Overrides[instance.Instance][key],
				Native:   after.Native[instance.Instance][key],
			})
		}
	}
	return entries
}

func layerValue(values Values, instance string, key string) (string, string) {
	if value, given := values.Native[instance][key]; given {
		return value, LayerNative
	}
	if value, given := values.Overrides[instance][key]; given {
		return value, LayerOverride
	}
	if value, given := values.Baseline[key]; given {
		return value, LayerBaseline
	}
	return "", ""
}

func Compute(role definition.Role, templates Templates, instances []Instance, previous Values, next Values) (Computed, *Refusal) {
	if refusal := validateLayers(role, templates, next); refusal != nil {
		return Computed{}, refusal
	}
	if len(instances) == 0 {
		return Computed{}, &Refusal{Reason: ReasonRoleNotPlaced, Role: role.Role}
	}

	resolved, refusal := resolve(role, next, instances)
	if refusal != nil {
		return Computed{}, refusal
	}
	if refusal := checkConstraints(role, resolved); refusal != nil {
		return Computed{}, refusal
	}
	if refusal := checkPrerequisites(role, resolved); refusal != nil {
		return Computed{}, refusal
	}

	files, refusal := Render(role, templates, resolved)
	if refusal != nil {
		return Computed{}, refusal
	}

	diff := Diff(instances, previous, next)
	if len(diff) == 0 {
		return Computed{}, &Refusal{Reason: ReasonNoChange, Role: role.Role}
	}
	return Computed{Instances: resolved, Files: files, Diff: diff}, nil
}

func unmodelledNativeKeys(role definition.Role, rendered map[string]string, instance RenderedInstance) ([]string, *Refusal) {
	additions := make([]string, 0)
	for _, key := range sortedKeys(instance.Values) {
		if instance.Layers[key] != LayerNative || rendered[key] != "" {
			continue
		}
		additions = append(additions, key)
	}
	if len(additions) == 0 {
		return nil, nil
	}
	if len(role.Configuration.Files) != 1 {
		return nil, &Refusal{
			Reason:   ReasonNativeKeyAmbiguousFile,
			Role:     role.Role,
			Instance: instance.Instance,
			Key:      additions[0],
			Layer:    LayerNative,
			Params:   map[string]string{ParamTemplate: fmt.Sprint(len(role.Configuration.Files))},
		}
	}
	return additions, nil
}
