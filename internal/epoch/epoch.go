package epoch

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	RoleActive  = "active"
	RoleStandby = "standby"

	actionTakeover = "epoch_takeover"
	actionRelease  = "epoch_release"
	actionLost     = "epoch_lost"

	objectEpoch   = "controller_epoch"
	objectID      = "1"
	stateLost     = "lost"
	stateReleased = "released"

	seedAttempts = 16
	seedBackoff  = 2 * time.Millisecond
	auditTimeout = 5 * time.Second
)

var (
	ErrNoDatabase       = errors.New("epoch: the management database is not open")
	ErrInvalidLease     = errors.New("epoch: the lease must be positive")
	ErrInvalidHeartbeat = errors.New("epoch: the heartbeat must be positive and shorter than the lease")
	ErrLost             = errors.New("epoch: the controller epoch is no longer held")
)

type Options struct {
	DB        *store.DB
	Lease     time.Duration
	Heartbeat time.Duration
}

type Status struct {
	Role      string    `json:"role"`
	Epoch     int64     `json:"epoch"`
	Holder    string    `json:"holder"`
	ExpiresAt time.Time `json:"expires_at"`
}

type Service struct {
	db        *store.DB
	engine    store.Engine
	holder    string
	heartbeat time.Duration

	mu    sync.RWMutex
	role  string
	value int64

	seed          string
	take          string
	renew         string
	release       string
	read          string
	readForUpdate string
}

func New(opts Options) (*Service, error) {
	if opts.DB == nil {
		return nil, ErrNoDatabase
	}
	if opts.Lease <= 0 {
		return nil, ErrInvalidLease
	}
	if opts.Heartbeat <= 0 || opts.Heartbeat >= opts.Lease {
		return nil, ErrInvalidHeartbeat
	}

	holder, err := newHolder()
	if err != nil {
		return nil, err
	}

	engine := opts.DB.Engine()
	service := &Service{
		db:        opts.DB,
		engine:    engine,
		holder:    holder,
		heartbeat: opts.Heartbeat,
		role:      RoleStandby,
	}
	service.seed = store.Bind(engine, seedStatement(engine))
	service.take = store.Bind(engine, "UPDATE controller_epoch SET epoch_value = epoch_value + 1, holder = ?, heartbeat_at = CURRENT_TIMESTAMP(6), expires_at = "+
		interval(engine, opts.Lease)+
		" WHERE epoch_id = 1 AND (expires_at <= CURRENT_TIMESTAMP(6) OR holder = ?)")
	service.renew = store.Bind(engine, "UPDATE controller_epoch SET heartbeat_at = CURRENT_TIMESTAMP(6), expires_at = "+
		interval(engine, opts.Lease)+
		" WHERE epoch_id = 1 AND holder = ? AND expires_at > CURRENT_TIMESTAMP(6)")
	service.release = store.Bind(engine, "UPDATE controller_epoch SET expires_at = CURRENT_TIMESTAMP(6) WHERE epoch_id = 1 AND holder = ? AND expires_at > CURRENT_TIMESTAMP(6)")
	service.read = "SELECT epoch_value, holder, expires_at, CASE WHEN expires_at > CURRENT_TIMESTAMP(6) THEN 1 ELSE 0 END FROM controller_epoch WHERE epoch_id = 1"
	service.readForUpdate = "SELECT epoch_value, holder, expires_at FROM controller_epoch WHERE epoch_id = 1 FOR UPDATE"
	return service, nil
}

func (s *Service) Holder() string {
	return s.holder
}

func (s *Service) Role() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.role
}

func (s *Service) Value() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.value
}

func (s *Service) Holds() bool {
	return s.Role() == RoleActive
}

func (s *Service) Take(ctx context.Context) (Status, error) {
	status, err := s.takeEpoch(ctx)
	if err != nil {
		s.setStatus(RoleStandby, s.Value())
		return status, err
	}
	s.setStatus(status.Role, status.Epoch)
	return status, nil
}

