package store_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	postgresDSNEnv = "ODH_TEST_POSTGRES_DSN"
	mysqlDSNEnv    = "ODH_TEST_MYSQL_DSN"
	requireDBEnv   = "ODH_TEST_REQUIRE_DB"
)

func TestEngineFromDSN(t *testing.T) {
	cases := []struct {
		name   string
		dsn    string
		engine store.Engine
	}{
		{name: "postgres url", dsn: "postgres://odh:odh@db:5432/odh?sslmode=disable", engine: store.EnginePostgres},
		{name: "postgresql url", dsn: "postgresql://odh@db/odh", engine: store.EnginePostgres},
		{name: "mysql dsn", dsn: "odh:odh@tcp(db:3306)/odh?parseTime=true", engine: store.EngineMySQL},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			engine, err := store.EngineFromDSN(tc.dsn)
			if err != nil {
				t.Fatalf("detect engine: %v", err)
			}
			if engine != tc.engine {
				t.Fatalf("engine = %q, want %q", engine, tc.engine)
			}
		})
	}
}

func TestEngineFromDSNRejectsAnUnknownShape(t *testing.T) {
	for _, dsn := range []string{"sqlite3:///tmp/odh.db", "http://db/odh", "not a dsn"} {
		_, err := store.EngineFromDSN(dsn)
		if !errors.Is(err, store.ErrUnknownDSN) {
			t.Fatalf("dsn %q: err = %v, want ErrUnknownDSN", dsn, err)
		}
		if err == nil || err.Error() != "store: unknown dsn shape" {
			t.Fatalf("dsn %q: reason = %v, want the named reason", dsn, err)
		}
	}
}

