package store

import (
	"errors"
	"testing"
	"time"
)

func recordedRow(version string, engine Engine, sql string) schemaRow {
	return schemaRow{
		Version:   version,
		Engine:    string(engine),
		Checksum:  checksum(sql),
		AppliedAt: time.Now(),
	}
}

func TestPlanPendingRefusesARecordedVersionWithoutAFile(t *testing.T) {
	_, err := planPending(
		[]Migration{{Version: "0001", Name: "core_records", SQL: "SELECT 1;"}},
		EnginePostgres,
		[]schemaRow{recordedRow("0009", EnginePostgres, "SELECT 1;")},
	)
	if !errors.Is(err, ErrSchemaVersionUnknown) {
		t.Fatalf("err = %v, want ErrSchemaVersionUnknown", err)
	}
	if err.Error() != "store: unknown schema version 0009" {
		t.Fatalf("reason = %q", err)
	}
}

func TestPlanPendingRefusesAChangedChecksum(t *testing.T) {
	row := recordedRow("0001", EnginePostgres, "CREATE TABLE changed (id int);")
	_, err := planPending(
		[]Migration{{Version: "0001", Name: "core_records", SQL: "CREATE TABLE original (id int);"}},
		EnginePostgres,
		[]schemaRow{row},
	)
	if !errors.Is(err, ErrSchemaChecksum) {
		t.Fatalf("err = %v, want ErrSchemaChecksum", err)
	}
	if err.Error() != "store: checksum mismatch for version 0001" {
		t.Fatalf("reason = %q", err)
	}
}

func TestPlanPendingRefusesALedgerWrittenByAnotherEngine(t *testing.T) {
	_, err := planPending(
		[]Migration{{Version: "0001", Name: "core_records", SQL: "SELECT 1;"}},
		EnginePostgres,
		[]schemaRow{recordedRow("0001", EngineMySQL, "SELECT 1;")},
	)
	if !errors.Is(err, ErrSchemaEngine) {
		t.Fatalf("err = %v, want ErrSchemaEngine", err)
	}
	if err.Error() != "store: engine mismatch: recorded mysql, connected postgres" {
		t.Fatalf("reason = %q", err)
	}
}

func TestPlanPendingRefusesAMalformedRow(t *testing.T) {
	migrations := []Migration{{Version: "0001", Name: "core_records", SQL: "SELECT 1;"}}

	cases := []struct {
		name   string
		mutate func(row schemaRow) schemaRow
		reason string
	}{
		{
			name:   "version",
			mutate: func(row schemaRow) schemaRow { row.Version = "1"; return row },
			reason: `store: malformed schema_migration row for version "1": the version is not four digits`,
		},
		{
			name:   "engine",
			mutate: func(row schemaRow) schemaRow { row.Engine = "sqlite"; return row },
			reason: `store: malformed schema_migration row for version 0001: engine "sqlite" is neither postgres nor mysql`,
		},
		{
			name:   "checksum",
			mutate: func(row schemaRow) schemaRow { row.Checksum = "abc"; return row },
			reason: "store: malformed schema_migration row for version 0001: the checksum is not a sha-256 hex digest",
		},
		{
			name:   "applied time",
			mutate: func(row schemaRow) schemaRow { row.AppliedAt = time.Time{}; return row },
			reason: "store: malformed schema_migration row for version 0001: applied_at is zero",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			row := testCase.mutate(recordedRow("0001", EnginePostgres, "SELECT 1;"))
			_, err := planPending(migrations, EnginePostgres, []schemaRow{row})
			if !errors.Is(err, ErrSchemaRow) {
				t.Fatalf("err = %v, want ErrSchemaRow", err)
			}
			if err.Error() != testCase.reason {
				t.Fatalf("reason = %q, want %q", err, testCase.reason)
			}
		})
	}
}

func TestPlanPendingReturnsTheMissingVersionsInOrder(t *testing.T) {
	migrations := []Migration{
		{Version: "0001", Name: "core_records", SQL: "SELECT 1;"},
		{Version: "0002", Name: "supporting_records", SQL: "SELECT 2;"},
		{Version: "0003", Name: "later", SQL: "SELECT 3;"},
	}

	pending, err := planPending(migrations, EnginePostgres, []schemaRow{recordedRow("0002", EnginePostgres, "SELECT 2;")})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(pending) != 2 || pending[0].Version != "0001" || pending[1].Version != "0003" {
		t.Fatalf("pending = %v, want 0001 then 0003", pending)
	}

	pending, err = planPending(migrations, EnginePostgres, nil)
	if err != nil {
		t.Fatalf("plan an empty ledger: %v", err)
	}
	if len(pending) != 3 {
		t.Fatalf("pending = %v, want every version", pending)
	}
}

