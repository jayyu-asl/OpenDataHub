package auth

import (
	"errors"
	"fmt"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	managerScope = "*"
	wildcard     = "*"
	anonymous    = "anonymous"
	unknownActor = "unknown"
	cookiePath   = "/"

	bearerScheme = "bearer"

	methodCookie = "cookie"
	methodBearer = "bearer"

	actionDeny        = "deny"
	actionAuthorize   = "authorize"
	actionSignIn      = "sign_in"
	actionSignOut     = "sign_out"
	actionTokenCreate = "token_create"
	actionTokenRevoke = "token_revoke"
	actionBootstrap   = "bootstrap"

	stateSignedIn  = "signed_in"
	stateSignedOut = "signed_out"
	stateIssued    = "issued"
	stateRevoked   = "revoked"
	stateCreated   = "created"

	objectRoute    = "route"
	objectIdentity = "identity"
	objectToken    = "bearer_token"
)

var (
	ErrInvalidLifetime  = errors.New("auth: a lifetime must be positive")
	ErrInvalidLifetimes = errors.New("auth: the idle session lifetime must be shorter than the absolute lifetime")
	ErrBootstrapDone    = errors.New("auth: an identity already exists")
	ErrNoDatabase       = errors.New("auth: the management database is not open")
)

type Options struct {
	DB              *store.DB
	SessionIdle     time.Duration
	SessionAbsolute time.Duration
	BootstrapTTL    time.Duration
	CookieSecure    bool
	Epoch           EpochAuthority
}

type Service struct {
	db           *store.DB
	engine       store.Engine
	bootstrapTTL time.Duration
	cookieSecure bool
	epoch        EpochAuthority
	idleSlide    string
	sessionOpen  string
}

func New(opts Options) (*Service, error) {
	if opts.DB == nil {
		return nil, ErrNoDatabase
	}
	if opts.SessionIdle <= 0 || opts.SessionAbsolute <= 0 || opts.BootstrapTTL <= 0 {
		return nil, ErrInvalidLifetime
	}
	if opts.SessionIdle >= opts.SessionAbsolute {
		return nil, ErrInvalidLifetimes
	}

	engine := opts.DB.Engine()
	service := &Service{
		db:           opts.DB,
		engine:       engine,
		bootstrapTTL: opts.BootstrapTTL,
		cookieSecure: opts.CookieSecure,
		epoch:        opts.Epoch,
		idleSlide: store.Bind(engine, "UPDATE session SET last_seen_at = CURRENT_TIMESTAMP(6), idle_expires_at = "+
			timestampAfter(engine, opts.SessionIdle)+
			" WHERE session_id = ? AND revoked_at IS NULL AND idle_expires_at > CURRENT_TIMESTAMP(6) AND absolute_expires_at > CURRENT_TIMESTAMP(6)"),
		sessionOpen: store.Bind(engine, "INSERT INTO session (session_id, identity_id, csrf_hash, created_at, last_seen_at, idle_expires_at, absolute_expires_at) VALUES (?, ?, ?, CURRENT_TIMESTAMP(6), CURRENT_TIMESTAMP(6), "+
			timestampAfter(engine, opts.SessionIdle)+", "+timestampAfter(engine, opts.SessionAbsolute)+")"),
	}
	return service, nil
}

func (s *Service) CookieSecure() bool {
	return s.cookieSecure
}

func timestampAfter(engine store.Engine, lifetime time.Duration) string {
	microseconds := lifetime.Microseconds()
	if engine == store.EnginePostgres {
		return fmt.Sprintf("(CURRENT_TIMESTAMP(6) + INTERVAL '%d microsecond')", microseconds)
	}
	return fmt.Sprintf("DATE_ADD(CURRENT_TIMESTAMP(6), INTERVAL %d MICROSECOND)", microseconds)
}
