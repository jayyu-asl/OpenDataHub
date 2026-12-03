package compat

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	StateOpen    = "open"
	StateExpired = "expired"
	StateClosed  = "closed"

	KindNormal        = "normal"
	KindCompatibility = "compatibility"
	KindRefused       = "refused"

	ReasonCompatibilityExpired = "compatibility_expired"
	ReasonPairUnsupported      = "pair_unsupported"
	ReasonTransitionAbsent     = "transition_absent"
	ReasonTransitionOpen       = "transition_open"
	ReasonPairSupported        = "pair_supported"
	ReasonWindowRefused        = "compatibility_window"
	ReasonEpochNotHeld         = "epoch_not_held"

	ActionStart    = "transition_start"
	ActionExpired  = "transition_expired"
	ActionAccepted = "compatibility_accepted"

	ObjectTransition = "upgrade_transition"
	StateAccepted    = "accepted"

	Window = 4 * time.Hour

	managerScope = "*"
	managerActor = "manager"
	idBytes      = 16
)

var (
	ErrNoDatabase     = errors.New("compat: the management database is not open")
	ErrNoEpoch        = errors.New("compat: the controller epoch authority is not available")
	ErrNotFound       = errors.New("compat: no upgrade transition is recorded")
	ErrTransitionOpen = errors.New("compat: an upgrade transition is already open")
	ErrPairSupported  = errors.New("compat: the agent version already matches the manager version")
)

type EpochAuthority interface {
	Holds() bool
	Value() int64
}

type Options struct {
	DB       *store.DB
	Epoch    EpochAuthority
	Attempts *attempt.Manager
	Version  string
	Now      func() time.Time
}

type Service struct {
	db       *store.DB
	engine   store.Engine
	epoch    EpochAuthority
	attempts *attempt.Manager
	version  string
	now      func() time.Time

	selectLatest  string
	selectByID    string
	selectExpired string
	insertOpen    string
	markExpired   string
	countOpenWork string
}

type Transition struct {
	TransitionID   string     `json:"transition_id"`
	StartedAt      time.Time  `json:"started_at"`
	ExpiresAt      time.Time  `json:"expires_at"`
	State          string     `json:"state"`
	AgentVersion   string     `json:"agent_version"`
	ManagerVersion string     `json:"manager_version"`
	Unresolved     Unresolved `json:"unresolved"`

	expiredOnDatabase bool
}

type Unresolved struct {
	Intents  int `json:"intents"`
	Attempts int `json:"attempts"`
}

type Verdict struct {
	Kind           string
	Reason         string
	TransitionID   string
	AgentVersion   string
	ManagerVersion string
	ExpiresAt      time.Time
}

func (v Verdict) Admitted() bool {
	return v.Kind == KindCompatibility
}

type Use struct {
	AgentVersion string
}

func New(opts Options) (*Service, error) {
	if opts.DB == nil {
		return nil, ErrNoDatabase
	}
	if opts.Epoch == nil {
		return nil, ErrNoEpoch
	}

	engine := opts.DB.Engine()
	service := &Service{
		db:       opts.DB,
		engine:   engine,
		epoch:    opts.Epoch,
		attempts: opts.Attempts,
		version:  opts.Version,
		now:      opts.Now,
	}
	columns := "transition_id, started_at, " + expiresAt(engine) + " AS expires_at, state, agent_version, manager_version, " + expiredAt(engine) + " AS window_expired"
	service.selectLatest = store.Bind(engine, "SELECT "+columns+" FROM upgrade_transition ORDER BY started_at DESC, transition_id DESC LIMIT 1")
	service.selectByID = store.Bind(engine, "SELECT "+columns+" FROM upgrade_transition WHERE transition_id = ?")
	service.selectExpired = store.Bind(engine, "SELECT "+columns+" FROM upgrade_transition WHERE state = 'open' AND "+expiredAt(engine)+" FOR UPDATE")

	insert := "INSERT INTO upgrade_transition (transition_id, started_at, agent_version, manager_version, state) SELECT ?, CURRENT_TIMESTAMP(6), ?, ?, 'open'"
	if engine == store.EngineMySQL {
		insert += " FROM DUAL"
	}
	service.insertOpen = store.Bind(engine, insert+" WHERE NOT EXISTS (SELECT 1 FROM upgrade_transition WHERE state = 'open')")
	service.markExpired = store.Bind(engine, "UPDATE upgrade_transition SET state = 'expired', closed_at = CURRENT_TIMESTAMP(6) WHERE transition_id = ? AND state = 'open'")
	service.countOpenWork = store.Bind(engine, `SELECT (SELECT count(*) FROM target_intent WHERE state NOT IN ('completed', 'failed', 'cancelled')),
       (SELECT count(*) FROM attempt WHERE state IN ('issued', 'acked'))`)
	return service, nil
}

