package storetest_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

func TestACloneAgreesWithAFreshlyMigratedDatabaseExceptForDatabaseLevelSettingsAndGrants(t *testing.T) {
	reference := migrateTheChain(t)
	applyDatabaseLevelFacts(t, reference)

	clone := storetest.Fresh(t, store.EnginePostgres)

	cloneFacts := readSchemaFacts(t, clone)
	referenceFacts := readSchemaFacts(t, reference)
	requireSchemaIsNotEmpty(t, cloneFacts)
	requireSchemaIsNotEmpty(t, referenceFacts)

	differences := cloneFacts.differences(referenceFacts)
	for _, kind := range schemaKinds {
		if lines := differences[kind]; len(lines) > 0 {
			t.Errorf("the %s of the clone and of a freshly migrated database disagree:\n%s", kind, strings.Join(lines, "\n"))
		}
	}

	for _, kind := range []string{"setting", "grant"} {
		if !slices.Equal(cloneFacts[kind], []string{"-"}) {
			t.Errorf("the clone carries the database-level %s %v, want no database-level %s at all", kind, cloneFacts[kind], kind)
		}
		if slices.Equal(referenceFacts[kind], []string{"-"}) {
			t.Errorf("the freshly migrated database carries no database-level %s either, so the boundary this test names is not exercised", kind)
		}
	}
}

func applyDatabaseLevelFacts(t *testing.T, db *store.DB) {
	t.Helper()

	name := currentDatabase(t, db)
	for _, statement := range []string{
		"ALTER DATABASE " + name + " SET work_mem = '8MB'",
		"GRANT CONNECT ON DATABASE " + name + " TO CURRENT_USER",
	} {
		if _, err := db.SQL().ExecContext(context.Background(), statement); err != nil {
			t.Fatalf("apply the database-level fact %q: %v", statement, err)
		}
	}
}

func currentDatabase(t *testing.T, db *store.DB) string {
	t.Helper()

	var name string
	if err := db.SQL().QueryRowContext(context.Background(), "SELECT current_database()").Scan(&name); err != nil {
		t.Fatalf("read the connected database name: %v", err)
	}
	return name
}