func TestCheckVersionParityRefusesAnEngineThatLacksAVersion(t *testing.T) {
	core := Migration{Version: "0001", Name: "core_records", SQL: "SELECT 1;"}
	supporting := Migration{Version: "0002", Name: "supporting_records", SQL: "SELECT 2;"}

	cases := []struct {
		name   string
		sets   map[Engine][]Migration
		reason string
	}{
		{
			name:   "postgres only",
			sets:   map[Engine][]Migration{EnginePostgres: {core, supporting}, EngineMySQL: {core}},
			reason: "store: embedded schema versions differ: 0002 present for postgres only",
		},
		{
			name:   "mysql only",
			sets:   map[Engine][]Migration{EnginePostgres: {core}, EngineMySQL: {core, supporting}},
			reason: "store: embedded schema versions differ: 0002 present for mysql only",
		},
		{
			name:   "an engine without migrations",
			sets:   map[Engine][]Migration{EnginePostgres: {core}, EngineMySQL: {}},
			reason: "store: embedded schema versions differ: mysql embeds no migration",
		},
		{
			name:   "a different name",
			sets:   map[Engine][]Migration{EnginePostgres: {core}, EngineMySQL: {{Version: "0001", Name: "other", SQL: "SELECT 1;"}}},
			reason: `store: embedded schema versions differ: postgres 0001 "core_records" against mysql 0001 "other"`,
		},
		{
			name:   "out of order",
			sets:   map[Engine][]Migration{EnginePostgres: {supporting, core}, EngineMySQL: {supporting, core}},
			reason: "store: embedded schema versions differ: postgres embeds version 0001 out of order",
		},
		{
			name:   "not four digits",
			sets:   map[Engine][]Migration{EnginePostgres: {{Version: "1", Name: "core_records", SQL: "SELECT 1;"}}, EngineMySQL: {{Version: "1", Name: "core_records", SQL: "SELECT 1;"}}},
			reason: `store: embedded schema versions differ: postgres embeds version "1"`,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := checkVersionParity(testCase.sets)
			if !errors.Is(err, ErrSchemaParity) {
				t.Fatalf("err = %v, want ErrSchemaParity", err)
			}
			if err.Error() != testCase.reason {
				t.Fatalf("reason = %q, want %q", err, testCase.reason)
			}
		})
	}
}

func TestCheckVersionParityAcceptsTheEmbeddedSets(t *testing.T) {
	if err := checkVersionParity(schemaMigrations); err != nil {
		t.Fatalf("the embedded migrations are not in parity: %v", err)
	}
}

func TestSchemaMigrationsReturnsACopy(t *testing.T) {
	migrations := SchemaMigrations(EnginePostgres)
	if len(migrations) == 0 {
		t.Fatal("postgres embeds no migration")
	}
	migrations[0].SQL = "DROP TABLE operation;"

	if SchemaMigrations(EnginePostgres)[0].SQL == "DROP TABLE operation;" {
		t.Fatal("the returned migrations alias the embedded set")
	}
}

func TestSplitStatements(t *testing.T) {
	cases := []struct {
		name   string
		source string
		want   []string
	}{
		{
			name:   "one statement",
			source: "CREATE TABLE a (id int);\n",
			want:   []string{"CREATE TABLE a (id int)"},
		},
		{
			name:   "two statements",
			source: "CREATE TABLE a (id int);\nCREATE TABLE b (id int);\n",
			want:   []string{"CREATE TABLE a (id int)", "CREATE TABLE b (id int)"},
		},
		{
			name:   "a semicolon inside a value",
			source: "INSERT INTO a (text) VALUES ('one; two');\n",
			want:   []string{"INSERT INTO a (text) VALUES ('one; two')"},
		},
		{
			name:   "a line comment",
			source: "-- a note; with a semicolon\nCREATE TABLE a (id int);\n",
			want:   []string{"CREATE TABLE a (id int)"},
		},
		{
			name:   "a block comment",
			source: "/* a note; with a semicolon */ CREATE TABLE a (id int);\n",
			want:   []string{"CREATE TABLE a (id int)"},
		},
		{
			name:   "nothing",
			source: "  \n\t\n",
			want:   nil,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := splitStatements(testCase.source)
			if len(got) != len(testCase.want) {
				t.Fatalf("statements = %q, want %q", got, testCase.want)
			}
			for index := range got {
				if got[index] != testCase.want[index] {
					t.Fatalf("statement %d = %q, want %q", index, got[index], testCase.want[index])
				}
			}
		})
	}
}

func TestChecksumIsTheSHA256OfTheFile(t *testing.T) {
	if got := checksum(""); got != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatalf("checksum = %s", got)
	}
}
