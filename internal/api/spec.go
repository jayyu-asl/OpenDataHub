package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/invopop/jsonschema"
)

const (
	specOpenAPI = "3.1.0"
	specTitle   = "OpenDataHub Manager API"
	specVersion = "v1"
)

type specDocument struct {
	OpenAPI string                          `json:"openapi"`
	Info    specInfo                        `json:"info"`
	Paths   map[string]map[string]specRoute `json:"paths"`
}

type specInfo struct {
	Title   string `json:"title"`
	Version string `json:"version"`
}

type specRoute struct {
	OperationID string                  `json:"operationId"`
	Summary     string                  `json:"summary"`
	Tags        []string                `json:"tags"`
	Parameters  []specParameter         `json:"parameters,omitempty"`
	RequestBody *specBody               `json:"requestBody,omitempty"`
	Responses   map[string]specResponse `json:"responses"`
}

type specParameter struct {
	Name     string             `json:"name"`
	In       string             `json:"in"`
	Required bool               `json:"required"`
	Schema   *jsonschema.Schema `json:"schema"`
}

type specBody struct {
	Required bool                   `json:"required"`
	Content  map[string]specContent `json:"content"`
}

type specContent struct {
	Schema *jsonschema.Schema `json:"schema"`
}

type specResponse struct {
	Description string                 `json:"description"`
	Content     map[string]specContent `json:"content,omitempty"`
}

func (r *Registry) Spec() ([]byte, error) {
	reflector := &jsonschema.Reflector{DoNotReference: true}
	document := specDocument{
		OpenAPI: specOpenAPI,
		Info:    specInfo{Title: specTitle, Version: specVersion},
		Paths:   map[string]map[string]specRoute{},
	}

	for _, op := range r.operations() {
		if _, ok := document.Paths[op.Path]; !ok {
			document.Paths[op.Path] = map[string]specRoute{}
		}
		document.Paths[op.Path][strings.ToLower(op.Method)] = describeOperation(reflector, op)
	}

	body, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(body, '\n'), nil
}

func describeOperation(reflector *jsonschema.Reflector, op Operation) specRoute {
	route := specRoute{
		OperationID: op.ID,
		Summary:     op.Summary,
		Tags:        op.Tags,
		Responses:   map[string]specResponse{},
	}

	for _, name := range pathParameters(op.Path) {
		route.Parameters = append(route.Parameters, specParameter{
			Name:     name,
			In:       "path",
			Required: true,
			Schema:   &jsonschema.Schema{Type: "string"},
		})
	}

	for _, query := range op.Query {
		route.Parameters = append(route.Parameters, specParameter{
			Name:     query.Name,
			In:       "query",
			Required: query.Required,
			Schema:   &jsonschema.Schema{Type: "string"},
		})
	}

	if op.Request != nil {
		route.RequestBody = &specBody{
			Required: true,
			Content:  jsonContent(schemaOf(reflector, op.Request)),
		}
	}

	ok := specResponse{Description: "ok"}
	if op.Response != nil {
		ok.Content = jsonContent(schemaOf(reflector, op.Response))
	}
	status := op.Success
	if status == 0 {
		status = http.StatusOK
	}
	route.Responses[strconv.Itoa(status)] = ok
	route.Responses["default"] = specResponse{
		Description: "error",
		Content:     jsonContent(schemaOf(reflector, ErrorEnvelope{})),
	}
	return route
}

func schemaOf(reflector *jsonschema.Reflector, sample any) *jsonschema.Schema {
	schema := reflector.Reflect(sample)
	schema.Version = ""
	schema.ID = ""
	return schema
}

func jsonContent(schema *jsonschema.Schema) map[string]specContent {
	return map[string]specContent{"application/json": {Schema: schema}}
}

func pathParameters(path string) []string {
	var names []string
	for rest := path; ; {
		open := strings.IndexByte(rest, '{')
		if open < 0 {
			return names
		}
		closing := strings.IndexByte(rest[open:], '}')
		if closing < 0 {
			return names
		}
		end := open + closing
		names = append(names, rest[open+1:end])
		rest = rest[end+1:]
	}
}
