package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

type SignedIn struct {
	Identity          string
	CSRFToken         string
	SessionSecret     string
	IdleExpiresAt     time.Time
	AbsoluteExpiresAt time.Time
}

type SessionView struct {
	Identity          string
	DisplayName       string
	Method            string
	Scope             string
	Grants            []api.Grant
	IdleExpiresAt     *time.Time
	AbsoluteExpiresAt *time.Time
}

func (s *Service) SignIn(ctx context.Context, r *http.Request, username string, password string) (SignedIn, error) {
	record, found, err := s.findIdentity(ctx, username)
	if err != nil {
		return SignedIn{}, err
	}
	if !found || record.Disabled || !verifyPassword(password, record.PasswordHash) {
		denial := &api.Denial{Code: api.CodeUnauthorized, Params: map[string]string{"field": "credential"}}
		_ = s.appendAttemptDenial(ctx, r, username, actionSignIn, denial.Code)
		return SignedIn{}, denial
	}

	secret, sessionID, err := newSecret()
	if err != nil {
		return SignedIn{}, err
	}
	csrf, csrfHash, err := newSecret()
	if err != nil {
		return SignedIn{}, err
	}

	event := audit.Event{
		Actor:           record.Username,
		Effective:       record.Username,
		Scope:           api.ManagerScope,
		Action:          actionSignIn,
		ObjectType:      objectIdentity,
		ObjectID:        record.IdentityID,
		NewState:        stateSignedIn,
		ControllerEpoch: s.controllerEpoch(),
		Detail:          map[string]any{"method": methodCookie},
		CorrelationID:   requestID(r),
	}
	err = audit.Critical(ctx, s.db, event, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, s.sessionOpen, sessionID, record.IdentityID, csrfHash)
		return err
	})
	if err != nil {
		return SignedIn{}, fmt.Errorf("auth: cannot open the session: %w", err)
	}

	idle, absolute, err := s.sessionLifetimes(ctx, sessionID)
	if err != nil {
		return SignedIn{}, err
	}
	return SignedIn{
		Identity:          record.Username,
		CSRFToken:         csrf,
		SessionSecret:     secret,
		IdleExpiresAt:     idle,
		AbsoluteExpiresAt: absolute,
	}, nil
}

func (s *Service) SignOut(ctx context.Context, r *http.Request, secret string) error {
	sessionID := secretHash(secret)
	record, found, err := s.readSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if !found {
		return api.Deny(api.CodeUnauthorized, map[string]string{"field": "session"})
	}
	if record.Revoked {
		return api.Deny(api.CodeTokenRevoked, map[string]string{"field": "session"})
	}

	event := audit.Event{
		Actor:           record.Username,
		Effective:       record.Username,
		Scope:           api.ManagerScope,
		Action:          actionSignOut,
		ObjectType:      objectIdentity,
		ObjectID:        record.IdentityID,
		PrevState:       stateSignedIn,
		NewState:        stateSignedOut,
		ControllerEpoch: s.controllerEpoch(),
		Detail:          map[string]any{"method": methodCookie},
		CorrelationID:   requestID(r),
	}
	revoke := store.Bind(s.engine, "UPDATE session SET revoked_at = CURRENT_TIMESTAMP(6) WHERE session_id = ? AND revoked_at IS NULL")
	err = audit.Critical(ctx, s.db, event, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, revoke, sessionID)
		if err != nil {
			return err
		}
		revoked, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if revoked != 1 {
			return api.Deny(api.CodeTokenRevoked, map[string]string{"field": "session"})
		}
		return nil
	})
	if err != nil {
		return err
	}
	return nil
}

func (s *Service) SelfView(ctx context.Context, r *http.Request, principal api.Principal) (SessionView, error) {
	view := SessionView{
		Identity: principal.Identity,
		Method:   principal.Method,
		Scope:    principal.Scope,
		Grants:   principal.Grants,
	}

	record, found, err := s.findIdentity(ctx, principal.Identity)
	if err != nil {
		return SessionView{}, err
	}
	if !found {
		return SessionView{}, api.Deny(api.CodeUnauthorized, map[string]string{"field": "identity"})
	}
	view.DisplayName = record.DisplayName

	cookie, err := r.Cookie(CookieName)
	if err != nil || cookie.Value == "" {
		return view, nil
	}
	session, present, err := s.readSession(ctx, secretHash(cookie.Value))
	if err != nil {
		return SessionView{}, err
	}
	if !present {
		return view, nil
	}
	idle, absolute := session.IdleExpiresAt.Time.UTC(), session.AbsoluteExpiresAt.Time.UTC()
	view.IdleExpiresAt = &idle
	view.AbsoluteExpiresAt = &absolute
	return view, nil
}

func (s *Service) sessionLifetimes(ctx context.Context, sessionID string) (time.Time, time.Time, error) {
	query := store.Bind(s.engine, "SELECT idle_expires_at, absolute_expires_at FROM session WHERE session_id = ?")
	var idle, absolute time.Time
	err := s.db.SQL().QueryRowContext(ctx, query, sessionID).Scan(&idle, &absolute)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return time.Time{}, time.Time{}, api.Deny(api.CodeUnauthorized, map[string]string{"field": "session"})
	case err != nil:
		return time.Time{}, time.Time{}, fmt.Errorf("auth: cannot read the session lifetimes: %w", err)
	}
	return idle.UTC(), absolute.UTC(), nil
}
