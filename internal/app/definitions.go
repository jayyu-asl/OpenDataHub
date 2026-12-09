package app

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
)

const (
	definitionPath = "/api/v1/components/definitions/{definition}"

	objectComponentDefinition = "component_definition"

	ReasonDefinitionUnpinned      = "definition_unpinned"
	ReasonDefinitionsNotLoaded    = "definitions_not_loaded"
	ReasonDefinitionsUnconfigured = "definitions_not_configured"

	paramDefinition = "definition"
	paramAdapter    = "adapter"
	paramMajor      = "major"
	paramRequired   = "required"
	paramPresent    = "present"
)

type DefinitionIdentity struct {
	ID    string `json:"id"`
	Major int    `json:"major"`
}

type AdapterIdentity struct {
	ID    string `json:"id"`
	Major int    `json:"major"`
}

type PinnedPair struct {
	Definition DefinitionIdentity `json:"definition"`
	Adapter    AdapterIdentity    `json:"adapter"`
}

type DefinitionPins struct {
	definitions definition.Registry
	adapters    *adapter.Registry
	pinned      distribution.Manifest
}

func NewDefinitionPins(definitions definition.Registry, adapters *adapter.Registry, pinned distribution.Manifest) *DefinitionPins {
	return &DefinitionPins{definitions: definitions, adapters: adapters, pinned: pinned}
}

func (p *DefinitionPins) Read(id string) (PinnedPair, error) {
	pin, pinned := p.pinned.Definition(id)
	if !pinned {
		return PinnedPair{}, api.Deny(api.CodeNotFound, map[string]string{
			"reason":        ReasonDefinitionUnpinned,
			paramDefinition: id,
		})
	}
	if _, loaded := p.definitions.Lookup(definition.Identity{ID: pin.ID, Major: pin.Major}); !loaded {
		return PinnedPair{}, api.Deny(api.CodeUnavailable, map[string]string{
			"reason":        ReasonDefinitionsNotLoaded,
			paramDefinition: pin.ID,
			paramMajor:      fmt.Sprint(pin.Major),
		})
	}

	if _, err := p.adapters.Select(definition.Identity{ID: pin.Adapter.ID, Major: pin.Adapter.Major}); err != nil {
		var refusal *adapter.Refusal
		if !errors.As(err, &refusal) {
			return PinnedPair{}, err
		}
		return PinnedPair{}, api.Deny(api.CodePreconditionFailed, map[string]string{
			"reason":        refusal.Code,
			paramDefinition: pin.ID,
			paramMajor:      fmt.Sprint(pin.Major),
			paramAdapter:    pin.Adapter.ID,
			paramRequired:   refusal.Params[adapter.ParamRequired],
			paramPresent:    refusal.Params[adapter.ParamPresent],
		})
	}

	return PinnedPair{
		Definition: DefinitionIdentity{ID: pin.ID, Major: pin.Major},
		Adapter:    AdapterIdentity{ID: pin.Adapter.ID, Major: pin.Adapter.Major},
	}, nil
}

func registerDefinitionPins(registry *api.Registry, service *DefinitionPins) {
	registry.Add(api.Operation{
		ID:          "getComponentDefinition",
		Method:      http.MethodGet,
		Path:        definitionPath,
		Summary:     "Read one pinned component definition and the adapter the distribution pairs it with",
		Tags:        []string{"component"},
		Grant:       api.Grant{Scope: api.ManagerScope, Verb: "read", Object: objectComponentDefinition},
		ManagerWide: true,
		Response:    PinnedPair{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				api.Fail(w, r, http.StatusServiceUnavailable, api.CodeUnavailable, map[string]string{
					"component": "definitions",
					"reason":    ReasonDefinitionsUnconfigured,
				})
				return
			}
			pair, err := service.Read(r.PathValue(paramDefinition))
			if err != nil {
				if api.FailDenial(w, r, err) {
					return
				}
				api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, pair)
		},
	})
}
