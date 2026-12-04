package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
)

const (
	CodeUnauthorized       = "unauthorized"
	CodeForbidden          = "forbidden"
	CodeNotFound           = "not_found"
	CodeConflict           = "conflict"
	CodeInvalidRequest     = "invalid_request"
	CodePreconditionFailed = "precondition_failed"
	CodeUnavailable        = "unavailable"
	CodeInternal           = "internal"

	CodeBootstrapRequired = "bootstrap_required"
	CodeSessionLocked     = "session_locked"
	CodeSessionExpired    = "session_expired"
	CodeCSRFInvalid       = "csrf_invalid"
	CodeTokenRevoked      = "token_revoked"

	SeverityError = "error"
)

var StableCodes = []string{
	CodeUnauthorized,
	CodeForbidden,
	CodeNotFound,
	CodeConflict,
	CodeInvalidRequest,
	CodePreconditionFailed,
	CodeUnavailable,
	CodeInternal,
	CodeBootstrapRequired,
	CodeSessionLocked,
	CodeSessionExpired,
	CodeCSRFInvalid,
	CodeTokenRevoked,
}

type Denial struct {
	Code   string
	Params map[string]string
}

func (d *Denial) Error() string {
	return "api: authorization denied: " + d.Code
}

func (d *Denial) Is(target error) bool {
	other, ok := target.(*Denial)
	return ok && other.Code == d.Code
}

func Deny(code string, params map[string]string) error {
	return &Denial{Code: code, Params: params}
}

func DenialStatus(code string) int {
	switch code {
	case CodeForbidden, CodeCSRFInvalid:
		return http.StatusForbidden
	case CodeNotFound:
		return http.StatusNotFound
	case CodeConflict, CodeBootstrapRequired:
		return http.StatusConflict
	case CodePreconditionFailed:
		return http.StatusPreconditionFailed
	case CodeInvalidRequest:
		return http.StatusBadRequest
	case CodeUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusUnauthorized
	}
}

type ErrorBody struct {
	Code     string            `json:"code"`
	Severity string            `json:"severity"`
	Params   map[string]string `json:"params,omitempty"`
}

type ErrorEnvelope struct {
	Error ErrorBody `json:"error"`
}

func FailDenial(w http.ResponseWriter, r *http.Request, err error) bool {
	var denial *Denial
	if !errors.As(err, &denial) {
		return false
	}
	Fail(w, r, DenialStatus(denial.Code), denial.Code, denial.Params)
	return true
}

func Fail(w http.ResponseWriter, r *http.Request, status int, code string, params map[string]string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(ErrorEnvelope{Error: ErrorBody{Code: code, Severity: SeverityError, Params: params}}); err != nil {
		slog.Error("cannot write the error envelope", "request_id", r.Header.Get(RequestIDHeader), "error", err)
	}
}

func WriteJSON(w http.ResponseWriter, r *http.Request, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Error("cannot write the response", "request_id", r.Header.Get(RequestIDHeader), "error", err)
	}
}
