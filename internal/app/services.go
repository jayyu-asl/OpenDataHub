package app

import (
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/compat"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilegepreflight"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

type EpochAuthority interface {
	Holds() bool
	Value() int64
}

type SessionPolicy struct {
	Idle      time.Duration
	Absolute  time.Duration
	Bootstrap time.Duration
	Secure    bool
}

type ServiceOptions struct {
	DB        *store.DB
	Epoch     EpochAuthority
	Manifest  rolemanifest.Manifest
	Preflight bool
	Lease     time.Duration
	RetryMax  int
	Coverage  operation.CoverageGate
	Version   string
	Now       func() time.Time
	Session   SessionPolicy
}

type Services struct {
	Preflight  *privilegepreflight.Service
	Attempts   *attempt.Manager
	Operations *operation.Service
	Compat     *compat.Service
	Inventory  *inventory.Service
	Accounts   *auth.Service
}

func NewServices(options ServiceOptions) (Services, error) {
	services := Services{}

	var recorder attempt.PrivilegeRecorder
	var gate operation.PrivilegeGate
	if options.Preflight {
		preflight, err := privilegepreflight.New(privilegepreflight.Options{DB: options.DB, Manifest: options.Manifest, Epoch: options.Epoch})
		if err != nil {
			return Services{}, refusal("privilegepreflight", err)
		}
		services.Preflight = preflight
		recorder = preflight
		gate = preflight
	}

	derivation := privilege.NewDerivation(options.Manifest)
	attempts, err := attempt.New(attempt.Options{
		DB:         options.DB,
		Epoch:      options.Epoch,
		Lease:      options.Lease,
		RetryMax:   options.RetryMax,
		Derivation: derivation,
		Privileges: recorder,
	})
	if err != nil {
		return Services{}, refusal("attempt", err)
	}
	services.Attempts = attempts

	operations, err := operation.New(operation.Options{
		DB:         options.DB,
		Epoch:      options.Epoch,
		Attempts:   attempts,
		Coverage:   options.Coverage,
		Derivation: derivation,
		Privileges: gate,
	})
	if err != nil {
		return Services{}, refusal("operation", err)
	}
	services.Operations = operations

	compatibility, err := compat.New(compat.Options{
		DB:       options.DB,
		Epoch:    options.Epoch,
		Attempts: attempts,
		Version:  options.Version,
		Now:      options.Now,
	})
	if err != nil {
		return Services{}, refusal("compat", err)
	}
	services.Compat = compatibility

	hosts, err := inventory.New(inventory.Options{DB: options.DB, Epoch: options.Epoch})
	if err != nil {
		return Services{}, refusal("inventory", err)
	}
	services.Inventory = hosts

	accounts, err := auth.New(auth.Options{
		DB:              options.DB,
		SessionIdle:     options.Session.Idle,
		SessionAbsolute: options.Session.Absolute,
		BootstrapTTL:    options.Session.Bootstrap,
		CookieSecure:    options.Session.Secure,
		Epoch:           options.Epoch,
	})
	if err != nil {
		return Services{}, refusal("auth", err)
	}
	services.Accounts = accounts

	return services, nil
}

func refusal(source string, err error) error {
	return Refusal{Reason: source + ": " + err.Error()}
}
