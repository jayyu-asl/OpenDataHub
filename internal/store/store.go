package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
)

type Engine string

const (
	EnginePostgres Engine = "postgres"
	EngineMySQL    Engine = "mysql"
)

var ErrUnknownDSN = errors.New("store: unknown dsn shape")

type DB struct {
	db     *sql.DB
	engine Engine
	dsn    string
}

func EngineFromDSN(dsn string) (Engine, error) {
	if strings.Contains(dsn, "://") {
		if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
			return EnginePostgres, nil
		}
		return "", ErrUnknownDSN
	}
	if _, err := mysql.ParseDSN(dsn); err != nil {
		return "", ErrUnknownDSN
	}
	return EngineMySQL, nil
}

func Open(ctx context.Context, dsn string) (*DB, error) {
	engine, err := EngineFromDSN(dsn)
	if err != nil {
		return nil, err
	}

	var handle *sql.DB
	switch engine {
	case EnginePostgres:
		handle, err = sql.Open("pgx", dsn)
	case EngineMySQL:
		var prepared string
		prepared, err = utcMySQLDSN(dsn)
		if err != nil {
			return nil, err
		}
		handle, err = sql.Open("mysql", prepared)
	}
	if err != nil {
		return nil, fmt.Errorf("store: cannot open database: %w", err)
	}

	handle.SetMaxOpenConns(16)
	handle.SetMaxIdleConns(4)
	handle.SetConnMaxLifetime(30 * time.Minute)

	if err := handle.PingContext(ctx); err != nil {
		_ = handle.Close()
		return nil, fmt.Errorf("store: database unreachable: %w", err)
	}

	return &DB{db: handle, engine: engine, dsn: dsn}, nil
}

func (d *DB) SQL() *sql.DB {
	return d.db
}

func (d *DB) Engine() Engine {
	return d.engine
}

func (d *DB) Rebind(query string) string {
	return rebind(d.engine, query)
}

func Bind(engine Engine, query string) string {
	return rebind(engine, query)
}

func rebind(engine Engine, query string) string {
	if engine != EnginePostgres {
		return query
	}

	var builder strings.Builder
	builder.Grow(len(query) + 8)
	index := 0
	for _, char := range query {
		if char == '?' {
			index++
			builder.WriteString("$")
			builder.WriteString(strconv.Itoa(index))
			continue
		}
		builder.WriteRune(char)
	}
	return builder.String()
}

func (d *DB) Now(ctx context.Context) (time.Time, error) {
	var now time.Time
	if err := d.db.QueryRowContext(ctx, "SELECT CURRENT_TIMESTAMP(6)").Scan(&now); err != nil {
		return time.Time{}, fmt.Errorf("store: cannot read the database clock: %w", err)
	}
	return now.UTC(), nil
}

func (d *DB) WithTx(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	tx, err := d.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return fmt.Errorf("store: cannot begin a read committed transaction: %w", err)
	}

	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	if err := fn(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: cannot commit transaction: %w", err)
	}
	committed = true
	return nil
}

func (d *DB) Close() error {
	return d.db.Close()
}

func IsDuplicateKey(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505"
	}
	var myErr *mysql.MySQLError
	if errors.As(err, &myErr) {
		return myErr.Number == 1062
	}
	return false
}

func IsDeadlock(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "40P01"
	}
	var myErr *mysql.MySQLError
	if errors.As(err, &myErr) {
		return myErr.Number == 1213
	}
	return false
}

func IsLockWaitTimeout(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "55P03"
	}
	var myErr *mysql.MySQLError
	if errors.As(err, &myErr) {
		return myErr.Number == 1205
	}
	return false
}

func RetryDeadlock(ctx context.Context, attempts int, fn func() error) error {
	if attempts < 1 {
		attempts = 1
	}

	var err error
	for attempt := 1; attempt <= attempts; attempt++ {
		err = fn()
		if err == nil {
			return nil
		}
		if !IsDeadlock(err) {
			return err
		}
		if attempt == attempts {
			return err
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt) * 5 * time.Millisecond):
		}
	}
	return err
}

func utcMySQLDSN(dsn string) (string, error) {
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		return "", ErrUnknownDSN
	}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	if cfg.Params == nil {
		cfg.Params = map[string]string{}
	}
	cfg.Params["time_zone"] = "'+00:00'"
	return cfg.FormatDSN(), nil
}
