package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
)

type document struct {
	OpenAPI string `json:"openapi"`
	Info    struct {
		Title   string `json:"title"`
		Version string `json:"version"`
	} `json:"info"`
	Paths map[string]map[string]route `json:"paths"`
}

type route struct {
	OperationID string   `json:"operationId"`
	Summary     string   `json:"summary"`
	Tags        []string `json:"tags"`
	Parameters  []struct {
		Name     string `json:"name"`
		In       string `json:"in"`
		Required bool   `json:"required"`
	} `json:"parameters"`
	RequestBody *struct {
		Required bool `json:"required"`
		Content  map[string]struct {
			Schema map[string]any `json:"schema"`
		} `json:"content"`
	} `json:"requestBody"`
	Responses map[string]struct {
		Description string `json:"description"`
		Content     map[string]struct {
			Schema map[string]any `json:"schema"`
		} `json:"content"`
	} `json:"responses"`
}

func specOf(t *testing.T, registry *api.Registry) ([]byte, document) {
	t.Helper()

	body, err := registry.Spec()
	if err != nil {
		t.Fatalf("spec: %v", err)
	}
	var parsed document
	if err := json.Unmarshal(body, &parsed); err != nil {
		t.Fatalf("parse spec: %v", err)
	}
	return body, parsed
}

func properties(t *testing.T, schema map[string]any) map[string]any {
	t.Helper()

	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema carries no properties: %v", schema)
	}
	return props
}

func TestSpecEmitsTheRegisteredOperations(t *testing.T) {
	registry := statusRegistry(t, func(context.Context) error { return nil })
	_, parsed := specOf(t, registry)

	if parsed.OpenAPI != "3.1.0" {
		t.Fatalf("openapi = %q, want 3.1.0", parsed.OpenAPI)
	}
	if parsed.Info.Title == "" || parsed.Info.Version == "" {
		t.Fatalf("info = %+v", parsed.Info)
	}

	cases := []struct {
		path string
		id   string
	}{
		{path: "/healthz", id: "getHealth"},
		{path: "/readyz", id: "getReadiness"},
		{path: "/api/v1/version", id: "getVersion"},
	}

	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			operation, ok := parsed.Paths[tc.path]["get"]
			if !ok {
				t.Fatalf("no GET %s in the document", tc.path)
			}
			if operation.OperationID != tc.id {
				t.Fatalf("operationId = %q, want %q", operation.OperationID, tc.id)
			}
			if operation.Summary == "" {
				t.Fatal("operation has no summary")
			}
			if len(operation.Tags) == 0 {
				t.Fatal("operation has no tags")
			}
		})
	}
}

func TestSpecDerivesResponseSchemasFromExportedStructs(t *testing.T) {
	registry := statusRegistry(t, func(context.Context) error { return nil })
	_, parsed := specOf(t, registry)

	versionResponse := parsed.Paths["/api/v1/version"]["get"].Responses["200"]
	for _, field := range []string{"version", "commit", "date"} {
		property, ok := properties(t, versionResponse.Content["application/json"].Schema)[field].(map[string]any)
		if !ok {
			t.Fatalf("version response carries no %q property: %v", field, versionResponse)
		}
		if property["type"] != "string" {
			t.Fatalf("%s type = %v, want string", field, property["type"])
		}
	}

	healthResponse := parsed.Paths["/healthz"]["get"].Responses["200"]
	if _, ok := properties(t, healthResponse.Content["application/json"].Schema)["status"]; !ok {
		t.Fatalf("health response carries no status property: %v", healthResponse)
	}
}

func TestSpecEmitsTheStableErrorEnvelopeAsTheCatchAllResponse(t *testing.T) {
	registry := statusRegistry(t, func(context.Context) error { return nil })
	_, parsed := specOf(t, registry)

	for _, path := range []string{"/healthz", "/readyz", "/api/v1/version"} {
		fallback, ok := parsed.Paths[path]["get"].Responses["default"]
		if !ok {
			t.Fatalf("%s has no default error response", path)
		}
		envelope := properties(t, fallback.Content["application/json"].Schema)["error"].(map[string]any)
		fields := properties(t, envelope)
		for _, field := range []string{"code", "severity", "params"} {
			if _, ok := fields[field]; !ok {
				t.Fatalf("error envelope carries no %q field: %v", field, fields)
			}
		}
	}
}

func TestSpecEmitsPathParametersAndARequestBody(t *testing.T) {
	type probeRequest struct {
		Note string `json:"note"`
	}
	type probeResponse struct {
		Accepted bool `json:"accepted"`
	}

	registry := api.NewRegistry()
	registry.Add(api.Operation{
		ID:       "postProbe",
		Method:   http.MethodPost,
		Path:     "/api/v1/operations/{operation_id}/attempts/{attempt_id}",
		Summary:  "Send a probe",
		Tags:     []string{"probe"},
		Grant:    api.Grant{Scope: "cluster:one", Verb: "write", Object: "probe"},
		Request:  probeRequest{},
		Response: probeResponse{},
		Handler:  func(http.ResponseWriter, *http.Request) {},
	})

	_, parsed := specOf(t, registry)
	operation := parsed.Paths["/api/v1/operations/{operation_id}/attempts/{attempt_id}"]["post"]

	if len(operation.Parameters) != 2 {
		t.Fatalf("parameters = %v, want two path parameters", operation.Parameters)
	}
	for index, name := range []string{"operation_id", "attempt_id"} {
		parameter := operation.Parameters[index]
		if parameter.Name != name || parameter.In != "path" || !parameter.Required {
			t.Fatalf("parameter %d = %+v, want a required path parameter %s", index, parameter, name)
		}
	}
	if operation.RequestBody == nil || !operation.RequestBody.Required {
		t.Fatalf("requestBody = %+v, want a required body", operation.RequestBody)
	}
	if _, ok := properties(t, operation.RequestBody.Content["application/json"].Schema)["note"]; !ok {
		t.Fatalf("request body schema = %v", operation.RequestBody.Content)
	}
	if _, ok := properties(t, operation.Responses["200"].Content["application/json"].Schema)["accepted"]; !ok {
		t.Fatalf("response schema = %v", operation.Responses["200"].Content)
	}
}

func TestSpecIsDeterministic(t *testing.T) {
	registry := statusRegistry(t, func(context.Context) error { return nil })

	first, err := registry.Spec()
	if err != nil {
		t.Fatalf("spec: %v", err)
	}
	second, err := registry.Spec()
	if err != nil {
		t.Fatalf("spec: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("two spec generations differ")
	}
	if !bytes.HasSuffix(first, []byte("\n")) {
		t.Fatal("the document does not end with a newline")
	}
}
