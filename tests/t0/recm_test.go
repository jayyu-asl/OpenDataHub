package t0_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/epoch"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/recovery"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

func runRECM(t *testing.T) {
	clearRecord(t, t0CaseRECM)

	observed := make([]string, 0, 12)
	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		ctx := context.Background()
		db := openMigrated(t, database)
		f := newFixture(t, db, database.DSN)
		held := f.take(t)
		f.startChannel(t, f.identity)
		agent := f.enrol(t)

		stale := f.seedWork(t, agent.agentID, t0HostName, "rec-m-stale")
		outstanding := f.seedWork(t, agent.agentID, t0HostName+"-b", "rec-m-outstanding")
		execute(t, db, "UPDATE target_intent SET state = ?, lease_expires_at = NULL WHERE intent_id = ?", attempt.IntentUnresolved, outstanding.IntentID)
		expireThroughTheDatabaseClock(t, db, stale.IntentID)

		dumpPath := filepath.Join(f.root, "management.dump")
		if err := os.WriteFile(dumpPath, []byte("a native dump of the management database"), 0o600); err != nil {
			t.Fatalf("write the dump: %v", err)
		}
		packagePath := filepath.Join(f.root, "recovery.age")
		pkg, err := recovery.Export(ctx, recovery.ExportOptions{
			ConfigPath:         f.configPath,
			PackagePath:        packagePath,
			BackupPath:         dumpPath,
			KeystorePassphrase: t0Passphrase,
			RecoveryPassphrase: t0Recovery,
		})
		if err != nil {
			t.Fatalf("export the recovery package without a manager process: %v", err)
		}
		if pkg.Controller.DNSName != t0DNSName || len(pkg.Database.Versions) == 0 {
			t.Fatalf("the package carries %q with %d versions", pkg.Controller.DNSName, len(pkg.Database.Versions))
		}

		before := stateDigest(t, db)
		reconciled, err := recovery.Reconcile(recovery.ReconcileOptions{
			PackagePath:        packagePath,
			RecoveryPassphrase: t0Recovery,
			Now:                pkg.Operations.GeneratedAt.Add(time.Minute),
		})
		if err != nil {
			t.Fatalf("reconcile: %v", err)
		}
		if stateDigest(t, db) != before {
			t.Fatal("reconcile mutated the management state")
		}
		if len(reconciled.Unresolved) != 1 || reconciled.Unresolved[0].IntentID != outstanding.IntentID {
			t.Fatalf("unresolved intents = %+v, want the recorded %s", reconciled.Unresolved, outstanding.IntentID)
		}
		if len(reconciled.StaleOwnership) != 1 || reconciled.StaleOwnership[0].IntentID != stale.IntentID {
			t.Fatalf("stale ownership = %+v, want the recorded %s", reconciled.StaleOwnership, stale.IntentID)
		}

		if err := f.epoch.Release(ctx); err != nil {
			t.Fatalf("release the epoch of the manager host: %v", err)
		}
		f.stopChannel()
		if err := os.Remove(f.keystorePath); err != nil {
			t.Fatalf("remove the manager keystore: %v", err)
		}

		restoredPath := filepath.Join(f.root, "restored.age")
		restored, err := recovery.RestoreKeystore(ctx, recovery.KeystoreOptions{
			PackagePath:        packagePath,
			OutPath:            restoredPath,
			RecoveryPassphrase: t0Recovery,
			KeystorePassphrase: t0Passphrase,
		})
		if err != nil {
			t.Fatalf("restore the keystore offline: %v", err)
		}
		if restored.Fingerprint != pkg.Controller.Fingerprint || restored.DNSName != t0DNSName {
			t.Fatalf("the restored keystore serves %s %q, want the package controller", restored.Fingerprint, restored.DNSName)
		}
		if info, err := os.Stat(restoredPath); err != nil {
			t.Fatalf("stat the restored keystore: %v", err)
		} else if info.Mode().Perm() != 0o600 {
			t.Fatalf("the restored keystore mode = %o, want 0600", info.Mode().Perm())
		}
		trust, err := recovery.RestoreTrust(ctx, recovery.TrustOptions{
			PackagePath:        packagePath,
			KeystorePath:       restoredPath,
			RecoveryPassphrase: t0Recovery,
			KeystorePassphrase: t0Passphrase,
		})
		if err != nil {
			t.Fatalf("restore the trust material offline: %v", err)
		}
		if trust.DNSName != t0DNSName || len(trust.Anchors) == 0 {
			t.Fatalf("trust = %+v, want the controller chain and its anchors", trust)
		}
		checked, err := recovery.VerifyDatabase(ctx, recovery.DatabaseOptions{
			PackagePath:        packagePath,
			BackupPath:         dumpPath,
			RecoveryPassphrase: t0Recovery,
		})
		if err != nil {
			t.Fatalf("verify the database material offline: %v", err)
		}
		if checked.Engine != db.Engine() {
			t.Fatalf("the package records %s, want %s", checked.Engine, db.Engine())
		}
		if _, err := recovery.Open(packagePath, "a recovery passphrase nobody holds"); !errors.Is(err, recovery.ErrPassphrase) {
			t.Fatalf("err = %v, want the package to refuse a wrong passphrase", err)
		}

		restoredIdentity, err := keystore.Open(ctx, restoredPath, t0Passphrase, keystore.ExpectedDNSName(t0DNSName))
		if err != nil {
			t.Fatalf("open the restored keystore: %v", err)
		}
		f.epoch, err = epoch.New(epoch.Options{DB: db, Lease: t0Lease, Heartbeat: 10 * time.Second})
		if err != nil {
			t.Fatalf("build the recovered epoch service: %v", err)
		}
		recovered := f.take(t)
		if recovered.Epoch != held.Epoch+1 {
			t.Fatalf("epoch = %d after recovery, want %d", recovered.Epoch, held.Epoch+1)
		}
		if n := count(t, db, "SELECT count(*) FROM controller_epoch"); n != 1 {
			t.Fatalf("controller_epoch rows = %d, want the single epoch of the recovered manager", n)
		}
		f.startChannelWith(t, restoredIdentity, f.epoch)

		reconnected := f.agentClient(t, agent.certificate)
		hello, err := reconnected.Hello(ctx, &agentv1.HelloRequest{AgentId: agent.agentID, AgentVersion: t0Version, EpochSeen: recovered.Epoch})
		if err != nil {
			t.Fatalf("the enrolled agent reconnected: %v", err)
		}
		if !hello.GetAccepted() || hello.GetEpoch() != recovered.Epoch {
			t.Fatalf("Hello after recovery = %+v, want an acceptance at epoch %d", hello, recovered.Epoch)
		}
		hosts, err := f.inventory.ListHosts(ctx, t0Cluster)
		if err != nil {
			t.Fatalf("list the enrolled hosts: %v", err)
		}
		if len(hosts) != 1 || hosts[0].Certificate == nil || hosts[0].Certificate.Serial != agent.serial {
			t.Fatalf("hosts = %+v, want the original enrollment %s", hosts, agent.serial)
		}
		if n := count(t, db, "SELECT count(*) FROM agent_certificate"); n != 1 {
			t.Fatalf("agent certificates = %d, want the single original enrollment", n)
		}
		if n := count(t, db, "SELECT count(*) FROM enrollment_token WHERE used_at IS NOT NULL"); n != 1 {
			t.Fatalf("consumed enrollment tokens = %d, want the single original enrollment", n)
		}

		if err := db.Close(); err != nil {
			t.Fatalf("close the management database before it is withdrawn: %v", err)
		}
		dropDatabase(t, database)
		if err := openAttempt(ctx, database.DSN); err == nil {
			t.Fatal("the management database is still reachable after it was withdrawn")
		}

		offline, err := recovery.VerifyDatabase(ctx, recovery.DatabaseOptions{
			PackagePath:        packagePath,
			BackupPath:         dumpPath,
			RecoveryPassphrase: t0Recovery,
		})
		if err != nil || offline.Engine != database.Engine {
			t.Fatalf("the offline material did not validate without a database: %+v (%v)", offline, err)
		}
		offlineReconcile, err := recovery.Reconcile(recovery.ReconcileOptions{
			PackagePath:        packagePath,
			RecoveryPassphrase: t0Recovery,
			Now:                pkg.Operations.GeneratedAt.Add(2 * time.Minute),
		})
		if err != nil {
			t.Fatalf("reconcile without a reachable database: %v", err)
		}
		if len(offlineReconcile.Unresolved) != 1 || len(offlineReconcile.StaleOwnership) != 1 {
			t.Fatalf("offline reconcile = %+v, want the recorded intents", offlineReconcile)
		}

		observed = append(observed,
			string(database.Engine)+": recovery materials exported with no manager process and validated offline",
			string(database.Engine)+": reconcile listed "+outstanding.IntentID+" and "+stale.IntentID+" without mutating the management state",
			string(database.Engine)+": the recovered manager took epoch "+itoa(recovered.Epoch)+" and the enrolled agent reconnected without re-enrollment",
			string(database.Engine)+": the offline material still validated with the management database withdrawn",
		)
	})

	writeRecord(t, t0Record{
		started:            time.Now().UTC(),
		Case:               t0CaseRECM,
		Tier:               "T0",
		Substrate:          "containers on a developer workstation or CI, one management database process per engine",
		FaultClass:         faultInGuest,
		Engines:            "postgres, mysql",
		WhatItProves:       "With the manager keystore lost and the manager process gone, the exported Recovery Package restores trust, keystore and database material and reconcile lists the unresolved intents and stale ownership before any mutation; the recovered manager takes one Controller Epoch and the enrolled agent reconnects with its original certificate and no new enrollment token.",
		WhatItDoesNotProve: "An estate recovery: no T1 guest, no manager host rebuild, no customer database restore from the native dump, no data-plane or monitoring dependency, and no recovery of a revoked identity or of work whose evidence was lost.",
		RecordedAt:         time.Now().UTC(),
		Commit:             currentCommit(t),
		Run:                "go test -count=1 -run TestT0SelfChecks/REC-M ./tests/t0",
		Observed:           observed,
	})
}

