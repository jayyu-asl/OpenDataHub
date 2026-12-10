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

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter/zookeeper"
	"github.com/jayyu-asl/OpenDataHub/internal/agentchannel"
	"github.com/jayyu-asl/OpenDataHub/internal/agentcommand"
	"github.com/jayyu-asl/OpenDataHub/internal/agenttarget"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/bootstrap"
	"github.com/jayyu-asl/OpenDataHub/internal/compat"
	"github.com/jayyu-asl/OpenDataHub/internal/component"
	"github.com/jayyu-asl/OpenDataHub/internal/config"
	"github.com/jayyu-asl/OpenDataHub/internal/configuration"
	"github.com/jayyu-asl/OpenDataHub/internal/coverage"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/delivery"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/epoch"
	"github.com/jayyu-asl/OpenDataHub/internal/handoff"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/preflight"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilegepreflight"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/roleprep"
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
	Trust         distribution.Trust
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

	trust := opts.Trust
	if trust.IsZero() {
		trust = distribution.PinnedTrust()
	}
	signed, distributed, err := distributionManifest(cfg, trust)
	if err != nil {
		return Refusal{Reason: err.Error()}
	}
	definitions, err := definitionRegistry(cfg, signed, distributed)
	if err != nil {
		return Refusal{Reason: err.Error()}
	}
	slog.Info("component definitions loaded", "count", definitions.Len())
	adapters, err := adapter.NewRegistry()
	if err != nil {
		return Refusal{Reason: "adapter: " + err.Error()}
	}

	manifest, declared, err := roleManifest(cfg, definitions)
	if err != nil {
		return Refusal{Reason: err.Error()}
	}
	derivation := privilege.NewDerivation(manifest)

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

	privilegeSource, err := loadPrivilegeSource(cfg, manifest, declared, trust, signed, distributed)
	if err != nil {
		return Refusal{Reason: err.Error()}
	}
	if privilegeSource != nil {
		if gaps := coverage.Deployment(privilegeSource.manifest, privilegeSource.emitted); len(gaps) != 0 {
			return Refusal{Reason: fmt.Sprintf("coverage: %s: %s/%s lacks %s", coverage.ReasonRoleNotCovered, gaps[0].Role, gaps[0].Instance, gaps[0].Entry)}
		}
	}

	privilegeCoverage, err := coverageService(database, privilegeSource)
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

	bootstrapService, err := bootstrapSource(database, authority, cfg, identity, privilegeSource, inventoryService, attempts, operations)
	if err != nil {
		return Refusal{Reason: err.Error()}
	}

	rolePreparationService, err := rolePreparationSource(database, authority, cfg, privilegeSource, inventoryService, attempts, operations)
	if err != nil {
		return Refusal{Reason: err.Error()}
	}

	commands, err := agentcommand.New(agentcommand.Options{Operations: operations, Attempts: attempts})
	if err != nil {
		return Refusal{Reason: "agent: " + err.Error()}
	}

	deliveryService, err := deliverySource(database, authority, cfg, privilegeSource, inventoryService, attempts, operations, commands)
	if err != nil {
		return Refusal{Reason: "delivery: " + err.Error()}
	}

	payloadRoot := ""
	if distributed {
		if reference, err := signed.Manifest.Resolve(zookeeper.Artifact); err == nil {
			payloadRoot = reference.PayloadRoot
		}
	}
	configurationService, err := configuration.New(configurationOptions(database, authority, cfg, definitions, manifest, declared, privilegeSource, inventoryService, attempts, operations, commands))
	if err != nil {
		return Refusal{Reason: "configuration: " + err.Error()}
	}

	componentService, err := componentSource(database, definitions, inventoryService, attempts, operations, payloadRoot, configurationService, commands)
	if err != nil {
		return Refusal{Reason: "component: " + err.Error()}
	}
	if componentService.Bound() {
		configurationService.BindObservation(func(ctx context.Context, identity definition.Identity, service, role, instance string, host inventory.Host) (adapter.Observation, error) {
			return componentService.Observe(ctx, component.Locator{Cluster: host.Cluster, HostID: host.HostID, Service: service, Role: role, Instance: instance})
		})
	}

	handoffService, err := handoffSource(database, privilegeSource, inventoryService, privilegePreflight, rolePreparationService, deliveryService)
	if err != nil {
		return Refusal{Reason: "handoff: " + err.Error()}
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

	deps := Dependencies{Store: database, Auth: service, Identity: identity, UI: shell, Epoch: authority, Inventory: inventoryService, Operation: operations, Coverage: privilegeCoverage, Preflight: privilegePreflight, Bootstrap: bootstrapService, RolePrep: rolePreparationService, Delivery: deliveryService, Component: componentService, Configuration: configurationService, Handoff: handoffService, Compat: compatibility, Definitions: definitionPins(cfg, definitions, adapters, signed, distributed)}
	server := &http.Server{
		Handler:           Registry(deps).Handler(deps.Authorizer()),
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
	}

	return serve(ctx, server, listener, channel.GRPCServer(channelTLS), agentListener)
}