func TestDuplicateKeyClassification(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "postgres unique violation", err: &pgconn.PgError{Code: "23505"}, want: true},
		{name: "mysql duplicate entry", err: &mysql.MySQLError{Number: 1062}, want: true},
		{name: "wrapped mysql duplicate entry", err: fmt.Errorf("insert: %w", &mysql.MySQLError{Number: 1062}), want: true},
		{name: "postgres deadlock", err: &pgconn.PgError{Code: "40P01"}, want: false},
		{name: "unrelated", err: errors.New("boom"), want: false},
		{name: "nothing", err: nil, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := store.IsDuplicateKey(tc.err); got != tc.want {
				t.Fatalf("IsDuplicateKey = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDeadlockAndLockWaitClassification(t *testing.T) {
	cases := []struct {
		name          string
		err           error
		deadlock      bool
		lockWaitTimit bool
	}{
		{name: "postgres deadlock", err: &pgconn.PgError{Code: "40P01"}, deadlock: true},
		{name: "mysql deadlock", err: &mysql.MySQLError{Number: 1213}, deadlock: true},
		{name: "wrapped postgres deadlock", err: fmt.Errorf("tx: %w", &pgconn.PgError{Code: "40P01"}), deadlock: true},
		{name: "postgres lock not available", err: &pgconn.PgError{Code: "55P03"}, lockWaitTimit: true},
		{name: "mysql lock wait timeout", err: &mysql.MySQLError{Number: 1205}, lockWaitTimit: true},
		{name: "unrelated", err: errors.New("boom")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := store.IsDeadlock(tc.err); got != tc.deadlock {
				t.Fatalf("IsDeadlock = %v, want %v", got, tc.deadlock)
			}
			if got := store.IsLockWaitTimeout(tc.err); got != tc.lockWaitTimit {
				t.Fatalf("IsLockWaitTimeout = %v, want %v", got, tc.lockWaitTimit)
			}
		})
	}
}

func TestRetryDeadlockRetriesUntilSuccess(t *testing.T) {
	calls := 0
	err := store.RetryDeadlock(context.Background(), 3, func() error {
		calls++
		if calls < 3 {
			return &pgconn.PgError{Code: "40P01"}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if calls != 3 {
		t.Fatalf("calls = %d, want 3", calls)
	}
}

func TestRetryDeadlockGivesUpAndPassesOtherErrorsThrough(t *testing.T) {
	calls := 0
	err := store.RetryDeadlock(context.Background(), 2, func() error {
		calls++
		return &mysql.MySQLError{Number: 1213}
	})
	if !store.IsDeadlock(err) {
		t.Fatalf("err = %v, want the deadlock to be returned", err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}

	calls = 0
	boom := errors.New("boom")
	err = store.RetryDeadlock(context.Background(), 3, func() error {
		calls++
		return boom
	})
	if !errors.Is(err, boom) || calls != 1 {
		t.Fatalf("err = %v after %d calls, want the original error after one call", err, calls)
	}
}

func TestRetryDeadlockStopsWhenTheContextIsDone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	calls := 0
	err := store.RetryDeadlock(ctx, 5, func() error {
		calls++
		return &mysql.MySQLError{Number: 1213}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}

func openDatabase(t *testing.T, engine store.Engine) *store.DB {
	t.Helper()

	variable := postgresDSNEnv
	if engine == store.EngineMySQL {
		variable = mysqlDSNEnv
	}
	dsn := os.Getenv(variable)
	required := os.Getenv(requireDBEnv) == "1"

	if dsn == "" {
		if required {
			t.Fatalf("%s is not set and %s=1: the database contract is not executing", variable, requireDBEnv)
		}
		t.Skipf("%s is not set", variable)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	db, err := store.Open(ctx, dsn)
	if err != nil {
		if required {
			t.Fatalf("open %s: %v", engine, err)
		}
		t.Skipf("cannot reach %s: %v", engine, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func eachEngine(t *testing.T, check func(t *testing.T, db *store.DB)) {
	t.Helper()

	for _, engine := range []store.Engine{store.EnginePostgres, store.EngineMySQL} {
		t.Run(string(engine), func(t *testing.T) {
			check(t, openDatabase(t, engine))
		})
	}
}

func TestOpenReportsTheEngineItOpened(t *testing.T) {
	eachEngine(t, func(t *testing.T, db *store.DB) {
		if db.SQL() == nil {
			t.Fatal("SQL() returned nil")
		}
	})
}

func TestNowComesFromTheDatabaseClock(t *testing.T) {
	eachEngine(t, func(t *testing.T, db *store.DB) {
		now, err := db.Now(context.Background())
		if err != nil {
			t.Fatalf("now: %v", err)
		}
		if delta := time.Since(now); delta > 5*time.Minute || delta < -5*time.Minute {
			t.Fatalf("database clock %s is not within five minutes of %s", now, time.Now())
		}
		if now.Location() != time.UTC {
			t.Fatalf("database clock location = %s, want UTC", now.Location())
		}
	})
}

func TestRebindRewritesPlaceholdersForTheEngine(t *testing.T) {
	eachEngine(t, func(t *testing.T, db *store.DB) {
		got := db.Rebind("SELECT * FROM operation WHERE id = ? AND epoch = ?")
		if db.Engine() == store.EnginePostgres {
			want := "SELECT * FROM operation WHERE id = $1 AND epoch = $2"
			if got != want {
				t.Fatalf("rebind = %q, want %q", got, want)
			}
			return
		}
		want := "SELECT * FROM operation WHERE id = ? AND epoch = ?"
		if got != want {
			t.Fatalf("rebind = %q, want %q", got, want)
		}
	})
}

func TestWithTxReadsDataCommittedByAnotherTransaction(t *testing.T) {
	eachEngine(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		table := "tx_isolation_probe"
		selectQuery := "SELECT value FROM " + table + " WHERE id = 1"
		updateQuery := db.Rebind("UPDATE " + table + " SET value = ? WHERE id = ?")

		if _, err := db.SQL().ExecContext(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
			t.Fatalf("drop probe table: %v", err)
		}
		if _, err := db.SQL().ExecContext(ctx, "CREATE TABLE "+table+" (id int NOT NULL PRIMARY KEY, value varchar(64) NOT NULL)"); err != nil {
			t.Fatalf("create probe table: %v", err)
		}
		t.Cleanup(func() {
			_, _ = db.SQL().ExecContext(context.Background(), "DROP TABLE IF EXISTS "+table)
		})
		if _, err := db.SQL().ExecContext(ctx, db.Rebind("INSERT INTO "+table+" (id, value) VALUES (?, ?)"), 1, "old"); err != nil {
			t.Fatalf("seed probe table: %v", err)
		}

		var before, after string
		err := db.WithTx(ctx, func(ctx context.Context, reader *sql.Tx) error {
			if err := reader.QueryRowContext(ctx, selectQuery).Scan(&before); err != nil {
				return err
			}
			if err := db.WithTx(ctx, func(ctx context.Context, writer *sql.Tx) error {
				_, err := writer.ExecContext(ctx, updateQuery, "new", 1)
				return err
			}); err != nil {
				return err
			}
			return reader.QueryRowContext(ctx, selectQuery).Scan(&after)
		})
		if err != nil {
			t.Fatalf("transaction: %v", err)
		}
		if before != "old" {
			t.Fatalf("value before the commit = %q, want old", before)
		}
		if after != "new" {
			t.Fatalf("value after the commit = %q, want new: the transaction is not read committed", after)
		}
	})
}

func TestWithTxCommitsOnSuccessAndRollsBackOnError(t *testing.T) {
	eachEngine(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()

		if _, err := db.SQL().ExecContext(ctx, "CREATE TEMPORARY TABLE tx_probe (code text NOT NULL)"); err != nil {
			t.Fatalf("create probe table: %v", err)
		}

		err := db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, db.Rebind("INSERT INTO tx_probe (code) VALUES (?)"), "kept")
			return err
		})
		if err != nil {
			t.Fatalf("commit transaction: %v", err)
		}

		boom := errors.New("boom")
		err = db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, db.Rebind("INSERT INTO tx_probe (code) VALUES (?)"), "dropped"); err != nil {
				return err
			}
			return boom
		})
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want the callback error", err)
		}

		var kept, dropped int
		if err := db.SQL().QueryRowContext(ctx, "SELECT count(*) FROM tx_probe WHERE code = 'kept'").Scan(&kept); err != nil {
			t.Fatalf("count kept: %v", err)
		}
		if err := db.SQL().QueryRowContext(ctx, "SELECT count(*) FROM tx_probe WHERE code = 'dropped'").Scan(&dropped); err != nil {
			t.Fatalf("count dropped: %v", err)
		}
		if kept != 1 {
			t.Fatalf("kept rows = %d, want 1", kept)
		}
		if dropped != 0 {
			t.Fatalf("dropped rows = %d, want 0", dropped)
		}
	})
}

func TestDuplicateKeyIsClassifiedFromARealDatabase(t *testing.T) {
	eachEngine(t, func(t *testing.T, db *store.DB) {
		err := db.WithTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "CREATE TEMPORARY TABLE dup_probe (code varchar(64) NOT NULL PRIMARY KEY)"); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, db.Rebind("INSERT INTO dup_probe (code) VALUES (?)"), "same"); err != nil {
				return err
			}
			_, dupe := tx.ExecContext(ctx, db.Rebind("INSERT INTO dup_probe (code) VALUES (?)"), "same")
			return dupe
		})
		if err == nil {
			t.Fatal("the duplicate insert did not fail")
		}
		if !store.IsDuplicateKey(err) {
			t.Fatalf("classification of %v = false, want a duplicate key", err)
		}
	})
}
