package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const maxUsernameLength = 255

type FieldError struct {
	Field string
}

func (e *FieldError) Error() string {
	return "auth: the field " + e.Field + " is invalid"
}

type IssuedBootstrap struct {
	Token     string
	ExpiresAt time.Time
}

type Bootstrapped struct {
	Identity string
	Username string
}

func IssueBootstrapToken(ctx context.Context, db *store.DB, ttl time.Duration) (IssuedBootstrap, error) {
	if db == nil {
		return IssuedBootstrap{}, ErrNoDatabase
	}
	if ttl <= 0 {
		return IssuedBootstrap{}, ErrInvalidLifetime
	}

	engine := db.Engine()
	secret, hash, err := newSecret()
	if err != nil {
		return IssuedBootstrap{}, err
	}
	identifier, err := newID()
	if err != nil {
		return IssuedBootstrap{}, err
	}

	invalidate := "UPDATE bootstrap_token SET used_at = CURRENT_TIMESTAMP(6) WHERE used_at IS NULL"
	insert := store.Bind(engine, "INSERT INTO bootstrap_token (bootstrap_token_id, token_hash, created_at, expires_at) VALUES (?, ?, CURRENT_TIMESTAMP(6), "+
		timestampAfter(engine, ttl)+")")
	read := store.Bind(engine, "SELECT expires_at FROM bootstrap_token WHERE bootstrap_token_id = ?")

	var expiresAt time.Time
	err = db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, invalidate); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, insert, identifier, hash); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, read, identifier).Scan(&expiresAt)
	})
	if err != nil {
		return IssuedBootstrap{}, fmt.Errorf("auth: cannot issue the bootstrap token: %w", err)
	}
	return IssuedBootstrap{Token: secret, ExpiresAt: expiresAt.UTC()}, nil
}

func (s *Service) Bootstrap(ctx context.Context, r *http.Request, token string, username string, password string) (Bootstrapped, error) {
	username = strings.TrimSpace(username)
	if username == "" || len(username) > maxUsernameLength || strings.ContainsFunc(username, unicode.IsControl) {
		return Bootstrapped{}, &FieldError{Field: "username"}
	}

	hash, err := HashPassword(password)
	if err != nil {
		if errors.Is(err, ErrPasswordTooShort) {
			return Bootstrapped{}, &FieldError{Field: "password"}
		}
		return Bootstrapped{}, err
	}

	initialized, err := s.initialized(ctx)
	if err != nil {
		return Bootstrapped{}, err
	}
	if initialized {
		return Bootstrapped{}, ErrBootstrapDone
	}

	identityID, err := newID()
	if err != nil {
		return Bootstrapped{}, err
	}

	occupied := "SELECT CASE WHEN EXISTS (SELECT 1 FROM identity) THEN 1 ELSE 0 END"
	consume := store.Bind(s.engine, "UPDATE bootstrap_token SET used_at = CURRENT_TIMESTAMP(6) WHERE token_hash = ? AND used_at IS NULL AND expires_at > CURRENT_TIMESTAMP(6)")
	insertIdentity := store.Bind(s.engine, "INSERT INTO identity (identity_id, username, password_hash, display_name, created_at) VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP(6))")
	insertGrant := store.Bind(s.engine, "INSERT INTO identity_grant (identity_id, scope, verb, object, created_at) VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP(6))")
	tokenHash := secretHash(token)

	event := audit.Event{
		Actor:           username,
		Effective:       username,
		Scope:           api.ManagerScope,
		Action:          actionBootstrap,
		ObjectType:      objectIdentity,
		ObjectID:        identityID,
		NewState:        stateCreated,
		ControllerEpoch: s.controllerEpoch(),
		Detail:          map[string]any{"username": username, "grant_scope": api.ManagerScope, "grant_verb": wildcard, "grant_object": wildcard},
		CorrelationID:   requestID(r),
	}
	err = audit.Critical(ctx, s.db, event, func(ctx context.Context, tx *sql.Tx) error {
		var present int
		if err := tx.QueryRowContext(ctx, occupied).Scan(&present); err != nil {
			return err
		}
		if present == 1 {
			return ErrBootstrapDone
		}

		result, err := tx.ExecContext(ctx, consume, tokenHash)
		if err != nil {
			return err
		}
		consumed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if consumed != 1 {
			return api.Deny(api.CodeUnauthorized, map[string]string{"field": "token"})
		}

		if _, err := tx.ExecContext(ctx, insertIdentity, identityID, username, hash, username); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, insertGrant, identityID, api.ManagerScope, wildcard, wildcard)
		return err
	})
	var denial *api.Denial
	switch {
	case err == nil:
	case errors.As(err, &denial):
		_ = s.appendAttemptDenial(ctx, r, username, actionBootstrap, denial.Code)
		return Bootstrapped{}, denial
	case errors.Is(err, ErrBootstrapDone):
		_ = s.appendAttemptDenial(ctx, r, username, actionBootstrap, api.CodeConflict)
		return Bootstrapped{}, err
	default:
		return Bootstrapped{}, err
	}
	return Bootstrapped{Identity: identityID, Username: username}, nil
}
