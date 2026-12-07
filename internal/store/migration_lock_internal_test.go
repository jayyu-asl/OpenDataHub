package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

const (
	lockTestDSNEnv  = "ODH_TEST_MYSQL_DSN"
	lockTestFirstDB = "odh_t_lock_scope_a"
	lockTestOtherDB = "odh_t_lock_scope_b"
)

func TestAHeldMigrationLockOnOneDatabaseDoesNotBlockAnother(t *testing.T) {
	admin := os.Getenv(lockTestDSNEnv)
	if admin == "" {
		t.Skipf("%s is not set", lockTestDSNEnv)
	}

	adminDB := lockTestOpen(t, admin)
	for _, name := range []string{lockTestFirstDB, lockTestOtherDB} {
		lockTestStatement(t, adminDB, "DROP DATABASE IF EXISTS "+name)
		lockTestStatement(t, adminDB, "CREATE DATABASE "+name)
	}
	t.Cleanup(func() {
		for _, name := range []string{lockTestFirstDB, lockTestOtherDB} {
			_, _ = adminDB.ExecContext(context.Background(), "DROP DATABASE IF EXISTS "+name)
		}
	})

	holder := lockTestOpen(t, lockTestDatabaseDSN(t, admin, lockTestFirstDB))
	var acquired sql.NullInt64
	if err := holder.QueryRowContext(context.Background(), fmt.Sprintf("SELECT GET_LOCK(%s, 0)", mysqlLockScope)).Scan(&acquired); err != nil {
		t.Fatalf("take the migration lock of the first database: %v", err)
	}
	if acquired.Int64 != 1 {
		t.Fatal("the migration lock of the first database was not taken")
	}
	t.Cleanup(func() {
		_, _ = holder.ExecContext(context.Background(), fmt.Sprintf("SELECT RELEASE_LOCK(%s)", mysqlLockScope))
	})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	other, err := Open(ctx, lockTestDatabaseDSN(t, admin, lockTestOtherDB))
	if err != nil {
		t.Fatalf("open the other database: %v", err)
	}
	defer func() { _ = other.Close() }()
	if err := Migrate(ctx, other); err != nil {
		t.Fatalf("migrate a database whose lock nobody holds: %v", err)
	}

	blocked, err := Open(ctx, lockTestDatabaseDSN(t, admin, lockTestFirstDB))
	if err != nil {
		t.Fatalf("open the first database: %v", err)
	}
	defer func() { _ = blocked.Close() }()

	heldCtx, heldCancel := context.WithTimeout(context.Background(), time.Second)
	defer heldCancel()
	if err := Migrate(heldCtx, blocked); !errors.Is(err, ErrSchemaLock) {
		t.Fatalf("migrate the database whose lock is held: err = %v, want %v", err, ErrSchemaLock)
	}
}

func lockTestOpen(t *testing.T, dsn string) *sql.DB {
	t.Helper()

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatalf("open the lock test connection: %v", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func lockTestStatement(t *testing.T, db *sql.DB, statement string) {
	t.Helper()

	if _, err := db.ExecContext(context.Background(), statement); err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}

func lockTestDatabaseDSN(t *testing.T, admin string, name string) string {
	t.Helper()

	configuration, err := mysql.ParseDSN(admin)
	if err != nil {
		t.Fatalf("parse the mysql dsn: %v", err)
	}
	configuration.DBName = name
	return configuration.FormatDSN()
}
