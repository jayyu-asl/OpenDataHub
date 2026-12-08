package configuration

import (
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
)

func Render(role definition.Role, templates Templates, instances []RenderedInstance) ([]RenderedFile, *Refusal) {
	files := make([]RenderedFile, 0, len(instances)*len(role.Configuration.Files))
	for _, instance := range instances {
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
			content := renderTemplate(source, instance.Values)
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

func Diff(role definition.Role, before []RenderedInstance, after []RenderedInstance) []DiffEntry {
	previous := map[string]map[string]string{}
	for _, instance := range before {
		previous[instance.Instance] = instance.Values
	}

	entries := make([]DiffEntry, 0)
	for _, instance := range after {
		for _, key := range sortedKeys(instance.Values) {
			value := instance.Values[key]
			held, existed := previous[instance.Instance][key]
			if existed && held == value {
				continue
			}
			entries = append(entries, DiffEntry{
				Instance: instance.Instance,
				Host:     instance.Host,
				Key:      key,
				Layer:    instance.Layers[key],
				Before:   held,
				After:    value,
			})
		}
	}
	return entries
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

	diff := Diff(role, previousResolved(role, previous, instances), resolved)
	if len(diff) == 0 {
		return Computed{}, &Refusal{Reason: ReasonNoChange, Role: role.Role}
	}
	return Computed{Instances: resolved, Files: files, Diff: diff}, nil
}
