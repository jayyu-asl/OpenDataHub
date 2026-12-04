package auth

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

type identityRecord struct {
	IdentityID   string
	Username     string
	DisplayName  string
	PasswordHash string
	Disabled     bool
}

type sessionRecord struct {
	IdentityID        string
	Username          string
	CSRFHash          string
	Revoked           bool
	IdleExpired       bool
	AbsoluteExpired   bool
	Disabled          bool
	IdleExpiresAt     sql.NullTime
	AbsoluteExpiresAt sql.NullTime
}

func (s *Service) Authorize(ctx context.Context, r *http.Request, op api.Operation) (api.Principal, error) {
	requested := requestedScope(r, op)
	required := requiredGrant(op, requested)

	if op.Public && op.Mutating {
		if s.holdsEpoch() {
			return api.Principal{}, nil
		}
		return api.Principal{}, s.deny(ctx, r, op, api.Principal{}, required, requested, epochDenial())
	}

	initialized, err := s.initialized(ctx)
	if err != nil {
		return api.Principal{}, err
	}
	if !initialized {
		return api.Principal{}, s.deny(ctx, r, op, api.Principal{}, required, requested, api.Deny(api.CodeBootstrapRequired, nil))
	}
	if op.ScopeParam != "" && requested == "" {
		return api.Principal{}, s.deny(ctx, r, op, api.Principal{}, required, requested, api.Deny(api.CodeForbidden, map[string]string{"field": op.ScopeParam}))
	}

	principal, err := s.authenticate(ctx, r)
	if err != nil {
		return api.Principal{}, s.deny(ctx, r, op, principal, required, requested, err)
	}

	principal.Scope = requested
	if principal.Scope == "" {
		principal.Scope = api.ManagerScope
	}

	if op.Grant != (api.Grant{}) {
		if err := checkGrants(principal.Grants, required, op.ManagerWide); err != nil {
			return api.Principal{}, s.deny(ctx, r, op, principal, required, requested, err)
		}
	}

	if op.Mutating && !s.holdsEpoch() {
		return api.Principal{}, s.deny(ctx, r, op, principal, required, requested, epochDenial())
	}

	if op.ManagerWide {
		if err := s.appendCrossClusterImpact(ctx, r, op, principal); err != nil {
			return api.Principal{}, err
		}
	}
	return principal, nil
}

func (s *Service) deny(ctx context.Context, r *http.Request, op api.Operation, principal api.Principal, required api.Grant, requested string, err error) error {
	var denial *api.Denial
	if !errors.As(err, &denial) {
		return err
	}
	_ = s.appendDenial(ctx, r, op, principal, required, requested, denial)
	return denial
}

func (s *Service) appendCrossClusterImpact(ctx context.Context, r *http.Request, op api.Operation, principal api.Principal) error {
	event := audit.Event{
		Actor:           principal.Identity,
		Effective:       principal.Effective,
		Scope:           api.ManagerScope,
		Action:          actionAuthorize,
		ObjectType:      objectRoute,
		ObjectID:        op.ID,
		ControllerEpoch: s.controllerEpoch(),
		Detail: map[string]any{
			"cross_cluster_impact": true,
			"verb":                 op.Grant.Verb,
			"object":               op.Grant.Object,
		},
		CorrelationID: requestID(r),
	}
	if err := s.appendEvent(ctx, event); err != nil {
		return fmt.Errorf("auth: cannot record the Manager-wide authorization: %w", err)
	}
	return nil
}

func (s *Service) authenticate(ctx context.Context, r *http.Request) (api.Principal, error) {
	if header := r.Header.Get("Authorization"); header != "" {
		return s.authenticateBearer(ctx, header)
	}
	cookie, err := r.Cookie(CookieName)
	if err != nil || cookie.Value == "" {
		return api.Principal{}, api.Deny(api.CodeUnauthorized, map[string]string{"field": "credential"})
	}
	return s.authenticateCookie(ctx, r, cookie.Value)
}

