package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	migrationLockKey      int64 = 770002508
	migrationLockName           = "odh_schema_migration"
	migrationLockWait           = 60
	migrationReleaseLimit       = 5 * time.Second
	mysqlLockScope              = "CONCAT('" + migrationLockName + ":', LEFT(SHA2(DATABASE(), 256), 32))"
)

var (
	ErrSchemaVersionUnknown = errors.New("store: unknown schema version")
	ErrSchemaChecksum       = errors.New("store: checksum mismatch for version")
	ErrSchemaEngine         = errors.New("store: engine mismatch")
	ErrSchemaParity         = errors.New("store: embedded schema versions differ")
	ErrSchemaRow            = errors.New("store: malformed schema_migration row")
	ErrSchemaLock           = errors.New("store: cannot serialize the schema migration")
	ErrSchemaApply          = errors.New("store: cannot apply schema version")
)

type Migration struct {
	Version string
	Name    string
	SQL     string
}

type schemaRow struct {
	Version   string
	Engine    string
	Checksum  string
	AppliedAt time.Time
}

type AppliedMigration struct {
	Version   string
	Engine    Engine
	Checksum  string
	AppliedAt time.Time
}

type executor interface {
	ExecContext(ctx context.Context, query string, arguments ...any) (sql.Result, error)
}

func SchemaMigrations(engine Engine) []Migration {
	source := schemaMigrations[engine]
	migrations := make([]Migration, len(source))
	copy(migrations, source)
	return migrations
}

func MigrationChecksum(migration Migration) string {
	return checksum(migration.SQL)
}

