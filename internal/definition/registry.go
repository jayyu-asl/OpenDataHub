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

func LoadAll(dir, schemaPath string) (Registry, error) {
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
		return Registry{}, refuse(CodeUnreadable, "", dir, nil)
	}
	registry := Registry{byIdentity: make(map[Identity]Definition, len(names))}
	for _, name := range names {
		source, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return Registry{}, refuse(CodeUnreadable, "", name, nil)
		}
		parsed, err := parse(schema, source, func(document Definition) (templateSources, error) {
			return templatesOf(dir, document)
		})
		if err != nil {
			return Registry{}, named(err, name)
		}
		registry.byIdentity[parsed.Identity()] = parsed
		registry.definitions = append(registry.definitions, parsed)
	}
	return registry, nil
}

func documentsIn(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, documentSuffix) || strings.HasSuffix(name, schemaSuffix) {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func LoadPinned(dir, schemaPath string, pinned Pinned) (Registry, error) {
	pins := pinned.DefinitionPins()
	if len(pins) == 0 {
		return Registry{}, refuse(CodeNoDefinitions, "", dir, nil)
	}
	schemaSource, err := os.ReadFile(schemaPath)
	if err != nil {
		return Registry{}, refuse(CodeUnreadable, "", schemaPath, nil)
	}
	schema, err := compileSchema(schemaSource)
	if err != nil {
		return Registry{}, refuse(CodeSchema, "", filepath.Base(schemaPath), map[string]string{ParamKeyword: "compile"})
	}

	pins = append([]Pin(nil), pins...)
	sort.Slice(pins, func(first, second int) bool { return pins[first].ID < pins[second].ID })

	registry := Registry{byIdentity: make(map[Identity]Definition, len(pins))}
	for _, pin := range pins {
		name := pin.ID + documentSuffix
		source, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return Registry{}, refuse(CodeDocumentMissing, pin.ID, name, map[string]string{ParamRequired: fmt.Sprint(pin.Major)})
		}
		if err := pinned.VerifyDocument(pin.ID, source); err != nil {
			return Registry{}, err
		}
		parsed, err := parse(schema, source, func(document Definition) (templateSources, error) {
			return templatesOf(dir, document)
		})
		if err != nil {
			return Registry{}, named(err, pin.ID)
		}
		if err := pinnedIdentity(pin, parsed); err != nil {
			return Registry{}, err
		}
		registry.byIdentity[parsed.Identity()] = parsed
		registry.definitions = append(registry.definitions, parsed)
	}
	return registry, nil
}

func pinnedIdentity(pin Pin, parsed Definition) error {
	identity := parsed.Identity()
	if identity.ID != pin.ID {
		return refuse(CodePinMismatch, pin.ID, "id", map[string]string{ParamRequired: pin.ID, ParamPresent: identity.ID})
	}
	if identity.Major != pin.Major {
		return refuse(CodePinMismatch, pin.ID, "schema_version", map[string]string{
			ParamRequired: fmt.Sprint(pin.Major),
			ParamPresent:  fmt.Sprint(identity.Major),
		})
	}
	if parsed.Adapter.ID != pin.Adapter.ID {
		return refuse(CodeAdapterPinMismatch, pin.ID, "adapter.id", map[string]string{
			ParamRequired: pin.Adapter.ID,
			ParamPresent:  parsed.Adapter.ID,
		})
	}
	if parsed.Adapter.Major != pin.Adapter.Major {
		return refuse(CodeAdapterPinMismatch, pin.ID, "adapter.major", map[string]string{
			ParamRequired: fmt.Sprint(pin.Adapter.Major),
			ParamPresent:  fmt.Sprint(parsed.Adapter.Major),
		})
	}
	return nil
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