func (s *Service) authenticateBearer(ctx context.Context, header string) (api.Principal, error) {
	scheme, value, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(strings.TrimSpace(scheme), bearerScheme) || strings.TrimSpace(value) == "" {
		return api.Principal{}, api.Deny(api.CodeUnauthorized, map[string]string{"field": "authorization"})
	}

	query := store.Bind(s.engine, "SELECT t.token_id, t.identity_id, t.revoked_at, i.username, i.display_name, i.disabled_at FROM bearer_token t JOIN identity i ON i.identity_id = t.identity_id WHERE t.token_hash = ?")
	var tokenID, identityID, username, displayName string
	var revokedAt, disabledAt sql.NullTime
	err := s.db.SQL().QueryRowContext(ctx, query, secretHash(strings.TrimSpace(value))).Scan(&tokenID, &identityID, &revokedAt, &username, &displayName, &disabledAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return api.Principal{}, api.Deny(api.CodeUnauthorized, map[string]string{"field": "credential"})
	case err != nil:
		return api.Principal{}, fmt.Errorf("auth: cannot read the presented bearer token: %w", err)
	}
	principal := api.Principal{Identity: username, Effective: username, Method: methodBearer}
	if revokedAt.Valid {
		return principal, api.Deny(api.CodeTokenRevoked, map[string]string{"field": "token"})
	}
	if disabledAt.Valid {
		return principal, api.Deny(api.CodeForbidden, map[string]string{"field": "identity"})
	}
	if err := s.touchToken(ctx, tokenID); err != nil {
		return principal, err
	}

	grants, err := s.grants(ctx, identityID)
	if err != nil {
		return principal, err
	}
	principal.Grants = grants
	return principal, nil
}

func (s *Service) authenticateCookie(ctx context.Context, r *http.Request, secret string) (api.Principal, error) {
	sessionID := secretHash(secret)
	record, found, err := s.readSession(ctx, sessionID)
	if err != nil {
		return api.Principal{}, err
	}
	principal := api.Principal{Identity: record.Username, Effective: record.Username, Method: methodCookie}
	if err := record.refusal(found); err != nil {
		return principal, err
	}
	if err := record.csrfCheck(r); err != nil {
		return principal, err
	}

	touched, err := s.touchSession(ctx, sessionID)
	if err != nil {
		return principal, err
	}
	if touched != 1 {
		stale, present, err := s.readSession(ctx, sessionID)
		if err != nil {
			return principal, err
		}
		if err := stale.refusal(present); err != nil {
			return principal, err
		}
		return principal, api.Deny(api.CodeSessionExpired, nil)
	}

	grants, err := s.grants(ctx, record.IdentityID)
	if err != nil {
		return principal, err
	}
	principal.Grants = grants
	return principal, nil
}

func (record sessionRecord) refusal(found bool) error {
	switch {
	case !found:
		return api.Deny(api.CodeUnauthorized, map[string]string{"field": "session"})
	case record.Revoked:
		return api.Deny(api.CodeTokenRevoked, map[string]string{"field": "session"})
	case record.AbsoluteExpired:
		return api.Deny(api.CodeSessionExpired, nil)
	case record.IdleExpired:
		return api.Deny(api.CodeSessionLocked, nil)
	case record.Disabled:
		return api.Deny(api.CodeForbidden, map[string]string{"field": "identity"})
	}
	return nil
}

func (record sessionRecord) csrfCheck(r *http.Request) error {
	if !stateChanging(r.Method) {
		return nil
	}
	presented := r.Header.Get(CSRFTokenHeader)
	if presented == "" {
		return api.Deny(api.CodeCSRFInvalid, map[string]string{"field": CSRFTokenHeader})
	}
	if subtle.ConstantTimeCompare([]byte(secretHash(presented)), []byte(record.CSRFHash)) != 1 {
		return api.Deny(api.CodeCSRFInvalid, map[string]string{"field": CSRFTokenHeader})
	}
	return nil
}

func stateChanging(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

func (s *Service) readSession(ctx context.Context, sessionID string) (sessionRecord, bool, error) {
	query := store.Bind(s.engine, `SELECT s.identity_id, s.csrf_hash,
       CASE WHEN s.revoked_at IS NULL THEN 0 ELSE 1 END,
       CASE WHEN s.idle_expires_at <= CURRENT_TIMESTAMP(6) THEN 1 ELSE 0 END,
       CASE WHEN s.absolute_expires_at <= CURRENT_TIMESTAMP(6) THEN 1 ELSE 0 END,
       i.username,
       CASE WHEN i.disabled_at IS NULL THEN 0 ELSE 1 END,
       s.idle_expires_at, s.absolute_expires_at
FROM session s JOIN identity i ON i.identity_id = s.identity_id
WHERE s.session_id = ?`)

	var record sessionRecord
	var revoked, idleExpired, absoluteExpired, disabled int
	err := s.db.SQL().QueryRowContext(ctx, query, sessionID).Scan(
		&record.IdentityID, &record.CSRFHash,
		&revoked, &idleExpired, &absoluteExpired,
		&record.Username, &disabled,
		&record.IdleExpiresAt, &record.AbsoluteExpiresAt,
	)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return sessionRecord{}, false, nil
	case err != nil:
		return sessionRecord{}, false, fmt.Errorf("auth: cannot read the presented session: %w", err)
	}
	record.Revoked = revoked == 1
	record.IdleExpired = idleExpired == 1
	record.AbsoluteExpired = absoluteExpired == 1
	record.Disabled = disabled == 1
	return record, true, nil
}