func (s *Service) Start(ctx context.Context, actor string, agentVersion string) (Transition, error) {
	if !s.holds() {
		return Transition{}, epochDenial()
	}
	agentVersion = strings.TrimSpace(agentVersion)
	if agentVersion == "" {
		return Transition{}, api.Deny(api.CodeInvalidRequest, map[string]string{"field": "agent_version"})
	}
	if agentVersion == s.version {
		return Transition{}, ErrPairSupported
	}

	transitionID, err := newID()
	if err != nil {
		return Transition{}, err
	}

	var transition Transition
	err = s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := s.retireExpired(ctx, tx); err != nil {
			return err
		}

		result, err := tx.ExecContext(ctx, s.insertOpen, transitionID, agentVersion, s.version)
		if err != nil {
			if store.IsDuplicateKey(err) {
				return ErrTransitionOpen
			}
			return fmt.Errorf("compat: cannot record the upgrade transition: %w", err)
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("compat: cannot read the upgrade transition write: %w", err)
		}
		if affected != 1 {
			return ErrTransitionOpen
		}

		recorded, found, err := s.readByID(ctx, tx, transitionID)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("compat: the recorded upgrade transition %s cannot be read", transitionID)
		}
		transition = recorded
		return audit.Append(ctx, tx, s.engine, audit.Event{
			Actor:           actor,
			Effective:       actor,
			Scope:           managerScope,
			Action:          ActionStart,
			ObjectType:      ObjectTransition,
			ObjectID:        transitionID,
			NewState:        StateOpen,
			ControllerEpoch: s.epochValue(),
			Detail: map[string]any{
				"agent_version":   agentVersion,
				"manager_version": s.version,
				"window_seconds":  int64(Window / time.Second),
				"expires_at":      transition.ExpiresAt.UTC().Format(time.RFC3339Nano),
			},
		})
	})
	if err != nil {
		return Transition{}, err
	}
	return transition, nil
}

func (s *Service) Status(ctx context.Context) (Transition, error) {
	transition, found, err := s.read(ctx, s.db.SQL(), s.selectLatest)
	if err != nil {
		return Transition{}, err
	}
	if !found {
		return Transition{}, ErrNotFound
	}
	expired, err := s.expired(ctx, transition)
	if err != nil {
		return Transition{}, err
	}
	if transition.State == StateOpen && expired {
		transition.State = StateExpired
	}

	unresolved, err := s.countUnresolved(ctx)
	if err != nil {
		return Transition{}, err
	}
	transition.Unresolved = unresolved
	return transition, nil
}

func (s *Service) Evaluate(ctx context.Context, use Use) (Verdict, error) {
	agentVersion := strings.TrimSpace(use.AgentVersion)
	if agentVersion == "" || agentVersion == s.version {
		return Verdict{Kind: KindNormal, AgentVersion: agentVersion, ManagerVersion: s.version}, nil
	}

	transition, found, err := s.read(ctx, s.db.SQL(), s.selectLatest)
	if err != nil {
		return Verdict{}, err
	}
	if !found {
		return Verdict{Kind: KindRefused, Reason: ReasonTransitionAbsent, AgentVersion: agentVersion, ManagerVersion: s.version}, nil
	}

	verdict := Verdict{
		Kind:           KindRefused,
		TransitionID:   transition.TransitionID,
		AgentVersion:   agentVersion,
		ManagerVersion: s.version,
		ExpiresAt:      transition.ExpiresAt,
	}
	if transition.AgentVersion != agentVersion {
		verdict.Reason = ReasonPairUnsupported
		return verdict, nil
	}
	if transition.State == StateClosed {
		verdict.Reason = ReasonCompatibilityExpired
		return verdict, nil
	}

	expired, err := s.expired(ctx, transition)
	if err != nil {
		return Verdict{}, err
	}
	if expired {
		if err := s.expire(ctx, transition); err != nil {
			return Verdict{}, err
		}
		verdict.Reason = ReasonCompatibilityExpired
		return verdict, nil
	}

	verdict.Kind = KindCompatibility
	return verdict, nil
}

func (s *Service) RecordAcceptedUse(ctx context.Context, verdict Verdict, actor string, scope string, use string) error {
	if !verdict.Admitted() {
		return nil
	}
	if strings.TrimSpace(scope) == "" {
		scope = managerScope
	}
	detail := map[string]any{
		"agent_version":   verdict.AgentVersion,
		"manager_version": verdict.ManagerVersion,
		"expires_at":      verdict.ExpiresAt.UTC().Format(time.RFC3339Nano),
	}
	if use != "" {
		detail["use"] = use
	}
	return s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return audit.Append(ctx, tx, s.engine, audit.Event{
			Actor:           actor,
			Effective:       actor,
			Scope:           scope,
			Action:          ActionAccepted,
			ObjectType:      ObjectTransition,
			ObjectID:        verdict.TransitionID,
			NewState:        StateAccepted,
			ControllerEpoch: s.epochValue(),
			Detail:          detail,
		})
	})
}