func configurationOptions(database *store.DB, authority *epoch.Service, cfg config.Config, definitions definition.Registry, manifest rolemanifest.Manifest, declared bool, source *privilegeSources, hosts *inventory.Service, attempts *attempt.Manager, operations *operation.Service, commands *agentcommand.Service) configuration.Options {
	options := configuration.Options{
		DB:             database,
		Definitions:    definitions,
		DefinitionRoot: cfg.Definitions.Path,
		Operations:     operations,
		Attempts:       attempts,
		Inventory:      hosts,
		Epoch:          authority,
	}
	if !declared || source == nil || commands == nil {
		return options
	}
	placed := manifest
	options.Manifest = &placed
	options.Target = func(ctx context.Context, request configuration.TargetRequest) (adapter.Target, error) {
		return agenttarget.New(agenttarget.Options{
			Commands:      commands,
			Scope:         request.Cluster,
			Hostname:      request.Host.DNSName,
			Operation:     request.Operation,
			Actor:         request.Actor,
			Effective:     request.Effective,
			CorrelationID: request.CorrelationID,
		}), nil
	}
	return options
}

func distributionManifest(cfg config.Config, trust distribution.Trust) (distribution.SignedManifest, bool, error) {
	if cfg.DistributionManifest.Path == "" {
		return distribution.SignedManifest{}, false, nil
	}
	signed, err := distribution.LoadVerified(cfg.DistributionManifest.Path, cfg.DistributionManifest.SchemaPath, trust)
	if err != nil {
		return distribution.SignedManifest{}, false, err
	}
	return signed, true, nil
}

func componentSource(database *store.DB, definitions definition.Registry, inventoryService *inventory.Service, attempts *attempt.Manager, operations *operation.Service, payloadRoot string, rendered component.RenderedValues, commands *agentcommand.Service) (*component.Service, error) {
	adapters, err := componentAdapters(definitions, payloadRoot)
	if err != nil {
		return nil, err
	}
	options := component.Options{
		Inventory:   inventoryService,
		Attempts:    attempts,
		Operations:  operations,
		Definitions: definitions,
		Adapters:    adapters,
		Target:      ComponentTarget(commands),
		Rendered:    rendered,
		DB:          database,
	}
	return component.New(options)
}

func ComponentTarget(commands *agentcommand.Service) component.TargetBinder {
	return func(ctx context.Context, host inventory.Host, operation string) (adapter.Target, error) {
		principal, _ := api.PrincipalFrom(ctx)
		actor := principal.Identity
		if actor == "" {
			actor = attempt.HolderManager
		}
		return agenttarget.New(agenttarget.Options{
			Commands:  commands,
			Scope:     host.Cluster,
			Hostname:  host.DNSName,
			Operation: operation,
			Actor:     actor,
			Effective: principal.Effective,
		}), nil
	}
}

