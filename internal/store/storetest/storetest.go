package storetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"sync"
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
	templatePrefix = "odh_tmpl_"
	openLimit      = 15 * time.Second
	serverLimit    = 30 * time.Second
)

type Database struct {
	Engine store.Engine
	Name   string
	DSN    string
}

type templateState struct {
	once sync.Once
	name string
	err  error
}

var templates = map[store.Engine]*templateState{
	store.EnginePostgres: {},
}

func Create(t *testing.T, engine store.Engine) Database {
	t.Helper()
	return newDatabase(t, engine, "")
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

	if template, cloned := templates[engine]; cloned {
		return newDatabase(t, engine, template.database(t, engine)).Open(t)
	}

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

	for _, engine := range DefaultEngines() {
		t.Run(string(engine), func(t *testing.T) { fn(t, Fresh(t, engine)) })
	}
}

func BothUnmigrated(t *testing.T, fn func(t *testing.T, database Database)) {
	t.Helper()

	for _, engine := range DefaultEngines() {
		t.Run(string(engine), func(t *testing.T) {
			fn(t, Create(t, engine))
		})
	}
}

func DefaultEngines() []store.Engine {
	return []store.Engine{store.EnginePostgres, store.EngineMySQL}
}

func newDatabase(t *testing.T, engine store.Engine, template string) Database {
	t.Helper()

	admin := adminDSN(t, engine)
	name := databaseName(t)
	statement := "CREATE DATABASE " + name
	if template != "" {
		statement = "CREATE DATABASE " + name + " TEMPLATE " + template
	}
	createDatabase(t, engine, admin, statement)
	t.Cleanup(func() { dropDatabase(t, engine, admin, name) })

	return Database{Engine: engine, Name: name, DSN: databaseDSN(t, engine, admin, name)}
}

func (s *templateState) database(t *testing.T, engine store.Engine) string {
	t.Helper()

	admin := adminDSN(t, engine)
	s.once.Do(func() {
		s.name, s.err = buildTemplate(engine, admin)
	})
	if s.err != nil {
		unavailable(t, engine, "build the %s template: %v", engine, s.err)
	}
	return s.name
}

func buildTemplate(engine store.Engine, admin string) (string, error) {
	name, err := newDatabaseName(templatePrefix)
	if err != nil {
		return "", err
	}
	if err := runAdmin(engine, admin, "CREATE DATABASE "+name); err != nil {
		return "", err
	}

	dsn, err := dsnFor(engine, admin, name)
	if err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(context.Background(), serverLimit)
	defer cancel()

	db, err := store.Open(ctx, dsn)
	if err != nil {
		return "", err
	}
	if err := store.Migrate(ctx, db); err != nil {
		_ = db.Close()
		return "", err
	}
	if err := db.Close(); err != nil {
		return "", err
	}
	return name, nil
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

	name, err := newDatabaseName(databasePrefix)
	if err != nil {
		t.Fatalf("draw a database name: %v", err)
	}
	return name
}

func newDatabaseName(prefix string) (string, error) {
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(suffix), nil
}

func createDatabase(t *testing.T, engine store.Engine, admin string, statement string) {
	t.Helper()

	if err := runAdmin(engine, admin, statement); err != nil {
		unavailable(t, engine, "%v", err)
	}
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

func runAdmin(engine store.Engine, admin string, statement string) error {
	ctx, cancel := context.WithTimeout(context.Background(), serverLimit)
	defer cancel()

	db, err := store.Open(ctx, admin)
	if err != nil {
		return fmt.Errorf("open the server: %w", err)
	}
	defer func() { _ = db.Close() }()

	if _, err := db.SQL().ExecContext(ctx, statement); err != nil {
		return fmt.Errorf("%s: %w", statement, err)
	}
	return nil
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

	dsn, err := dsnFor(engine, admin, name)
	if err != nil {
		t.Fatalf("build the %s dsn for the database %s: %v", engine, name, err)
	}
	return dsn
}

func dsnFor(engine store.Engine, admin string, name string) (string, error) {
	if engine == store.EnginePostgres {
		parsed, err := url.Parse(admin)
		if err != nil {
			return "", fmt.Errorf("parse the postgres dsn: %w", err)
		}
		parsed.Path = "/" + name
		return parsed.String(), nil
	}

	configuration, err := mysql.ParseDSN(admin)
	if err != nil {
		return "", fmt.Errorf("parse the mysql dsn: %w", err)
	}
	configuration.DBName = name
	return configuration.FormatDSN(), nil
}
