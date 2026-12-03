package api

import (
	"encoding/json"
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

	SeverityError = "error"
)

type ErrorBody struct {
	Code     string            `json:"code"`
	Severity string            `json:"severity"`
	Params   map[string]string `json:"params,omitempty"`
}

type ErrorEnvelope struct {
	Error ErrorBody `json:"error"`
}

func Fail(w http.ResponseWriter, r *http.Request, status int, code string, params map[string]string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(ErrorEnvelope{Error: ErrorBody{Code: code, Severity: SeverityError, Params: params}}); err != nil {
		slog.Error("cannot write the error envelope", "request_id", r.Header.Get(RequestIDHeader), "error", err)
	}
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Error("cannot write the response", "request_id", r.Header.Get(RequestIDHeader), "error", err)
	}
}
