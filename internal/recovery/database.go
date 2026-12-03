package recovery

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const dumpPlaceholder = "<dump>"

type DatabaseOptions struct {
	PackagePath        string
	BackupPath         string
	RecoveryPassphrase string
}

type DatabaseResult struct {
	Engine   store.Engine
	Versions []Version
	Backup   *Backup
	Restore  []string
	Checks   []string
}

func VerifyDatabase(ctx context.Context, opts DatabaseOptions) (DatabaseResult, error) {
	if err := ctx.Err(); err != nil {
		return DatabaseResult{}, err
	}

	pkg, err := Open(opts.PackagePath, opts.RecoveryPassphrase)
	if err != nil {
		return DatabaseResult{}, err
	}

	engine := store.Engine(pkg.Database.Engine)
	switch engine {
	case store.EnginePostgres, store.EngineMySQL:
	default:
		return DatabaseResult{}, fmt.Errorf("%w: %q is neither postgres nor mysql", ErrDatabaseEngine, pkg.Database.Engine)
	}

	embedded := store.SchemaMigrations(engine)
	if err := compareVersions(pkg.Database.Versions, embedded); err != nil {
		return DatabaseResult{}, err
	}
	backup, err := verifyBackup(pkg.Database.Backup, opts.BackupPath)
	if err != nil {
		return DatabaseResult{}, err
	}

	dump := dumpPlaceholder
	if backup != nil {
		dump = backup.Path
	}
	return DatabaseResult{
		Engine:   engine,
		Versions: pkg.Database.Versions,
		Backup:   backup,
		Restore:  restoreSteps(engine, dump),
		Checks:   startupChecks(),
	}, nil
}

func compareVersions(recorded []Version, embedded []store.Migration) error {
	expected := make(map[string]string, len(embedded))
	for _, migration := range embedded {
		expected[migration.Version] = store.MigrationChecksum(migration)
	}

	seen := make(map[string]struct{}, len(recorded))
	var missing []string
	for _, row := range recorded {
		if _, duplicate := seen[row.Version]; duplicate {
			return fmt.Errorf("%w: the package records version %s twice", ErrDatabaseVersions, row.Version)
		}
		seen[row.Version] = struct{}{}

		checksum, known := expected[row.Version]
		if !known {
			return fmt.Errorf("%w: the package records version %s that the binary does not embed", ErrDatabaseVersions, row.Version)
		}
		if checksum != row.Checksum {
			return fmt.Errorf("%w: version %s records %s, the binary embeds %s", ErrDatabaseChecksum, row.Version, row.Checksum, checksum)
		}
	}

	for version := range expected {
		if _, ok := seen[version]; !ok {
			missing = append(missing, version)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("%w: the package is missing version %s", ErrDatabaseVersions, strings.Join(missing, ", "))
	}
	return nil
}

func verifyBackup(recorded *Backup, path string) (*Backup, error) {
	if path == "" {
		if recorded == nil {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: the package records %s with %d bytes; pass the dump to verify it",
			ErrBackupMissing, recorded.Path, recorded.Bytes)
	}

	digest, size, err := digestFile(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrBackupMissing, path)
	}
	if recorded == nil {
		return nil, fmt.Errorf("%w: %s cannot be checked against the package", ErrBackupUnknown, path)
	}
	if digest != recorded.SHA256 || size != recorded.Bytes {
		return nil, fmt.Errorf("%w: %s is %s in %d bytes, the package records %s in %d bytes",
			ErrBackupMismatch, path, digest, size, recorded.SHA256, recorded.Bytes)
	}
	return &Backup{Path: path, SHA256: digest, Bytes: size}, nil
}

func restoreSteps(engine store.Engine, dump string) []string {
	if engine == store.EnginePostgres {
		return []string{
			"createdb -h <host> -U <owner> <database>",
			"pg_restore --clean --if-exists --no-owner -h <host> -U <owner> -d <database> " + dump,
			"psql -h <host> -U <owner> -d <database> -c 'SELECT version, checksum FROM schema_migration ORDER BY version'",
		}
	}
	return []string{
		"mysql -h <host> -u <owner> -p -e 'CREATE DATABASE IF NOT EXISTS <database>'",
		"mysql -h <host> -u <owner> -p <database> < " + dump,
		"mysql -h <host> -u <owner> -p <database> -e 'SELECT version, checksum FROM schema_migration ORDER BY version'",
	}
}

func startupChecks() []string {
	return []string{
		"compare the restored schema_migration rows with the package versions above; a difference stops the start",
		"start the Manager with the restored keystore and trust anchors and confirm exactly one Controller Epoch is taken",
		"GET /readyz reports ok and GET /api/v1/version reports the restored binary",
		"odh verifyAuditChain reports a valid chain with no gap",
		"odh reconcile --package <package> lists the unresolved intents and stale ownership before any retry",
		"confirm the enrolled Agents reconnect without re-enrollment",
	}
}