func componentAdapters(definitions definition.Registry, payloadRoot string) (*adapter.Registry, error) {
	identity := definition.Identity{ID: zookeeper.ID, Major: zookeeper.Version}
	declaration, declared := definitions.Lookup(identity)
	if !declared {
		return adapter.NewRegistry()
	}
	selected, err := zookeeper.New(declaration, zookeeper.Options{PayloadRoot: payloadRoot})
	if err != nil {
		return nil, err
	}
	return adapter.NewRegistry(selected)
}

func definitionRegistry(cfg config.Config, signed distribution.SignedManifest, distributed bool) (definition.Registry, error) {
	if cfg.Definitions.Path == "" {
		return definition.Registry{}, nil
	}
	if !distributed {
		return definition.Registry{}, Refusal{Reason: "definitions: a definition is loaded only through its pin in the distribution manifest, and distribution_manifest is not configured"}
	}
	return definition.LoadPinned(cfg.Definitions.Path, cfg.Definitions.SchemaPath, signed.Manifest)
}

func definitionPins(cfg config.Config, definitions definition.Registry, adapters *adapter.Registry, signed distribution.SignedManifest, distributed bool) *DefinitionPins {
	if cfg.Definitions.Path == "" || !distributed {
		return nil
	}
	return NewDefinitionPins(definitions, adapters, signed.Manifest)
}

func roleManifest(cfg config.Config, definitions definition.Registry) (rolemanifest.Manifest, bool, error) {
	if cfg.RoleManifest.Path == "" {
		return rolemanifest.Manifest{}, false, nil
	}
	source, err := os.ReadFile(cfg.RoleManifest.Path)
	if err != nil {
		return rolemanifest.Manifest{}, false, fmt.Errorf("rolemanifest: unreadable: %s", cfg.RoleManifest.Path)
	}
	schemaSource, err := os.ReadFile(cfg.RoleManifest.SchemaPath)
	if err != nil {
		return rolemanifest.Manifest{}, false, fmt.Errorf("rolemanifest: unreadable: %s", cfg.RoleManifest.SchemaPath)
	}
	manifest, err := rolemanifest.Parse(source, schemaSource)
	if err != nil {
		return rolemanifest.Manifest{}, false, err
	}
	if definitions.Len() == 0 {
		return manifest, true, nil
	}
	generated, err := rolemanifest.Generate(definitions.All(), rolemanifest.PlatformOf(manifest))
	if err != nil {
		return rolemanifest.Manifest{}, false, err
	}
	if err := rolemanifest.Verify(source, generated); err != nil {
		return rolemanifest.Manifest{}, false, err
	}
	return manifest, true, nil
}

type privilegeSources struct {
	manifest       rolemanifest.Manifest
	emitted        privilege.Emitted
	pinned         distribution.Manifest
	verification   distribution.Verification
	manifestPath   string
	schemaPath     string
	manifestSource []byte
	schemaSource   []byte
}

func loadPrivilegeSource(cfg config.Config, manifest rolemanifest.Manifest, declared bool, trust distribution.Trust, signed distribution.SignedManifest, distributed bool) (*privilegeSources, error) {
	if !declared {
		return nil, nil
	}
	if !distributed {
		return nil, Refusal{Reason: "role_manifest: the distribution manifest is not configured"}
	}

	pinned := signed.Manifest
	emitted, err := privilege.Emit(manifest, privilege.DistributionResolver(pinned))
	if err != nil {
		return nil, err
	}
	manifestSource, err := os.ReadFile(cfg.RoleManifest.Path)
	if err != nil {
		return nil, err
	}
	schemaSource, err := os.ReadFile(cfg.RoleManifest.SchemaPath)
	if err != nil {
		return nil, err
	}
	return &privilegeSources{
		manifest: manifest,
		emitted:  emitted,
		pinned:   pinned,
		verification: distribution.Verification{
			Distribution: pinned.Distribution.ID,
			Source:       signed.Source,
			SchemaSource: signed.SchemaSource,
			Signature:    signed.Signature,
			Trust:        trust,
		},
		manifestPath:   cfg.RoleManifest.Path,
		schemaPath:     cfg.RoleManifest.SchemaPath,
		manifestSource: manifestSource,
		schemaSource:   schemaSource,
	}, nil
}

