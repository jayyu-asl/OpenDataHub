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

	"google.golang.org/grpc"

	"github.com/jayyu-asl/OpenDataHub/internal/agentchannel"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/compat"
	"github.com/jayyu-asl/OpenDataHub/internal/config"
	"github.com/jayyu-asl/OpenDataHub/internal/coverage"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/epoch"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/preflight"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilegepreflight"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/ui"
	"github.com/jayyu-asl/OpenDataHub/internal/version"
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
	ConfigPath    string
	Listener      net.Listener
	AgentListener net.Listener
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
	if identity == nil {
		return Refusal{Reason: "keystore: missing required field keystore.path"}
	}
	fingerprint, err := identity.Fingerprint()
	if err != nil {
		return Refusal{Reason: err.Error()}
	}
	slog.Info("manager identity loaded", "dns_name", identity.DNSName, "fingerprint", fingerprint)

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

	manifest, declared, err := roleManifest(cfg)
	if err != nil {
		return Refusal{Reason: err.Error()}
	}
	derivation := privilege.NewDerivation(manifest)

	var privilegePreflight *privilegepreflight.Service
	var recorder attempt.PrivilegeRecorder
	var privilegeGate operation.PrivilegeGate
	if declared {
		privilegePreflight, err = privilegepreflight.New(privilegepreflight.Options{DB: database, Manifest: manifest, Epoch: authority})
		if err != nil {
			return Refusal{Reason: "privilegepreflight: " + err.Error()}
		}
		recorder = privilegePreflight
		privilegeGate = privilegePreflight
	}

	retry := cfg.Retry.Policy()
	attempts, err := attempt.New(attempt.Options{DB: database, Epoch: authority, RetryMax: retry.MaxAutomatic, Derivation: derivation, Privileges: recorder})
	if err != nil {
		return Refusal{Reason: "attempt: " + err.Error()}
	}

	privilegeCoverage, err := coverageSource(database, cfg, manifest, declared)
	if err != nil {
		return Refusal{Reason: err.Error()}
	}
	var gate operation.CoverageGate
	if privilegeCoverage != nil {
		gate = privilegeCoverage
	}

	operations, err := operation.New(operation.Options{DB: database, Epoch: authority, Attempts: attempts, Coverage: gate, Derivation: derivation, Privileges: privilegeGate})
	if err != nil {
		return Refusal{Reason: "operation: " + err.Error()}
	}
	compatibility, err := compat.New(compat.Options{DB: database, Epoch: authority, Attempts: attempts, Version: version.Current().Version})
	if err != nil {
		return Refusal{Reason: "compat: " + err.Error()}
	}
	go attempts.RunSweeper(ctx, 0)

	go authority.Heartbeat(ctx)
	defer release(authority)

	shell, err := ui.New(cfg.BasePath)
	if err != nil {
		return Refusal{Reason: "ui: " + err.Error()}
	}

	inventoryService, err := inventory.New(inventory.Options{DB: database, Epoch: authority})
	if err != nil {
		return Refusal{Reason: "inventory: " + err.Error()}
	}

	channel, err := agentchannel.New(agentchannel.Options{
		DB:       database,
		Identity: *identity,
		Epoch:    authority,
		Attempts: attempts,
		Compat:   compatibility,
		Version:  version.Current().Version,
	})
	if err != nil {
		return Refusal{Reason: "agent: " + err.Error()}
	}
	channelTLS, err := agentchannel.ServerTLSConfig(*identity, time.Now().UTC())
	if err != nil {
		return Refusal{Reason: "agent: " + err.Error()}
	}

	listener := opts.Listener
	if listener == nil {
		listener, err = net.Listen("tcp", cfg.Listen)
		if err != nil {
			return Refusal{Reason: fmt.Sprintf("listen: cannot listen on %s", cfg.Listen)}
		}
	}
	agentListener := opts.AgentListener
	if agentListener == nil {
		agentListener, err = net.Listen("tcp", cfg.Agent.Listen)
		if err != nil {
			return Refusal{Reason: fmt.Sprintf("listen: cannot listen on %s", cfg.Agent.Listen)}
		}
	}

	deps := Dependencies{Store: database, Auth: service, Identity: identity, UI: shell, Epoch: authority, Inventory: inventoryService, Operation: operations, Coverage: privilegeCoverage, Preflight: privilegePreflight, Compat: compatibility}
	server := &http.Server{
		Handler:           Registry(deps).Handler(deps.Authorizer()),
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
	}

	return serve(ctx, server, listener, channel.GRPCServer(channelTLS), agentListener)
}

func roleManifest(cfg config.Config) (rolemanifest.Manifest, bool, error) {
	if cfg.RoleManifest.Path == "" {
		return rolemanifest.Manifest{}, false, nil
	}
	manifest, err := rolemanifest.Load(cfg.RoleManifest.Path, cfg.RoleManifest.SchemaPath)
	if err != nil {
		return rolemanifest.Manifest{}, false, err
	}
	return manifest, true, nil
}

func coverageSource(database *store.DB, cfg config.Config, manifest rolemanifest.Manifest, declared bool) (*coverage.Service, error) {
	if !declared {
		return nil, nil
	}

	pinned, err := distribution.Load(cfg.DistributionManifest.Path, cfg.DistributionManifest.SchemaPath)
	if err != nil {
		return nil, err
	}
	emitted, err := privilege.Emit(manifest, privilege.DistributionResolver(pinned))
	if err != nil {
		return nil, err
	}
	return coverage.New(coverage.Options{DB: database, Manifest: manifest, Emitted: emitted})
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

func serve(ctx context.Context, server *http.Server, listener net.Listener, channel *grpc.Server, agentListener net.Listener) error {
	served := make(chan error, 1)
	go func() {
		served <- server.Serve(listener)
	}()
	channelServed := make(chan error, 1)
	go func() {
		channelServed <- channel.Serve(agentListener)
	}()
	slog.Info("manager listening", "address", listener.Addr().String())
	slog.Info("agent channel listening", "address", agentListener.Addr().String())

	var failure error
	select {
	case err := <-served:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			failure = fmt.Errorf("app: cannot serve: %w", err)
		}
	case err := <-channelServed:
		if err != nil {
			failure = fmt.Errorf("app: cannot serve the agent channel: %w", err)
		}
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil && failure == nil {
		failure = fmt.Errorf("app: cannot shut down: %w", err)
	}
	channel.Stop()
	return failure
}