func Ledger(ctx context.Context, db *DB) ([]AppliedMigration, error) {
	rows, err := db.SQL().QueryContext(ctx, "SELECT version, engine, checksum, applied_at FROM schema_migration ORDER BY version")
	if err != nil {
		return nil, fmt.Errorf("store: cannot read the schema_migration ledger: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var applied []AppliedMigration
	for rows.Next() {
		var row AppliedMigration
		var engine string
		if err := rows.Scan(&row.Version, &engine, &row.Checksum, &row.AppliedAt); err != nil {
			return nil, fmt.Errorf("store: cannot read a schema_migration row: %w", err)
		}
		row.Engine = Engine(engine)
		row.AppliedAt = row.AppliedAt.UTC()
		applied = append(applied, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: cannot read the schema_migration ledger: %w", err)
	}
	return applied, nil
}

func Migrate(ctx context.Context, db *DB) error {
	engine := db.Engine()
	migrations := SchemaMigrations(engine)
	if err := checkVersionParity(schemaMigrations); err != nil {
		return err
	}

	conn, err := db.SQL().Conn(ctx)
	if err != nil {
		return fmt.Errorf("%w: cannot take a dedicated connection: %w", ErrSchemaLock, err)
	}
	defer func() { _ = conn.Close() }()

	if err := acquireMigrationLock(ctx, engine, conn); err != nil {
		return err
	}
	defer releaseMigrationLock(engine, conn)

	if err := ensureLedger(ctx, engine, conn); err != nil {
		return err
	}
	recorded, err := readLedger(ctx, conn)
	if err != nil {
		return err
	}
	pending, err := planPending(migrations, engine, recorded)
	if err != nil {
		return err
	}

	for _, migration := range pending {
		if err := applyMigration(ctx, engine, conn, migration); err != nil {
			return err
		}
	}
	return nil
}

func checkVersionParity(sets map[Engine][]Migration) error {
	for _, engine := range []Engine{EnginePostgres, EngineMySQL} {
		migrations := sets[engine]
		if len(migrations) == 0 {
			return fmt.Errorf("%w: %s embeds no migration", ErrSchemaParity, engine)
		}
		for index, migration := range migrations {
			if !isSchemaVersion(migration.Version) {
				return fmt.Errorf("%w: %s embeds version %q", ErrSchemaParity, engine, migration.Version)
			}
			if index > 0 && migration.Version <= migrations[index-1].Version {
				return fmt.Errorf("%w: %s embeds version %s out of order", ErrSchemaParity, engine, migration.Version)
			}
		}
	}

	postgres := sets[EnginePostgres]
	mysql := sets[EngineMySQL]
	for index := 0; index < len(postgres) && index < len(mysql); index++ {
		if postgres[index].Version != mysql[index].Version || postgres[index].Name != mysql[index].Name {
			return fmt.Errorf("%w: postgres %s %q against mysql %s %q", ErrSchemaParity,
				postgres[index].Version, postgres[index].Name, mysql[index].Version, mysql[index].Name)
		}
	}
	if len(postgres) > len(mysql) {
		return fmt.Errorf("%w: %s present for postgres only", ErrSchemaParity, postgres[len(mysql)].Version)
	}
	if len(mysql) > len(postgres) {
		return fmt.Errorf("%w: %s present for mysql only", ErrSchemaParity, mysql[len(postgres)].Version)
	}
	return nil
}

func planPending(migrations []Migration, engine Engine, recorded []schemaRow) ([]Migration, error) {
	known := make(map[string]Migration, len(migrations))
	for _, migration := range migrations {
		known[migration.Version] = migration
	}

	applied := make(map[string]struct{}, len(recorded))
	for _, row := range recorded {
		if err := checkSchemaRow(row); err != nil {
			return nil, err
		}
		if row.Engine != string(engine) {
			return nil, fmt.Errorf("%w: recorded %s, connected %s", ErrSchemaEngine, row.Engine, engine)
		}
		migration, ok := known[row.Version]
		if !ok {
			return nil, fmt.Errorf("%w %s", ErrSchemaVersionUnknown, row.Version)
		}
		if checksum(migration.SQL) != row.Checksum {
			return nil, fmt.Errorf("%w %s", ErrSchemaChecksum, row.Version)
		}
		applied[row.Version] = struct{}{}
	}

	pending := make([]Migration, 0, len(migrations))
	for _, migration := range migrations {
		if _, ok := applied[migration.Version]; ok {
			continue
		}
		pending = append(pending, migration)
	}
	return pending, nil
}

func checkSchemaRow(row schemaRow) error {
	if !isSchemaVersion(row.Version) {
		return fmt.Errorf("%w for version %q: the version is not four digits", ErrSchemaRow, row.Version)
	}
	if row.Engine != string(EnginePostgres) && row.Engine != string(EngineMySQL) {
		return fmt.Errorf("%w for version %s: engine %q is neither postgres nor mysql", ErrSchemaRow, row.Version, row.Engine)
	}
	if len(row.Checksum) != 64 || !isLowerHex(row.Checksum) {
		return fmt.Errorf("%w for version %s: the checksum is not a sha-256 hex digest", ErrSchemaRow, row.Version)
	}
	if row.AppliedAt.IsZero() {
		return fmt.Errorf("%w for version %s: applied_at is zero", ErrSchemaRow, row.Version)
	}
	return nil
}

func isSchemaVersion(version string) bool {
	if len(version) != 4 {
		return false
	}
	for _, digit := range version {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func isLowerHex(text string) bool {
	for _, char := range text {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}

func checksum(sql string) string {
	digest := sha256.Sum256([]byte(sql))
	return hex.EncodeToString(digest[:])
}

func ensureLedger(ctx context.Context, engine Engine, conn *sql.Conn) error {
	statement := "CREATE TABLE IF NOT EXISTS schema_migration (" +
		"version varchar(64) NOT NULL PRIMARY KEY, " +
		"engine varchar(16) NOT NULL, " +
		"checksum varchar(64) NOT NULL, " +
		"applied_at datetime(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6)) ENGINE = InnoDB"
	if engine == EnginePostgres {
		statement = "CREATE TABLE IF NOT EXISTS schema_migration (" +
			"version varchar(64) NOT NULL PRIMARY KEY, " +
			"engine varchar(16) NOT NULL, " +
			"checksum varchar(64) NOT NULL, " +
			"applied_at timestamptz NOT NULL DEFAULT now())"
	}
	if _, err := conn.ExecContext(ctx, statement); err != nil {
		return fmt.Errorf("%w: cannot create the schema_migration ledger: %w", ErrSchemaApply, err)
	}
	return nil
}

func readLedger(ctx context.Context, conn *sql.Conn) ([]schemaRow, error) {
	rows, err := conn.QueryContext(ctx, "SELECT version, engine, checksum, applied_at FROM schema_migration ORDER BY version")
	if err != nil {
		return nil, fmt.Errorf("store: cannot read the schema_migration ledger: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var recorded []schemaRow
	for rows.Next() {
		var row schemaRow
		if err := rows.Scan(&row.Version, &row.Engine, &row.Checksum, &row.AppliedAt); err != nil {
			return nil, fmt.Errorf("store: cannot read a schema_migration row: %w", err)
		}
		recorded = append(recorded, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: cannot read the schema_migration ledger: %w", err)
	}
	return recorded, nil
}

func applyMigration(ctx context.Context, engine Engine, conn *sql.Conn, migration Migration) error {
	statements := splitStatements(migration.SQL)
	if len(statements) == 0 {
		return fmt.Errorf("%w %s: the file carries no statement", ErrSchemaApply, migration.Version)
	}
	if engine == EnginePostgres {
		return applyPostgresMigration(ctx, conn, migration, statements)
	}
	return applyMySQLMigration(ctx, engine, conn, migration, statements)
}

func applyPostgresMigration(ctx context.Context, conn *sql.Conn, migration Migration, statements []string) error {
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return fmt.Errorf("%w %s: %w", ErrSchemaApply, migration.Version, err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("%w %s: %w", ErrSchemaApply, migration.Version, err)
		}
	}
	if err := recordMigration(ctx, EnginePostgres, tx, migration); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%w %s: %w", ErrSchemaApply, migration.Version, err)
	}
	committed = true
	return nil
}

func applyMySQLMigration(ctx context.Context, engine Engine, conn *sql.Conn, migration Migration, statements []string) error {
	for _, statement := range statements {
		if _, err := conn.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("%w %s: %w", ErrSchemaApply, migration.Version, err)
		}
	}
	return recordMigration(ctx, engine, conn, migration)
}

func recordMigration(ctx context.Context, engine Engine, target executor, migration Migration) error {
	query := rebind(engine, "INSERT INTO schema_migration (version, engine, checksum) VALUES (?, ?, ?)")
	if _, err := target.ExecContext(ctx, query, migration.Version, string(engine), checksum(migration.SQL)); err != nil {
		return fmt.Errorf("%w %s: cannot record the applied version: %w", ErrSchemaApply, migration.Version, err)
	}
	return nil
}

func acquireMigrationLock(ctx context.Context, engine Engine, conn *sql.Conn) error {
	if engine == EnginePostgres {
		if _, err := conn.ExecContext(ctx, fmt.Sprintf("SELECT pg_advisory_lock(%d)", migrationLockKey)); err != nil {
			return fmt.Errorf("%w: %w", ErrSchemaLock, err)
		}
		return nil
	}

	var acquired sql.NullInt64
	query := fmt.Sprintf("SELECT GET_LOCK(%s, %d)", mysqlLockScope, migrationLockWait)
	if err := conn.QueryRowContext(ctx, query).Scan(&acquired); err != nil {
		return fmt.Errorf("%w: %w", ErrSchemaLock, err)
	}
	if !acquired.Valid || acquired.Int64 != 1 {
		return fmt.Errorf("%w: another connection holds the migration lock of this database", ErrSchemaLock)
	}
	return nil
}

func releaseMigrationLock(engine Engine, conn *sql.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), migrationReleaseLimit)
	defer cancel()

	var err error
	if engine == EnginePostgres {
		_, err = conn.ExecContext(ctx, fmt.Sprintf("SELECT pg_advisory_unlock(%d)", migrationLockKey))
	} else {
		var released sql.NullInt64
		err = conn.QueryRowContext(ctx, fmt.Sprintf("SELECT RELEASE_LOCK(%s)", mysqlLockScope)).Scan(&released)
		if err == nil && (!released.Valid || released.Int64 != 1) {
			err = fmt.Errorf("the migration lock of this database was not held")
		}
	}
	if err != nil {
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	}
}

func splitStatements(source string) []string {
	statements := make([]string, 0, 8)
	current := &strings.Builder{}
	quote := byte(0)

	for index := 0; index < len(source); index++ {
		char := source[index]
		if quote != 0 {
			current.WriteByte(char)
			if char == quote {
				quote = 0
			}
			continue
		}
		if char == '\'' || char == '"' || char == '`' {
			quote = char
			current.WriteByte(char)
			continue
		}
		if char == '-' && index+1 < len(source) && source[index+1] == '-' {
			for index < len(source) && source[index] != '\n' {
				index++
			}
			current.WriteByte('\n')
			continue
		}
		if char == '/' && index+1 < len(source) && source[index+1] == '*' {
			index += 2
			for index+1 < len(source) && !(source[index] == '*' && source[index+1] == '/') {
				index++
			}
			index++
			current.WriteByte(' ')
			continue
		}
		if char == ';' {
			statements = appendStatement(statements, current.String())
			current.Reset()
			continue
		}
		current.WriteByte(char)
	}
	return appendStatement(statements, current.String())
}

func appendStatement(statements []string, statement string) []string {
	trimmed := strings.TrimSpace(statement)
	if trimmed == "" {
		return statements
	}
	return append(statements, trimmed)
}
