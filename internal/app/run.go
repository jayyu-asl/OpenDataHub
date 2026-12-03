package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/config"
	"github.com/jayyu-asl/OpenDataHub/internal/epoch"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/preflight"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/ui"
)

const (
	databaseOpenTimeout    = 15 * time.Second
	databaseMigrateTimeout = 5 * time.Minute
	shutdownTimeout        = 15 * time.Second
	readHeaderTimeout      = 10 * time.Second
	idleTimeout            = 120 * time.Second
	epochReleaseTimeout    = 10 * time.Second
)

type Refusal struct {
	Reason string
}

func (r Refusal) Error() string {
	return r.Reason
}

type Options struct {
	ConfigPath string
	Listener   net.Listener
}

func Run(ctx context.Context, opts Options) error {
	if opts.ConfigPath == "" {
		return Refusal{Reason: "config: no config file given"}
	}

	cfg, err := config.Load(opts.ConfigPath)
	if err != nil {
		return Refusal{Reason: err.Error()}
	}

	if _, err := preflight.Check(preflight.Contract{
		ManifestPath: cfg.HostContract.Path,
		StateDir:     cfg.StateDir,
	}); err != nil {
		return Refusal{Reason: err.Error()}
	}

	identity, err := loadIdentity(ctx, cfg)
	if err != nil {
		return Refusal{Reason: err.Error()}
	}
	if identity != nil {
		fingerprint, err := identity.Fingerprint()
		if err != nil {
			return Refusal{Reason: err.Error()}
		}
		slog.Info("manager identity loaded", "dns_name", identity.DNSName, "fingerprint", fingerprint)
	}

	openCtx, cancel := context.WithTimeout(ctx, databaseOpenTimeout)
	defer cancel()

	database, err := store.Open(openCtx, cfg.Database.DSN)
	if err != nil {
		return Refusal{Reason: err.Error()}
	}
	defer func() { _ = database.Close() }()

	migrateCtx, cancelMigrate := context.WithTimeout(ctx, databaseMigrateTimeout)
	defer cancelMigrate()
	if err := store.Migrate(migrateCtx, database); err != nil {
		return Refusal{Reason: "migration: " + err.Error()}
	}

	epochPolicy := cfg.Epoch.Policy()
	authority, err := epoch.New(epoch.Options{DB: database, Lease: epochPolicy.Lease, Heartbeat: epochPolicy.Heartbeat})
	if err != nil {
		return Refusal{Reason: "epoch: " + err.Error()}
	}
	status, err := authority.Take(ctx)
	if err != nil {
		slog.Error("the manager cannot take the Controller Epoch; serving as standby", "error", err)
	} else {
		slog.Info("controller epoch", "role", status.Role, "epoch", status.Epoch, "holder", status.Holder)
	}

	policy := cfg.Auth.Policy()
	service, err := auth.New(auth.Options{
		DB:              database,
		SessionIdle:     policy.SessionIdle,
		SessionAbsolute: policy.SessionAbsolute,
		BootstrapTTL:    policy.BootstrapTTL,
		CookieSecure:    policy.CookieSecure,
		Epoch:           authority,
	})
	if err != nil {
		return Refusal{Reason: "auth: " + err.Error()}
	}

	operations, err := operation.New(operation.Options{DB: database, Epoch: authority})
	if err != nil {
		return Refusal{Reason: "operation: " + err.Error()}
	}

	go authority.Heartbeat(ctx)
	defer release(authority)

	shell, err := ui.New(cfg.BasePath)
	if err != nil {
		return Refusal{Reason: "ui: " + err.Error()}
	}

	listener := opts.Listener
	if listener == nil {
		listener, err = net.Listen("tcp", cfg.Listen)
		if err != nil {
			return Refusal{Reason: fmt.Sprintf("listen: cannot listen on %s", cfg.Listen)}
		}
	}

	deps := Dependencies{Store: database, Auth: service, Identity: identity, UI: shell, Epoch: authority, Operation: operations}
	server := &http.Server{
		Handler:           Registry(deps).Handler(deps.Authorizer()),
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
	}

	return serve(ctx, server, listener)
}

func loadIdentity(ctx context.Context, cfg config.Config) (*keystore.Identity, error) {
	if cfg.Keystore.Path == "" {
		return nil, nil
	}
	identity, err := keystore.Open(ctx, cfg.Keystore.Path, os.Getenv(config.EnvKeystorePassphrase), keystore.ExpectedDNSName(cfg.Controller.DNSName))
	if err != nil {
		return nil, err
	}
	return &identity, nil
}

func release(authority *epoch.Service) {
	ctx, cancel := context.WithTimeout(context.Background(), epochReleaseTimeout)
	defer cancel()
	if err := authority.Release(ctx); err != nil {
		slog.Error("cannot release the Controller Epoch", "error", err)
	}
}

func serve(ctx context.Context, server *http.Server, listener net.Listener) error {
	served := make(chan error, 1)
	go func() {
		served <- server.Serve(listener)
	}()
	slog.Info("manager listening", "address", listener.Addr().String())

	select {
	case err := <-served:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("app: cannot serve: %w", err)
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("app: cannot shut down: %w", err)
	}

	if err := <-served; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("app: cannot serve: %w", err)
	}
	return nil
}
