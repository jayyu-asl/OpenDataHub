package storetest_test

import (
	"context"
	"slices"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

type schemaFacts map[string][]string

var schemaKinds = []string{"table", "column", "index", "constraint", "sequence"}

var schemaQueries = []struct {
	kind  string
	query string
}{
	{"table", `SELECT table_schema || '.' || table_name
		FROM information_schema.tables
		WHERE table_schema NOT IN ('pg_catalog', 'information_schema')`},
	{"column", `SELECT table_name || '.' || column_name || ' ' || data_type ||
			' null=' || is_nullable || ' default=' || coalesce(column_default, '-') ||
			' identity=' || is_identity || '/' || coalesce(identity_generation, '-')
		FROM information_schema.columns
		WHERE table_schema NOT IN ('pg_catalog', 'information_schema')`},
	{"index", `SELECT schemaname || '.' || indexname || ' ' || indexdef
		FROM pg_indexes
		WHERE schemaname NOT IN ('pg_catalog', 'information_schema')`},
	{"constraint", `SELECT conrelid::regclass::text || '.' || conname || ' ' || contype::text || ' ' || pg_get_constraintdef(oid)
		FROM pg_constraint
		WHERE connamespace = 'public'::regnamespace`},
	{"sequence", `SELECT sequencename || ' type=' || data_type || ' start=' || start_value ||
			' min=' || min_value || ' max=' || max_value || ' increment=' || increment_by ||
			' cycle=' || cycle::text || ' last=' || coalesce(last_value::text, '-')
		FROM pg_sequences
		WHERE schemaname = 'public'`},
	{"setting", `SELECT coalesce((
			SELECT array_to_string(setconfig, ' ')
			FROM pg_db_role_setting
			WHERE setdatabase = (SELECT oid FROM pg_database WHERE datname = current_database())
				AND setrole = 0
		), '-')`},
	{"grant", `SELECT coalesce(array_to_string(datacl, ' '), '-')
		FROM pg_database WHERE datname = current_database()`},
}

func migrateTheChain(t *testing.T) *store.DB {
	t.Helper()

	database := storetest.Create(t, store.EnginePostgres)
	db := database.Open(t)
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("migrate the %s database %s: %v", database.Engine, database.Name, err)
	}
	return db
}

func readSchemaFacts(t *testing.T, db *store.DB) schemaFacts {
	t.Helper()

	facts := schemaFacts{}
	for _, entry := range schemaQueries {
		facts[entry.kind] = readFactLines(t, db, entry.query)
	}
	return facts
}

func readFactLines(t *testing.T, db *store.DB, query string) []string {
	t.Helper()

	rows, err := db.SQL().QueryContext(context.Background(), query)
	if err != nil {
		t.Fatalf("read the catalog facts with %q: %v", query, err)
	}
	defer func() { _ = rows.Close() }()

	lines := []string{}
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatalf("read a catalog fact with %q: %v", query, err)
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read the catalog facts with %q: %v", query, err)
	}
	slices.Sort(lines)
	return lines
}

func (f schemaFacts) differences(other schemaFacts) map[string][]string {
	differences := map[string][]string{}
	for kind, mine := range f {
		if lines := absent(mine, other[kind]); len(lines) > 0 {
			differences[kind] = append(differences[kind], prefix(kind+" only here: ", lines)...)
		}
		if lines := absent(other[kind], mine); len(lines) > 0 {
			differences[kind] = append(differences[kind], prefix(kind+" only there: ", lines)...)
		}
	}
	return differences
}

func absent(mine []string, theirs []string) []string {
	missing := []string{}
	for _, line := range mine {
		if !slices.Contains(theirs, line) {
			missing = append(missing, line)
		}
	}
	return missing
}

func prefix(each string, lines []string) []string {
	prefixed := make([]string, 0, len(lines))
	for _, line := range lines {
		prefixed = append(prefixed, each+line)
	}
	return prefixed
}

func requireSchemaIsNotEmpty(t *testing.T, facts schemaFacts) {
	t.Helper()

	for _, kind := range schemaKinds {
		if len(facts[kind]) == 0 {
			t.Fatalf("the catalog reports no %s facts, so the comparison would agree on nothing", kind)
		}
	}
}
