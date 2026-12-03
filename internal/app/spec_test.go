package app_test

import (
	"bytes"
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
