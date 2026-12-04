package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	ManagerScope    = "*"
	RequestIDHeader = "X-Request-Id"
	apiPrefix       = "/api/"
)

type Grant struct {
	Scope  string `json:"scope"`
	Verb   string `json:"verb"`
	Object string `json:"object"`
}

type Principal struct {
	Identity  string  `json:"identity"`
	Effective string  `json:"effective"`
	Method    string  `json:"method"`
	Scope     string  `json:"scope"`
	Grants    []Grant `json:"grants"`
}

type QueryParam struct {
	Name     string
	Required bool
}

type Operation struct {
	ID          string
	Method      string
	Path        string
	Summary     string
	Tags        []string
	Public      bool
	Grant       Grant
	ManagerWide bool
	Mutating    bool
	ScopeParam  string
	ScopeIn     string
	Query       []QueryParam
	Request     any
	Response    any
	Success     int
	Handler     http.HandlerFunc
}

const (
	ScopeInPath  = "path"
	ScopeInQuery = "query"
)

type Authorizer interface {
	Authorize(ctx context.Context, r *http.Request, op Operation) (Principal, error)
}

var (
	ErrUnauthorized = Deny(CodeUnauthorized, nil)
	ErrForbidden    = Deny(CodeForbidden, nil)
)

type denyAll struct{}

func (denyAll) Authorize(context.Context, *http.Request, Operation) (Principal, error) {
	return Principal{}, ErrUnauthorized
}

var DenyAll Authorizer = denyAll{}

type Registry struct {
	mu       sync.Mutex
	ops      []Operation
	ids      map[string]bool
	routes   map[string]bool
	fallback http.Handler
}

func NewRegistry() *Registry {
	return &Registry{ids: map[string]bool{}, routes: map[string]bool{}}
}

func (r *Registry) SetFallback(handler http.Handler) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.fallback = handler
}

func (r *Registry) Add(op Operation) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.ids[op.ID] {
		panic(fmt.Sprintf("api: duplicate operation id %s", op.ID))
	}
	route := op.Method + " " + op.Path
	if r.routes[route] {
		panic(fmt.Sprintf("api: duplicate route %s", route))
	}

	r.ids[op.ID] = true
	r.routes[route] = true
	r.ops = append(r.ops, op)
}

func (r *Registry) operations() []Operation {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]Operation(nil), r.ops...)
}

func (r *Registry) unmatched() http.Handler {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.fallback
}

func (r *Registry) Handler(auth Authorizer) http.Handler {
	if auth == nil {
		auth = DenyAll
	}

	fallback := r.unmatched()

	mux := http.NewServeMux()
	for _, op := range r.operations() {
		mux.Handle(op.Method+" "+op.Path, dispatch(op, auth))
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if fallback != nil && !strings.HasPrefix(r.URL.Path, apiPrefix) {
			fallback.ServeHTTP(w, r)
			return
		}
		Fail(w, r, http.StatusNotFound, CodeNotFound, nil)
	})

	return withRequestID(withRecovery(mux))
}

type principalKey struct{}

func withPrincipal(ctx context.Context, principal Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, principal)
}

func PrincipalFrom(ctx context.Context) (Principal, bool) {
	principal, ok := ctx.Value(principalKey{}).(Principal)
	return principal, ok
}

func dispatch(op Operation, auth Authorizer) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !op.Public || op.Mutating {
			principal, err := auth.Authorize(r.Context(), r, op)
			if err != nil {
				failAuthorization(w, r, err)
				return
			}
			r = r.WithContext(withPrincipal(r.Context(), principal))
		}
		op.Handler(w, r)
	})
}

func failAuthorization(w http.ResponseWriter, r *http.Request, err error) {
	if FailDenial(w, r, err) {
		return
	}
	slog.Error("authorization failed", "request_id", r.Header.Get(RequestIDHeader), "error", err)
	Fail(w, r, http.StatusInternalServerError, CodeInternal, nil)
}

func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(RequestIDHeader)
		if id == "" {
			id = newRequestID()
			r.Header.Set(RequestIDHeader, id)
		}
		w.Header().Set(RequestIDHeader, id)
		next.ServeHTTP(w, r)
	})
}

func withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}
			if recovered == http.ErrAbortHandler {
				panic(recovered)
			}
			slog.Error("request handler panicked", "request_id", r.Header.Get(RequestIDHeader), "panic", recovered)
			Fail(w, r, http.StatusInternalServerError, CodeInternal, nil)
		}()
		next.ServeHTTP(w, r)
	})
}

func newRequestID() string {
	var buffer [16]byte
	if _, err := rand.Read(buffer[:]); err != nil {
		return fmt.Sprintf("request-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buffer[:])
}