func coverageService(database *store.DB, source *privilegeSources) (*coverage.Service, error) {
	if source == nil {
		return nil, nil
	}
	return coverage.New(coverage.Options{DB: database, Manifest: source.manifest, Emitted: source.emitted})
}

func deliverySource(database *store.DB, authority *epoch.Service, cfg config.Config, source *privilegeSources, hosts *inventory.Service, attempts *attempt.Manager, operations *operation.Service, commands *agentcommand.Service) (*delivery.Service, error) {
	if source == nil || cfg.DistributionManifest.MediaRoot == "" {
		return nil, nil
	}

	return delivery.New(delivery.Options{
		DB:                 database,
		Epoch:              authority,
		Inventory:          hosts,
		Attempts:           attempts,
		Operations:         operations,
		Manifest:           source.manifest,
		Verification:       source.verification,
		MediaRoot:          cfg.DistributionManifest.MediaRoot,
		RoleManifest:       source.manifestSource,
		RoleManifestSchema: source.schemaSource,
		Target: func(host inventory.Host, label string, principal api.Principal, correlationID string) adapter.Target {
			return agenttarget.New(agenttarget.Options{
				Commands:      commands,
				Scope:         host.Cluster,
				Hostname:      host.DNSName,
				Operation:     label,
				Actor:         principal.Identity,
				Effective:     principal.Effective,
				CorrelationID: correlationID,
			})
		},
	})
}

func handoffSource(database *store.DB, source *privilegeSources, hosts *inventory.Service, privileges *privilegepreflight.Service, preparation *roleprep.Service, runtime handoff.RuntimeReader) (*handoff.Service, error) {
	if source == nil {
		return nil, nil
	}

	options := handoff.Options{
		DB:        database,
		Manifest:  source.manifest,
		Emitted:   source.emitted,
		Pinned:    source.pinned,
		Inventory: hosts,
	}
	if privileges != nil {
		options.Preflight = privileges
	}
	if preparation != nil {
		options.DataPaths = preparation
	}
	if runtime != nil {
		options.Delivery = runtime
	}
	return handoff.New(options)
}

func bootstrapSource(database *store.DB, authority *epoch.Service, cfg config.Config, identity *keystore.Identity, source *privilegeSources, hosts *inventory.Service, attempts *attempt.Manager, operations *operation.Service) (*bootstrap.Service, error) {
	if source == nil || cfg.Bootstrap.SSHKeyPath == "" {
		return nil, nil
	}

	return bootstrap.New(bootstrap.Options{
		DB:                 database,
		Epoch:              authority,
		Inventory:          hosts,
		Attempts:           attempts,
		Operations:         operations,
		Manifest:           source.manifest,
		Emitted:            source.emitted,
		SSHKeyPath:         cfg.Bootstrap.SSHKeyPath,
		Port:               portOfBootstrap(cfg),
		TrustAnchor:        identity.RootPEM,
		RoleManifest:       source.manifestSource,
		RoleManifestSchema: source.schemaSource,
	})
}

func rolePreparationSource(database *store.DB, authority *epoch.Service, cfg config.Config, source *privilegeSources, hosts *inventory.Service, attempts *attempt.Manager, operations *operation.Service) (*roleprep.Service, error) {
	if source == nil || cfg.Bootstrap.SSHKeyPath == "" {
		return nil, nil
	}

	return roleprep.New(roleprep.Options{
		DB:         database,
		Epoch:      authority,
		Inventory:  hosts,
		Attempts:   attempts,
		Operations: operations,
		Manifest:   source.manifest,
		Emitted:    source.emitted,
		SSHKeyPath: cfg.Bootstrap.SSHKeyPath,
		Port:       portOfBootstrap(cfg),
	})
}

func portOfBootstrap(cfg config.Config) int {
	if cfg.Bootstrap.Port == nil {
		return 0
	}
	return *cfg.Bootstrap.Port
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
