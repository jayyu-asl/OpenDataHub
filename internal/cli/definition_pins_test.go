package cli_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
)

type admittingAuthorizer struct{}

func (admittingAuthorizer) Authorize(context.Context, *http.Request, api.Operation) (api.Principal, error) {
	return api.Principal{Identity: "operator@example", Effective: "operator@example", Scope: api.ManagerScope}, nil
}

func TestTheGeneratedCommandCallsTheDefinitionRoute(t *testing.T) {
	server := httptest.NewServer(app.Registry(app.Dependencies{Definitions: pinnedDefinitions(t)}).Handler(admittingAuthorizer{}))
	defer server.Close()

	stdout, _, err := execute(t, "getComponentDefinition", "--server", server.URL, "--definition", "zookeeper", "--json")
	if err == nil {
		t.Fatalf("the command read a definition whose adapter this Manager does not carry: %s", stdout)
	}
	if !strings.Contains(err.Error(), "412") {
		t.Fatalf("err = %v, want the Manager's typed refusal", err)
	}

	var envelope struct {
		Error struct {
			Code   string            `json:"code"`
			Params map[string]string `json:"params"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
		t.Fatalf("the command printed %q, which is not the refusal envelope: %v", stdout, err)
	}
	if envelope.Error.Code != api.CodePreconditionFailed {
		t.Fatalf("code = %q, want %q", envelope.Error.Code, api.CodePreconditionFailed)
	}
	params := envelope.Error.Params
	if params["reason"] != adapter.CodeAdapterNotFound || params["definition"] != "zookeeper" || params["adapter"] != "zookeeper" {
		t.Fatalf("params = %v, want the refused pair named", params)
	}
	if params["required"] != "1" || params["present"] != "" {
		t.Fatalf("params = %v, want the required adapter major and no present major", params)
	}
}

func pinnedDefinitions(t *testing.T) *app.DefinitionPins {
	t.Helper()

	pinned, err := distribution.Load("../../contracts/distribution/distribution-manifest.json", "../../contracts/distribution/distribution-manifest.schema.json")
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}
	registry, err := definition.LoadPinned("../../contracts/definitions", "../../contracts/definitions/definition.schema.json", pinned)
	if err != nil {
		t.Fatalf("load the pinned definitions: %v", err)
	}
	adapters, err := adapter.NewRegistry()
	if err != nil {
		t.Fatalf("build the adapter registry: %v", err)
	}
	return app.NewDefinitionPins(registry, adapters, pinned)
}