func (s *Service) Renew(ctx context.Context) error {
	if !s.Holds() {
		return ErrLost
	}

	var status Status
	err := s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, s.renew, s.holder)
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if affected != 1 {
			return ErrLost
		}
		status, err = readStatus(ctx, tx, s.read)
		return err
	})
	switch {
	case err == nil:
		s.setStatus(RoleActive, status.Epoch)
		return nil
	case errors.Is(err, ErrLost):
		s.stepDown(ctx, "renewal_refused")
		return ErrLost
	default:
		return fmt.Errorf("epoch: cannot renew the controller epoch: %w", err)
	}
}

func (s *Service) Release(ctx context.Context) error {
	if !s.Holds() {
		return nil
	}
	value := s.Value()
	s.setStatus(RoleStandby, value)

	if _, err := s.db.SQL().ExecContext(ctx, s.release, s.holder); err != nil {
		return fmt.Errorf("epoch: cannot release the controller epoch: %w", err)
	}

	event := s.event(actionRelease, value, stateReleased, "")
	if err := s.append(ctx, event); err != nil {
		slog.Error("epoch: cannot append the release to the audit chain", "holder", s.holder, "error", err)
	}
	return nil
}

func (s *Service) Heartbeat(ctx context.Context) {
	if !s.Holds() {
		return
	}

	ticker := time.NewTicker(s.heartbeat)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			err := s.Renew(ctx)
			switch {
			case err == nil:
			case errors.Is(err, ErrLost):
				slog.Warn("epoch: the controller epoch is no longer held; serving as standby", "holder", s.holder)
				return
			default:
				slog.Error("epoch: cannot renew the controller epoch", "holder", s.holder, "error", err)
			}
		}
	}
}

func (s *Service) Snapshot(ctx context.Context) (Status, error) {
	held := s.Holds()
	var status Status
	var live int
	err := s.db.SQL().QueryRowContext(ctx, s.read).Scan(&status.Epoch, &status.Holder, &status.ExpiresAt, &live)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Status{Role: s.Role()}, nil
	case err != nil:
		return Status{}, fmt.Errorf("epoch: cannot read the controller epoch: %w", err)
	}
	status.ExpiresAt = status.ExpiresAt.UTC()
	status.Role = RoleStandby
	if held && live == 1 && status.Holder == s.holder {
		status.Role = RoleActive
	}
	return status, nil
}

func (s *Service) takeEpoch(ctx context.Context) (Status, error) {
	var status Status
	for attempt := 1; ; attempt++ {
		err := s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, s.seed, s.holder); err != nil {
				return err
			}

			previous, err := readPrevious(ctx, tx, s.readForUpdate)
			if err != nil {
				return err
			}

			result, err := tx.ExecContext(ctx, s.take, s.holder, s.holder)
			if err != nil {
				return err
			}
			affected, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if affected != 1 {
				status = previous
				status.Role = RoleStandby
				return nil
			}

			current, err := readStatus(ctx, tx, s.read)
			if err != nil {
				return err
			}
			status = current
			return audit.Append(ctx, tx, s.engine, s.takeoverEvent(previous, current))
		})
		switch {
		case err == nil:
			return status, nil
		case retryable(err) && attempt < seedAttempts:
			if err := wait(ctx, attempt); err != nil {
				return Status{Role: RoleStandby}, err
			}
		default:
			return Status{Role: RoleStandby}, fmt.Errorf("epoch: cannot take the controller epoch: %w", err)
		}
	}
}

func (s *Service) takeoverEvent(previous Status, current Status) audit.Event {
	detail := map[string]any{
		"holder":     current.Holder,
		"epoch":      current.Epoch,
		"expires_at": current.ExpiresAt.UTC().Format(time.RFC3339Nano),
	}
	if previous.Epoch > 0 {
		detail["previous_holder"] = previous.Holder
		detail["previous_epoch"] = previous.Epoch
	}
	return audit.Event{
		Actor:           current.Holder,
		Effective:       current.Holder,
		Scope:           api.ManagerScope,
		Action:          actionTakeover,
		ObjectType:      objectEpoch,
		ObjectID:        objectID,
		PrevState:       stateOf(previous.Epoch),
		NewState:        stateOf(current.Epoch),
		ControllerEpoch: current.Epoch,
		Detail:          detail,
	}
}

