package definition

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	documentSuffix = ".json"
	schemaSuffix   = ".schema.json"
)

type Registry struct {
	definitions []Definition
	byIdentity  map[Identity]Definition
}

func Load(dir, schemaPath string) (Registry, error) {
	schemaSource, err := os.ReadFile(schemaPath)
	if err != nil {
		return Registry{}, refuse(CodeUnreadable, "", schemaPath, nil)
	}
	schema, err := compileSchema(schemaSource)
	if err != nil {
		return Registry{}, refuse(CodeSchema, "", filepath.Base(schemaPath), map[string]string{ParamKeyword: "compile"})
	}

	names, err := documentsIn(dir)
	if err != nil {
		return Registry{}, err
	}

	registry := Registry{byIdentity: make(map[Identity]Definition, len(names))}
	for _, name := range names {
		source, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return Registry{}, refuse(CodeUnreadable, strings.TrimSuffix(name, documentSuffix), name, nil)
		}
		parsed, err := parse(schema, source, func(parsed Definition) (templateSources, error) {
			return templatesOf(dir, parsed)
		})
		if err != nil {
			return Registry{}, named(err, strings.TrimSuffix(name, documentSuffix))
		}
		identity := parsed.Identity()
		if _, declared := registry.byIdentity[identity]; declared {
			return Registry{}, refuse(CodeDuplicate, identity.ID, name, map[string]string{ParamPresent: fmt.Sprint(identity.Major)})
		}
		registry.byIdentity[identity] = parsed
		registry.definitions = append(registry.definitions, parsed)
	}
	return registry, nil
}

func documentsIn(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, refuse(CodeUnreadable, "", dir, nil)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if !strings.HasSuffix(entry.Name(), documentSuffix) || strings.HasSuffix(entry.Name(), schemaSuffix) {
			continue
		}
		names = append(names, entry.Name())
	}
	if len(names) == 0 {
		return nil, refuse(CodeNoDefinitions, "", dir, nil)
	}
	sort.Strings(names)
	return names, nil
}

func named(err error, name string) error {
	refusal, ok := err.(*Refusal)
	if !ok {
		return err
	}
	if refusal.Definition != "" {
		return refusal
	}
	return &Refusal{Code: refusal.Code, Definition: name, Field: refusal.Field, Params: refusal.Params}
}

func (r Registry) Len() int {
	return len(r.definitions)
}

func (r Registry) All() []Definition {
	all := make([]Definition, len(r.definitions))
	copy(all, r.definitions)
	return all
}

func (r Registry) Lookup(identity Identity) (Definition, bool) {
	found, declared := r.byIdentity[identity]
	return found, declared
}

func (r Registry) Select(identity Identity) (Definition, error) {
	if found, declared := r.Lookup(identity); declared {
		return found, nil
	}

	params := map[string]string{ParamRequired: fmt.Sprint(identity.Major)}
	for known := range r.byIdentity {
		if known.ID == identity.ID {
			params[ParamPresent] = fmt.Sprint(known.Major)
			break
		}
	}
	return Definition{}, refuse(CodeUnknownDefinition, identity.ID, "", params)
}
