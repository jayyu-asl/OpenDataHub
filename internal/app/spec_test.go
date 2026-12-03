package app_test

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/app"
)

func TestSpecMatchesTheCheckedInContract(t *testing.T) {
	generated, err := app.Spec()
	if err != nil {
		t.Fatalf("generate the document: %v", err)
	}

	checkedIn, err := os.ReadFile("../../contracts/openapi/openapi.json")
	if err != nil {
		t.Fatalf("read the checked-in contract: %v", err)
	}

	if !bytes.Equal(generated, checkedIn) {
		t.Fatalf("contracts/openapi/openapi.json is out of date: run go run ./cmd/openapi-gen")
	}
}

type statusDocument struct {
	Paths map[string]map[string]struct {
		Responses map[string]json.RawMessage `json:"responses"`
	} `json:"paths"`
}

func TestDocumentedSuccessStatuses(t *testing.T) {
	generated, err := app.Spec()
	if err != nil {
		t.Fatalf("generate the document: %v", err)
	}

	var parsed statusDocument
	if err := json.Unmarshal(generated, &parsed); err != nil {
		t.Fatalf("parse the document: %v", err)
	}

	cases := []struct {
		path   string
		method string
		status string
	}{
		{"/api/v1/session", "post", "201"},
		{"/api/v1/tokens", "post", "201"},
		{"/api/v1/bootstrap", "post", "201"},
		{"/api/v1/version", "get", "200"},
	}

	for _, tc := range cases {
		methods, ok := parsed.Paths[tc.path]
		if !ok {
			t.Fatalf("%s is missing from the document", tc.path)
		}
		route, ok := methods[tc.method]
		if !ok {
			t.Fatalf("%s %s is missing from the document", tc.method, tc.path)
		}
		if _, ok := route.Responses[tc.status]; !ok {
			t.Fatalf("%s %s does not document %s", tc.method, tc.path, tc.status)
		}
	}
}