func (s *Service) touchSession(ctx context.Context, sessionID string) (int64, error) {
	result, err := s.db.SQL().ExecContext(ctx, s.idleSlide, sessionID)
	if err != nil {
		return 0, fmt.Errorf("auth: cannot extend the session: %w", err)
	}
	touched, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("auth: cannot read the session extension: %w", err)
	}
	return touched, nil
}

func (s *Service) touchToken(ctx context.Context, tokenID string) error {
	query := store.Bind(s.engine, "UPDATE bearer_token SET last_used_at = CURRENT_TIMESTAMP(6) WHERE token_id = ? AND revoked_at IS NULL")
	result, err := s.db.SQL().ExecContext(ctx, query, tokenID)
	if err != nil {
		return fmt.Errorf("auth: cannot record the token use: %w", err)
	}
	used, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("auth: cannot read the token use: %w", err)
	}
	if used != 1 {
		return api.Deny(api.CodeTokenRevoked, map[string]string{"field": "token"})
	}
	return nil
}

func (s *Service) initialized(ctx context.Context) (bool, error) {
	var present int
	if err := s.db.SQL().QueryRowContext(ctx, "SELECT CASE WHEN EXISTS (SELECT 1 FROM identity) THEN 1 ELSE 0 END").Scan(&present); err != nil {
		return false, fmt.Errorf("auth: cannot read the identity population: %w", err)
	}
	return present == 1, nil
}

func (s *Service) grants(ctx context.Context, identityID string) ([]api.Grant, error) {
	query := store.Bind(s.engine, "SELECT scope, verb, object FROM identity_grant WHERE identity_id = ? ORDER BY scope, verb, object")
	rows, err := s.db.SQL().QueryContext(ctx, query, identityID)
	if err != nil {
		return nil, fmt.Errorf("auth: cannot read the identity grants: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var grants []api.Grant
	for rows.Next() {
		var grant api.Grant
		if err := rows.Scan(&grant.Scope, &grant.Verb, &grant.Object); err != nil {
			return nil, fmt.Errorf("auth: cannot read an identity grant: %w", err)
		}
		grants = append(grants, grant)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: cannot read the identity grants: %w", err)
	}
	return grants, nil
}

func (s *Service) findIdentity(ctx context.Context, username string) (identityRecord, bool, error) {
	query := store.Bind(s.engine, "SELECT identity_id, username, display_name, password_hash, disabled_at FROM identity WHERE username = ?")
	var record identityRecord
	var disabledAt sql.NullTime
	err := s.db.SQL().QueryRowContext(ctx, query, username).Scan(&record.IdentityID, &record.Username, &record.DisplayName, &record.PasswordHash, &disabledAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return identityRecord{}, false, nil
	case err != nil:
		return identityRecord{}, false, fmt.Errorf("auth: cannot read the identity: %w", err)
	}
	record.Disabled = disabledAt.Valid
	return record, true, nil
}

func requestedScope(r *http.Request, op api.Operation) string {
	if op.ScopeParam == "" {
		return ""
	}
	switch op.ScopeIn {
	case api.ScopeInPath:
		return r.PathValue(op.ScopeParam)
	case api.ScopeInQuery:
		return r.URL.Query().Get(op.ScopeParam)
	}
	return ""
}

func requiredGrant(op api.Operation, requested string) api.Grant {
	required := api.Grant{Scope: op.Grant.Scope, Verb: op.Grant.Verb, Object: op.Grant.Object}
	if requested != "" {
		required.Scope = requested
	}
	if op.ManagerWide {
		required.Scope = api.ManagerScope
	}
	return required
}

func checkGrants(grants []api.Grant, required api.Grant, managerWide bool) error {
	for _, grant := range grants {
		if managerWide && grant.Scope != api.ManagerScope {
			continue
		}
		if grant.Scope != api.ManagerScope && grant.Scope != required.Scope {
			continue
		}
		if grant.Verb != wildcard && grant.Verb != required.Verb {
			continue
		}
		if grant.Object != wildcard && grant.Object != required.Object {
			continue
		}
		return nil
	}
	return api.Deny(api.CodeForbidden, map[string]string{"field": "grant"})
}
