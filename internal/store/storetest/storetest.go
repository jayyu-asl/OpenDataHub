package storetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	PostgresDSNEnv = "ODH_TEST_POSTGRES_DSN"
	MySQLDSNEnv    = "ODH_TEST_MYSQL_DSN"
	RequireDBEnv   = "ODH_TEST_REQUIRE_DB"
	databasePrefix = "odh_t_"
	openLimit      = 15 * time.Second
	serverLimit    = 30 * time.Second
)

type Database struct {
	Engine store.Engine
	Name   string
	DSN    string
}

func Create(t *testing.T, engine store.Engine) Database {
	t.Helper()

	admin := adminDSN(t, engine)
	name := databaseName(t)
	createDatabase(t, engine, admin, name)
	t.Cleanup(func() { dropDatabase(t, engine, admin, name) })

	return Database{Engine: engine, Name: name, DSN: databaseDSN(t, engine, admin, name)}
}

func (d Database) Open(t *testing.T) *store.DB {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), openLimit)
	defer cancel()

	db, err := store.Open(ctx, d.DSN)
	if err != nil {
		t.Fatalf("open the %s database %s: %v", d.Engine, d.Name, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func Fresh(t *testing.T, engine store.Engine) *store.DB {
	t.Helper()

	database := Create(t, engine)
	db := database.Open(t)

	ctx, cancel := context.WithTimeout(context.Background(), serverLimit)
	defer cancel()
	if err := store.Migrate(ctx, db); err != nil {
		t.Fatalf("migrate the %s database %s: %v", engine, database.Name, err)
	}
	return db
}

func Postgres(t *testing.T) *store.DB {
	t.Helper()
	return Fresh(t, store.EnginePostgres)
}

func MySQL(t *testing.T) *store.DB {
	t.Helper()
	return Fresh(t, store.EngineMySQL)
}

func Both(t *testing.T, fn func(t *testing.T, db *store.DB)) {
	t.Helper()

	t.Run(string(store.EnginePostgres), func(t *testing.T) { fn(t, Postgres(t)) })
	t.Run(string(store.EngineMySQL), func(t *testing.T) { fn(t, MySQL(t)) })
}

func BothUnmigrated(t *testing.T, fn func(t *testing.T, database Database)) {
	t.Helper()

	for _, engine := range engines() {
		t.Run(string(engine), func(t *testing.T) {
			fn(t, Create(t, engine))
		})
	}
}

func engines() []store.Engine {
	return []store.Engine{store.EnginePostgres, store.EngineMySQL}
}

func adminDSN(t *testing.T, engine store.Engine) string {
	t.Helper()

	variable := PostgresDSNEnv
	if engine == store.EngineMySQL {
		variable = MySQLDSNEnv
	}
	dsn := os.Getenv(variable)
	if dsn != "" {
		return dsn
	}
	if os.Getenv(RequireDBEnv) == "1" {
		t.Fatalf("%s is not set and %s=1: the database contract is not executing", variable, RequireDBEnv)
	}
	t.Skipf("%s is not set", variable)
	return ""
}

func databaseName(t *testing.T) string {
	t.Helper()

	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatalf("draw a database name: %v", err)
	}
	return databasePrefix + hex.EncodeToString(suffix)
}

func createDatabase(t *testing.T, engine store.Engine, admin string, name string) {
	t.Helper()

	runAdmin(t, engine, admin, "CREATE DATABASE "+name)
}

func dropDatabase(t *testing.T, engine store.Engine, admin string, name string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), serverLimit)
	defer cancel()

	db, err := store.Open(ctx, admin)
	if err != nil {
		t.Logf("drop the %s database %s: %v", engine, name, err)
		return
	}
	defer func() { _ = db.Close() }()

	if _, err := db.SQL().ExecContext(ctx, "DROP DATABASE IF EXISTS "+name); err != nil {
		t.Logf("drop the %s database %s: %v", engine, name, err)
	}
}

func runAdmin(t *testing.T, engine store.Engine, admin string, statement string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), serverLimit)
	defer cancel()

	db, err := store.Open(ctx, admin)
	if err != nil {
		unavailable(t, engine, "open the server: %v", err)
	}
	defer func() { _ = db.Close() }()

	if _, err := db.SQL().ExecContext(ctx, statement); err != nil {
		unavailable(t, engine, "%s: %v", statement, err)
	}
}

func unavailable(t *testing.T, engine store.Engine, format string, arguments ...any) {
	t.Helper()

	reason := fmt.Sprintf(format, arguments...)
	if os.Getenv(RequireDBEnv) == "1" {
		t.Fatalf("the %s server is not usable: %s", engine, reason)
	}
	t.Skipf("the %s server is not usable: %s", engine, reason)
}

func databaseDSN(t *testing.T, engine store.Engine, admin string, name string) string {
	t.Helper()

	if engine == store.EnginePostgres {
		parsed, err := url.Parse(admin)
		if err != nil {
			t.Fatalf("parse the postgres dsn: %v", err)
		}
		parsed.Path = "/" + name
		return parsed.String()
	}

	configuration, err := mysql.ParseDSN(admin)
	if err != nil {
		t.Fatalf("parse the mysql dsn: %v", err)
	}
	configuration.DBName = name
	return configuration.FormatDSN()
}