func (s *Service) stepDown(ctx context.Context, reason string) {
	s.mu.Lock()
	if s.role != RoleActive {
		s.mu.Unlock()
		return
	}
	value := s.value
	s.role = RoleStandby
	s.mu.Unlock()

	event := s.event(actionLost, value, stateLost, reason)
	if err := s.append(ctx, event); err != nil {
		slog.Error("epoch: cannot append the loss to the audit chain", "holder", s.holder, "error", err)
	}
}

func (s *Service) event(action string, value int64, newState string, reason string) audit.Event {
	detail := map[string]any{"holder": s.holder, "epoch": value}
	if reason != "" {
		detail["reason"] = reason
	}
	return audit.Event{
		Actor:           s.holder,
		Effective:       s.holder,
		Scope:           api.ManagerScope,
		Action:          action,
		ObjectType:      objectEpoch,
		ObjectID:        objectID,
		PrevState:       stateOf(value),
		NewState:        newState,
		ControllerEpoch: value,
		Detail:          detail,
	}
}

func (s *Service) append(ctx context.Context, event audit.Event) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auditTimeout)
	defer cancel()
	return s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return audit.Append(ctx, tx, s.engine, event)
	})
}

func (s *Service) setStatus(role string, value int64) {
	s.mu.Lock()
	s.role = role
	s.value = value
	s.mu.Unlock()
}

func readStatus(ctx context.Context, queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, query string) (Status, error) {
	var status Status
	var live int
	if err := queryer.QueryRowContext(ctx, query).Scan(&status.Epoch, &status.Holder, &status.ExpiresAt, &live); err != nil {
		return Status{}, err
	}
	status.ExpiresAt = status.ExpiresAt.UTC()
	status.Role = RoleStandby
	if live == 1 {
		status.Role = RoleActive
	}
	return status, nil
}

func readPrevious(ctx context.Context, tx *sql.Tx, query string) (Status, error) {
	var status Status
	if err := tx.QueryRowContext(ctx, query).Scan(&status.Epoch, &status.Holder, &status.ExpiresAt); err != nil {
		return Status{}, err
	}
	status.ExpiresAt = status.ExpiresAt.UTC()
	status.Role = RoleStandby
	return status, nil
}

func seedStatement(engine store.Engine) string {
	if engine == store.EngineMySQL {
		return "INSERT INTO controller_epoch (epoch_id, epoch_value, holder, heartbeat_at, expires_at) SELECT 1, 0, ?, CURRENT_TIMESTAMP(6), CURRENT_TIMESTAMP(6) FROM DUAL WHERE NOT EXISTS (SELECT 1 FROM controller_epoch WHERE epoch_id = 1)"
	}
	return "INSERT INTO controller_epoch (epoch_id, epoch_value, holder, heartbeat_at, expires_at) SELECT 1, 0, ?, CURRENT_TIMESTAMP(6), CURRENT_TIMESTAMP(6) WHERE NOT EXISTS (SELECT 1 FROM controller_epoch WHERE epoch_id = 1)"
}

func interval(engine store.Engine, lease time.Duration) string {
	microseconds := lease.Microseconds()
	if engine == store.EnginePostgres {
		return fmt.Sprintf("(CURRENT_TIMESTAMP(6) + INTERVAL '%d microsecond')", microseconds)
	}
	return fmt.Sprintf("DATE_ADD(CURRENT_TIMESTAMP(6), INTERVAL %d MICROSECOND)", microseconds)
}

func retryable(err error) bool {
	return store.IsDuplicateKey(err) || store.IsDeadlock(err) || store.IsLockWaitTimeout(err)
}

func stateOf(value int64) string {
	if value <= 0 {
		return ""
	}
	return strconv.FormatInt(value, 10)
}

func newHolder() (string, error) {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer[:]); err != nil {
		return "", fmt.Errorf("epoch: cannot draw a controller identity: %w", err)
	}
	return "controller-" + hex.EncodeToString(buffer), nil
}

func wait(ctx context.Context, attempt int) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Duration(attempt) * seedBackoff):
		return nil
	}
}