func (s *Service) retireExpired(ctx context.Context, tx *sql.Tx) error {
	transition, found, err := s.read(ctx, tx, s.selectExpired)
	if err != nil || !found {
		return err
	}
	result, err := tx.ExecContext(ctx, s.markExpired, transition.TransitionID)
	if err != nil {
		return fmt.Errorf("compat: cannot retire the expired upgrade transition: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("compat: cannot read the upgrade transition retirement: %w", err)
	}
	if affected != 1 {
		return nil
	}
	return audit.Append(ctx, tx, s.engine, audit.Event{
		Actor:           managerActor,
		Effective:       managerActor,
		Scope:           managerScope,
		Action:          ActionExpired,
		ObjectType:      ObjectTransition,
		ObjectID:        transition.TransitionID,
		PrevState:       StateOpen,
		NewState:        StateExpired,
		ControllerEpoch: s.epochValue(),
		Detail: map[string]any{
			"agent_version":   transition.AgentVersion,
			"manager_version": transition.ManagerVersion,
			"window_seconds":  int64(Window / time.Second),
			"expires_at":      transition.ExpiresAt.UTC().Format(time.RFC3339Nano),
			"reason":          "superseded",
		},
	})
}

func (s *Service) expire(ctx context.Context, transition Transition) error {
	if !s.holds() {
		return nil
	}

	expired := false
	err := s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, s.markExpired, transition.TransitionID)
		if err != nil {
			return fmt.Errorf("compat: cannot expire the upgrade transition: %w", err)
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("compat: cannot read the upgrade transition expiry: %w", err)
		}
		if affected != 1 {
			return nil
		}
		expired = true
		return audit.Append(ctx, tx, s.engine, audit.Event{
			Actor:           managerActor,
			Effective:       managerActor,
			Scope:           managerScope,
			Action:          ActionExpired,
			ObjectType:      ObjectTransition,
			ObjectID:        transition.TransitionID,
			PrevState:       StateOpen,
			NewState:        StateExpired,
			ControllerEpoch: s.epochValue(),
			Detail: map[string]any{
				"agent_version":   transition.AgentVersion,
				"manager_version": transition.ManagerVersion,
				"window_seconds":  int64(Window / time.Second),
				"expires_at":      transition.ExpiresAt.UTC().Format(time.RFC3339Nano),
			},
		})
	})
	if err != nil {
		return err
	}
	if !expired || s.attempts == nil {
		return nil
	}
	if _, err := s.attempts.SweepExpired(ctx); err != nil {
		slog.Error("compat: cannot reconcile the outstanding work of the expired upgrade window", "error", err)
	}
	return nil
}

func (s *Service) read(ctx context.Context, queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, query string, arguments ...any) (Transition, bool, error) {
	var transition Transition
	err := queryer.QueryRowContext(ctx, query, arguments...).Scan(
		&transition.TransitionID,
		&transition.StartedAt,
		&transition.ExpiresAt,
		&transition.State,
		&transition.AgentVersion,
		&transition.ManagerVersion,
		&transition.expiredOnDatabase,
	)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Transition{}, false, nil
	case err != nil:
		return Transition{}, false, fmt.Errorf("compat: cannot read the upgrade transition: %w", err)
	}
	transition.StartedAt = transition.StartedAt.UTC()
	transition.ExpiresAt = transition.ExpiresAt.UTC()
	return transition, true, nil
}

func (s *Service) readByID(ctx context.Context, tx *sql.Tx, transitionID string) (Transition, bool, error) {
	return s.read(ctx, tx, s.selectByID, transitionID)
}

func (s *Service) countUnresolved(ctx context.Context) (Unresolved, error) {
	var unresolved Unresolved
	if err := s.db.SQL().QueryRowContext(ctx, s.countOpenWork).Scan(&unresolved.Intents, &unresolved.Attempts); err != nil {
		return Unresolved{}, fmt.Errorf("compat: cannot count the unresolved work: %w", err)
	}
	return unresolved, nil
}

func (s *Service) expired(ctx context.Context, transition Transition) (bool, error) {
	if s.now == nil {
		return transition.expiredOnDatabase, nil
	}
	now, err := s.clock(ctx)
	if err != nil {
		return false, err
	}
	return !now.Before(transition.ExpiresAt), nil
}

func (s *Service) clock(ctx context.Context) (time.Time, error) {
	if s.now == nil {
		return s.db.Now(ctx)
	}
	return s.now().UTC(), nil
}

func (s *Service) holds() bool {
	return s.epoch != nil && s.epoch.Holds()
}

func (s *Service) epochValue() int64 {
	if s.epoch == nil {
		return 0
	}
	return s.epoch.Value()
}

func epochDenial() error {
	return api.Deny(api.CodeForbidden, map[string]string{"reason": ReasonEpochNotHeld})
}

func expiresAt(engine store.Engine) string {
	seconds := int64(Window / time.Second)
	if engine == store.EnginePostgres {
		return fmt.Sprintf("(started_at + INTERVAL '%d second')", seconds)
	}
	return fmt.Sprintf("DATE_ADD(started_at, INTERVAL %d SECOND)", seconds)
}

func expiredAt(engine store.Engine) string {
	return expiresAt(engine) + " <= CURRENT_TIMESTAMP(6)"
}

func newID() (string, error) {
	buffer := make([]byte, idBytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("compat: cannot draw an upgrade transition identifier: %w", err)
	}
	return "transition_" + hex.EncodeToString(buffer), nil
}
