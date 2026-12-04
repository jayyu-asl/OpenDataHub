package recovery

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/config"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const databaseOpenTimeout = 15 * time.Second

type ExportOptions struct {
	ConfigPath         string
	PackagePath        string
	BackupPath         string
	KeystorePassphrase string
	RecoveryPassphrase string
	Now                time.Time
}

func Export(ctx context.Context, opts ExportOptions) (Package, error) {
	cfg, err := config.Load(opts.ConfigPath)
	if err != nil {
		return Package{}, err
	}

	identity, err := keystore.Open(ctx, cfg.Keystore.Path, opts.KeystorePassphrase, keystore.ExpectedDNSName(cfg.Controller.DNSName))
	if err != nil {
		return Package{}, err
	}
	sealed, err := os.ReadFile(cfg.Keystore.Path)
	if err != nil {
		return Package{}, fmt.Errorf("recovery export: cannot read the sealed keystore at %s", cfg.Keystore.Path)
	}
	fingerprint, err := identity.Fingerprint()
	if err != nil {
		return Package{}, err
	}

	backup, err := recordBackup(opts.BackupPath)
	if err != nil {
		return Package{}, err
	}

	openCtx, cancel := context.WithTimeout(ctx, databaseOpenTimeout)
	defer cancel()
	database, err := store.Open(openCtx, cfg.Database.DSN)
	if err != nil {
		return Package{}, err
	}
	defer func() { _ = database.Close() }()

	versions, err := ledgerVersions(ctx, database)
	if err != nil {
		return Package{}, err
	}
	operations, err := operationsOf(ctx, database)
	if err != nil {
		return Package{}, err
	}

	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}

	pkg := Package{
		SchemaVersion: SchemaVersion,
		CreatedAt:     now.UTC(),
		Controller: Controller{
			DNSName:     identity.DNSName,
			Fingerprint: fingerprint,
			ChainPEM:    identity.ChainPEM(),
		},
		TrustAnchors: append([]string{identity.RootPEM}, identity.TrustedRoots...),
		Keystore: Keystore{
			Path:   cfg.Keystore.Path,
			Sealed: sealed,
		},
		Database: Database{
			Engine:   string(database.Engine()),
			Versions: versions,
			Backup:   backup,
		},
		Operations: operations,
	}

	if err := Seal(opts.PackagePath, opts.RecoveryPassphrase, pkg); err != nil {
		return Package{}, err
	}
	return pkg, nil
}

func recordBackup(path string) (*Backup, error) {
	if path == "" {
		return nil, nil
	}
	digest, size, err := digestFile(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrBackupMissing, path)
	}
	return &Backup{Path: path, SHA256: digest, Bytes: size}, nil
}

func digestFile(path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = file.Close() }()

	digest := sha256.New()
	size, err := io.Copy(digest, file)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(digest.Sum(nil)), size, nil
}

func ledgerVersions(ctx context.Context, db *store.DB) ([]Version, error) {
	applied, err := store.Ledger(ctx, db)
	if err != nil {
		return nil, err
	}
	if len(applied) == 0 {
		return nil, ErrLedger
	}

	versions := make([]Version, 0, len(applied))
	for _, row := range applied {
		versions = append(versions, Version{Version: row.Version, Checksum: row.Checksum})
	}
	return versions, nil
}

const (
	unresolvedStatement = "SELECT s.operation_id, i.intent_id, i.target_ref, i.state, i.holder, i.lease_expires_at" +
		" FROM target_intent i JOIN operation_step s ON s.step_id = i.step_id" +
		" WHERE i.state IN ('unresolved', 'cancelling')" +
		" ORDER BY i.lease_expires_at IS NULL, i.lease_expires_at, i.intent_id"

	staleOwnershipStatement = "SELECT i.intent_id, i.holder, i.lease_expires_at" +
		" FROM target_intent i" +
		" WHERE i.holder IS NOT NULL AND i.lease_expires_at IS NOT NULL" +
		" AND i.lease_expires_at <= CURRENT_TIMESTAMP(6)" +
		" AND i.state NOT IN ('completed', 'failed', 'cancelled')" +
		" ORDER BY i.lease_expires_at, i.intent_id"
)

func operationsOf(ctx context.Context, db *store.DB) (Operations, error) {
	generated, err := db.Now(ctx)
	if err != nil {
		return Operations{}, err
	}

	unresolved, err := unresolvedIntents(ctx, db)
	if err != nil {
		return Operations{}, err
	}
	stale, err := staleOwnership(ctx, db)
	if err != nil {
		return Operations{}, err
	}

	return Operations{
		GeneratedAt:    generated.UTC(),
		Unresolved:     unresolved,
		StaleOwnership: stale,
	}, nil
}

func unresolvedIntents(ctx context.Context, db *store.DB) ([]UnresolvedIntent, error) {
	rows, err := db.SQL().QueryContext(ctx, unresolvedStatement)
	if err != nil {
		return nil, fmt.Errorf("recovery export: cannot read the unresolved intents: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var intents []UnresolvedIntent
	for rows.Next() {
		var intent UnresolvedIntent
		var holder sql.NullString
		var lease sql.NullTime
		if err := rows.Scan(&intent.OperationID, &intent.IntentID, &intent.TargetRef, &intent.State, &holder, &lease); err != nil {
			return nil, fmt.Errorf("recovery export: cannot read an unresolved intent: %w", err)
		}
		if holder.Valid {
			holderValue := holder.String
			intent.Holder = &holderValue
		}
		if lease.Valid {
			leaseValue := lease.Time.UTC()
			intent.LeaseExpiresAt = &leaseValue
		}
		intents = append(intents, intent)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("recovery export: cannot read the unresolved intents: %w", err)
	}
	return intents, nil
}

func staleOwnership(ctx context.Context, db *store.DB) ([]StaleOwnership, error) {
	rows, err := db.SQL().QueryContext(ctx, staleOwnershipStatement)
	if err != nil {
		return nil, fmt.Errorf("recovery export: cannot read the stale ownership: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var stale []StaleOwnership
	for rows.Next() {
		var row StaleOwnership
		if err := rows.Scan(&row.IntentID, &row.Holder, &row.LeaseExpiresAt); err != nil {
			return nil, fmt.Errorf("recovery export: cannot read a stale ownership row: %w", err)
		}
		row.LeaseExpiresAt = row.LeaseExpiresAt.UTC()
		stale = append(stale, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("recovery export: cannot read the stale ownership: %w", err)
	}
	return stale, nil
}
