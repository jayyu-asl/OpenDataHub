package definition

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

const (
	shippedDefinitions = "../../contracts/definitions"
	shippedDefinition  = "../../contracts/definitions/zookeeper.json"
)

func TestNoDeclaredRuleRefusesTheShippedDefinition(t *testing.T) {
	var parsed Definition
	if err := json.Unmarshal(readFixture(t, shippedDefinition), &parsed); err != nil {
		t.Fatalf("decode the shipped definition: %v", err)
	}
	templates, err := templatesOf(filepath.Dir(shippedDefinition), parsed)
	if err != nil {
		t.Fatalf("read the shipped templates: %v", err)
	}
	if len(templates) == 0 {
		t.Fatal("the shipped definition declares no template")
	}

	if len(declaredRules) == 0 {
		t.Fatal("the loader declares no cross-field rule")
	}
	for index, rule := range declaredRules {
		if err := rule(parsed, templates); err != nil {
			t.Fatalf("declared rule %d refuses the shipped definition: %v", index, err)
		}
	}
}
