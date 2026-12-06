package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const maxTokenNameLength = 255

type IssuedToken struct {
	TokenID   string
	Name      string
	Token     string
	CreatedAt time.Time
}

type TokenSummary struct {
	TokenID    string
	Name       string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	RevokedAt  *time.Time
}

func (s *Service) CreateToken(ctx context.Context, r *http.Request, principal api.Principal, name string) (IssuedToken, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > maxTokenNameLength {
		return IssuedToken{}, &FieldError{Field: "name"}
	}

	record, found, err := s.findIdentity(ctx, principal.Identity)
	if err != nil {
		return IssuedToken{}, err
	}
	if !found {
		return IssuedToken{}, api.Deny(api.CodeUnauthorized, map[string]string{"field": "identity"})
	}

	secret, hash, err := newSecret()
	if err != nil {
		return IssuedToken{}, err
	}
	tokenID, err := newID()
	if err != nil {
		return IssuedToken{}, err
	}

	insert := store.Bind(s.engine, "INSERT INTO bearer_token (token_id, identity_id, name, token_hash, created_at) VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP(6))")
	event := audit.Event{
		Actor:           record.Username,
		Effective:       record.Username,
		Scope:           api.ManagerScope,
		Action:          actionTokenCreate,
		ObjectType:      objectToken,
		ObjectID:        tokenID,
		NewState:        stateIssued,
		ControllerEpoch: s.controllerEpoch(),
		Detail:          map[string]any{"name": name},
		CorrelationID:   requestID(r),
	}
	err = audit.Critical(ctx, s.db, event, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, insert, tokenID, record.IdentityID, name, hash)
		return err
	})
	if err != nil {
		return IssuedToken{}, fmt.Errorf("auth: cannot issue the bearer token: %w", err)
	}

	issued, err := s.tokenSummary(ctx, record.IdentityID, tokenID)
	if err != nil {
		return IssuedToken{}, err
	}
	return IssuedToken{TokenID: tokenID, Name: issued.Name, Token: secret, CreatedAt: issued.CreatedAt}, nil
}

func (s *Service) ListTokens(ctx context.Context, principal api.Principal) ([]TokenSummary, error) {
	record, found, err := s.findIdentity(ctx, principal.Identity)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, api.Deny(api.CodeUnauthorized, map[string]string{"field": "identity"})
	}

	query := store.Bind(s.engine, "SELECT token_id, name, created_at, last_used_at, revoked_at FROM bearer_token WHERE identity_id = ? ORDER BY created_at, token_id")
	rows, err := s.db.SQL().QueryContext(ctx, query, record.IdentityID)
	if err != nil {
		return nil, fmt.Errorf("auth: cannot read the bearer tokens: %w", err)
	}
	defer func() { _ = rows.Close() }()

	summaries := []TokenSummary{}
	for rows.Next() {
		var summary TokenSummary
		var lastUsedAt, revokedAt sql.NullTime
		if err := rows.Scan(&summary.TokenID, &summary.Name, &summary.CreatedAt, &lastUsedAt, &revokedAt); err != nil {
			return nil, fmt.Errorf("auth: cannot read a bearer token: %w", err)
		}
		summary.CreatedAt = summary.CreatedAt.UTC()
		summary.LastUsedAt = nullableTime(lastUsedAt)
		summary.RevokedAt = nullableTime(revokedAt)
		summaries = append(summaries, summary)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: cannot read the bearer tokens: %w", err)
	}
	return summaries, nil
}

func (s *Service) RevokeToken(ctx context.Context, r *http.Request, principal api.Principal, tokenID string) error {
	record, found, err := s.findIdentity(ctx, principal.Identity)
	if err != nil {
		return err
	}
	if !found {
		return api.Deny(api.CodeUnauthorized, map[string]string{"field": "identity"})
	}

	name, owned, revoked, err := s.ownToken(ctx, record.IdentityID, tokenID)
	if err != nil {
		return err
	}
	if !owned {
		return api.Deny(api.CodeNotFound, map[string]string{"field": "token_id"})
	}
	if revoked {
		return nil
	}

	revoke := store.Bind(s.engine, "UPDATE bearer_token SET revoked_at = CURRENT_TIMESTAMP(6) WHERE token_id = ? AND identity_id = ? AND revoked_at IS NULL")
	event := audit.Event{
		Actor:           record.Username,
		Effective:       record.Username,
		Scope:           api.ManagerScope,
		Action:          actionTokenRevoke,
		ObjectType:      objectToken,
		ObjectID:        tokenID,
		PrevState:       stateIssued,
		NewState:        stateRevoked,
		ControllerEpoch: s.controllerEpoch(),
		Detail:          map[string]any{"name": name},
		CorrelationID:   requestID(r),
	}
	err = audit.Critical(ctx, s.db, event, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, revoke, tokenID, record.IdentityID)
		if err != nil {
			return err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if rows != 1 {
			return api.Deny(api.CodeTokenRevoked, map[string]string{"field": "token"})
		}
		return nil
	})
	if err != nil {
		return err
	}
	return nil
}

func (s *Service) ownToken(ctx context.Context, identityID string, tokenID string) (string, bool, bool, error) {
	query := store.Bind(s.engine, "SELECT name, revoked_at FROM bearer_token WHERE token_id = ? AND identity_id = ?")
	var name string
	var revokedAt sql.NullTime
	err := s.db.SQL().QueryRowContext(ctx, query, tokenID, identityID).Scan(&name, &revokedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", false, false, nil
	case err != nil:
		return "", false, false, fmt.Errorf("auth: cannot read the bearer token: %w", err)
	}
	return name, true, revokedAt.Valid, nil
}

func (s *Service) tokenSummary(ctx context.Context, identityID string, tokenID string) (TokenSummary, error) {
	query := store.Bind(s.engine, "SELECT token_id, name, created_at, last_used_at, revoked_at FROM bearer_token WHERE identity_id = ? AND token_id = ?")
	var summary TokenSummary
	var lastUsedAt, revokedAt sql.NullTime
	err := s.db.SQL().QueryRowContext(ctx, query, identityID, tokenID).Scan(&summary.TokenID, &summary.Name, &summary.CreatedAt, &lastUsedAt, &revokedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return TokenSummary{}, api.Deny(api.CodeNotFound, map[string]string{"field": "token_id"})
	case err != nil:
		return TokenSummary{}, fmt.Errorf("auth: cannot read the bearer token: %w", err)
	}
	summary.CreatedAt = summary.CreatedAt.UTC()
	summary.LastUsedAt = nullableTime(lastUsedAt)
	summary.RevokedAt = nullableTime(revokedAt)
	return summary, nil
}

func nullableTime(value sql.NullTime) *time.Time {
	if !value.Valid {
		return nil
	}
	held := value.Time.UTC()
	return &held
}