func stateDigest(t *testing.T, db *store.DB) string {
	t.Helper()

	var builder strings.Builder
	for _, query := range []string{
		"SELECT intent_id, state, fence, COALESCE(holder, ''), attempt_count, retry_count FROM target_intent ORDER BY intent_id",
		"SELECT attempt_id, intent_id, fence, state FROM attempt ORDER BY attempt_id",
		"SELECT operation_id, state, COALESCE(terminal_at, created_at) FROM operation ORDER BY operation_id",
	} {
		rows, err := db.SQL().QueryContext(context.Background(), query)
		if err != nil {
			t.Fatalf("read the management state with %q: %v", query, err)
		}
		columns, err := rows.Columns()
		if err != nil {
			_ = rows.Close()
			t.Fatalf("read the columns of %q: %v", query, err)
		}
		for rows.Next() {
			values := make([]any, len(columns))
			pointers := make([]any, len(columns))
			for index := range values {
				pointers[index] = &values[index]
			}
			if err := rows.Scan(pointers...); err != nil {
				_ = rows.Close()
				t.Fatalf("scan %q: %v", query, err)
			}
			for _, value := range values {
				builder.WriteString(renderValue(value))
				builder.WriteString("|")
			}
			builder.WriteString("\n")
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			t.Fatalf("read the management state with %q: %v", query, err)
		}
		_ = rows.Close()
	}
	return builder.String()
}
