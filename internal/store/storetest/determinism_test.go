package storetest_test

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestTwoFreshRunsOfTheChainProduceTheSameSchema(t *testing.T) {
	first := readSchemaFacts(t, migrateTheChain(t))
	second := readSchemaFacts(t, migrateTheChain(t))

	requireSchemaIsNotEmpty(t, first)
	requireSchemaIsNotEmpty(t, second)

	differences := first.differences(second)
	for _, kind := range slices.Sorted(maps.Keys(differences)) {
		t.Errorf("a second run of the chain produced different %s:\n%s", kind, strings.Join(differences[kind], "\n"))
	}
}
