package auth

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/audit"
)

func (s *Service) appendDenial(ctx context.Context, r *http.Request, op api.Operation, principal api.Principal, required api.Grant, requestedScope string, denial *api.Denial) error {
	actor, effective := anonymous, anonymous
	if principal.Identity != "" {
		actor, effective = principal.Identity, principal.Effective
	}
	scope := requestedScope
	if scope == "" {
		scope = api.ManagerScope
	}

	event := audit.Event{
		Actor:           actor,
		Effective:       effective,
		Scope:           scope,
		Action:          actionDeny,
		ObjectType:      objectRoute,
		ObjectID:        op.ID,
		ControllerEpoch: s.controllerEpoch(),
		Detail: map[string]any{
			"code":            denial.Code,
			"method":          op.Method,
			"path":            op.Path,
			"required_scope":  required.Scope,
			"required_verb":   required.Verb,
			"required_object": required.Object,
			"manager_wide":    op.ManagerWide,
		},
		CorrelationID: requestID(r),
	}
	if reason, ok := denial.Params["reason"]; ok {
		event.Detail["reason"] = reason
	}
	if err := s.appendEvent(ctx, event); err != nil {
		slog.Error("auth: cannot append the denial to the audit chain", "request_id", requestID(r), "error", err)
		return err
	}
	return nil
}

func (s *Service) appendAttemptDenial(ctx context.Context, r *http.Request, username string, attempt string, code string) error {
	actor := username
	if actor == "" {
		actor = anonymous
	}
	event := audit.Event{
		Actor:           actor,
		Effective:       actor,
		Scope:           api.ManagerScope,
		Action:          actionDeny,
		ObjectType:      objectIdentity,
		ObjectID:        attemptedIdentity(username),
		ControllerEpoch: s.controllerEpoch(),
		Detail: map[string]any{
			"code":    code,
			"attempt": attempt,
		},
		CorrelationID: requestID(r),
	}
	if err := s.appendEvent(ctx, event); err != nil {
		slog.Error("auth: cannot append the refusal to the audit chain", "request_id", requestID(r), "error", err)
		return err
	}
	return nil
}

func (s *Service) appendEvent(ctx context.Context, event audit.Event) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return audit.Append(ctx, tx, s.engine, event)
	})
}

func attemptedIdentity(username string) string {
	if username == "" {
		return unknownActor
	}
	return username
}

func requestID(r *http.Request) string {
	return r.Header.Get(api.RequestIDHeader)
}
