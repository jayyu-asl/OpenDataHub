package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
)

type echoResponse struct {
	Identity string `json:"identity"`
	Scope    string `json:"scope"`
}

func protected(handler http.HandlerFunc) api.Operation {
	return api.Operation{
		ID:      "getProbe",
		Method:  http.MethodGet,
		Path:    "/api/v1/probe",
		Summary: "Read the probe",
		Tags:    []string{"probe"},
		Grant:   api.Grant{Scope: "cluster:one", Verb: "read", Object: "probe"},
		Handler: handler,
	}
}

func serve(t *testing.T, registry *api.Registry, auth api.Authorizer, request *http.Request) *httptest.ResponseRecorder {
	t.Helper()

	recorder := httptest.NewRecorder()
	registry.Handler(auth).ServeHTTP(recorder, request)
	return recorder
}

func envelopeOf(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()

	var body struct {
		Error map[string]any `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode envelope %q: %v", recorder.Body.String(), err)
	}
	if body.Error == nil {
		t.Fatalf("body %q carries no error envelope", recorder.Body.String())
	}
	return body.Error
}

type acceptAll struct{}

func (acceptAll) Authorize(context.Context, *http.Request, api.Operation) (api.Principal, error) {
	return api.Principal{Identity: "operator@example", Effective: "operator@example", Method: "bearer", Scope: "cluster:one"}, nil
}

func TestRegistryRefusesDuplicateOperationIDs(t *testing.T) {
	registry := api.NewRegistry()
	registry.Add(protected(func(http.ResponseWriter, *http.Request) {}))

	defer func() {
		recovered := recover()
		if recovered == nil {
			t.Fatal("a duplicate operation id was accepted")
		}
		if !strings.Contains(recovered.(string), "getProbe") {
			t.Fatalf("panic = %v, want it to name the duplicate id", recovered)
		}
	}()
	registry.Add(protected(func(http.ResponseWriter, *http.Request) {}))
}

func TestRegistryRefusesDuplicateMethodAndPath(t *testing.T) {
	registry := api.NewRegistry()
	registry.Add(protected(func(http.ResponseWriter, *http.Request) {}))

	duplicate := protected(func(http.ResponseWriter, *http.Request) {})
	duplicate.ID = "getProbeAgain"

	defer func() {
		recovered := recover()
		if recovered == nil {
			t.Fatal("a duplicate method and path was accepted")
		}
		if !strings.Contains(recovered.(string), "/api/v1/probe") {
			t.Fatalf("panic = %v, want it to name the duplicate path", recovered)
		}
	}()
	registry.Add(duplicate)
}

func TestPublicOperationAnswersWithoutAPrincipal(t *testing.T) {
	registry := api.NewRegistry()
	registry.Add(api.Operation{
		ID:      "getOpen",
		Method:  http.MethodGet,
		Path:    "/open",
		Public:  true,
		Handler: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) },
	})

	recorder := serve(t, registry, api.DenyAll, httptest.NewRequest(http.MethodGet, "/open", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
}

func TestPublicMutatingOperationConsultsTheAuthorizer(t *testing.T) {
	registry := api.NewRegistry()
	registry.Add(api.Operation{
		ID:       "postOpen",
		Method:   http.MethodPost,
		Path:     "/open",
		Public:   true,
		Mutating: true,
		Handler:  func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) },
	})

	recorder := serve(t, registry, api.DenyAll, httptest.NewRequest(http.MethodPost, "/open", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 from the authorizer", recorder.Code)
	}

	recorder = serve(t, registry, acceptAll{}, httptest.NewRequest(http.MethodPost, "/open", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 from the handler", recorder.Code)
	}
}

func TestProtectedOperationIsDeniedByDefault(t *testing.T) {
	registry := api.NewRegistry()
	registry.Add(protected(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	request := httptest.NewRequest(http.MethodGet, "/api/v1/probe", nil)
	recorder := serve(t, registry, nil, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", recorder.Code)
	}
	envelope := envelopeOf(t, recorder)
	if envelope["code"] != api.CodeUnauthorized {
		t.Fatalf("code = %v, want %s", envelope["code"], api.CodeUnauthorized)
	}
	if envelope["severity"] != api.SeverityError {
		t.Fatalf("severity = %v, want %s", envelope["severity"], api.SeverityError)
	}
	for key := range envelope {
		if key != "code" && key != "severity" && key != "params" {
			t.Fatalf("envelope carries the extra key %q: %v", key, envelope)
		}
	}
	if recorder.Header().Get("X-Request-Id") == "" {
		t.Fatal("response carries no X-Request-Id")
	}
}

func TestProtectedOperationReceivesTheAuthenticatedPrincipal(t *testing.T) {
	registry := api.NewRegistry()
	registry.Add(protected(func(w http.ResponseWriter, r *http.Request) {
		principal, ok := api.PrincipalFrom(r.Context())
		if !ok {
			api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
			return
		}
		_ = json.NewEncoder(w).Encode(echoResponse{Identity: principal.Identity, Scope: principal.Scope})
	}))

	recorder := serve(t, registry, acceptAll{}, httptest.NewRequest(http.MethodGet, "/api/v1/probe", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}

	var body echoResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Identity != "operator@example" || body.Scope != "cluster:one" {
		t.Fatalf("principal = %+v", body)
	}
}

func TestAuthorizerRefusalMapsToAStableCode(t *testing.T) {
	registry := api.NewRegistry()
	registry.Add(protected(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	cases := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{name: "unauthorized", err: api.ErrUnauthorized, status: http.StatusUnauthorized, code: api.CodeUnauthorized},
		{name: "forbidden", err: api.ErrForbidden, status: http.StatusForbidden, code: api.CodeForbidden},
		{name: "unexpected", err: errors.New("boom"), status: http.StatusInternalServerError, code: api.CodeInternal},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := serve(t, registry, refusing{tc.err}, httptest.NewRequest(http.MethodGet, "/api/v1/probe", nil))
			if recorder.Code != tc.status {
				t.Fatalf("status = %d, want %d", recorder.Code, tc.status)
			}
			if code := envelopeOf(t, recorder)["code"]; code != tc.code {
				t.Fatalf("code = %v, want %s", code, tc.code)
			}
		})
	}
}

type refusing struct{ err error }

func (r refusing) Authorize(context.Context, *http.Request, api.Operation) (api.Principal, error) {
	return api.Principal{}, r.err
}

func TestPanicBecomesAnInternalErrorWithoutProse(t *testing.T) {
	registry := api.NewRegistry()
	registry.Add(protected(func(http.ResponseWriter, *http.Request) {
		panic("handler exploded")
	}))

	recorder := serve(t, registry, acceptAll{}, httptest.NewRequest(http.MethodGet, "/api/v1/probe", nil))

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", recorder.Code)
	}
	envelope := envelopeOf(t, recorder)
	if envelope["code"] != api.CodeInternal {
		t.Fatalf("code = %v, want %s", envelope["code"], api.CodeInternal)
	}
	if strings.Contains(recorder.Body.String(), "handler exploded") {
		t.Fatalf("response leaks the panic: %s", recorder.Body.String())
	}
}

func TestRequestIDIsGeneratedAndEchoed(t *testing.T) {
	registry := api.NewRegistry()
	registry.Add(api.Operation{
		ID:      "getOpen",
		Method:  http.MethodGet,
		Path:    "/open",
		Public:  true,
		Handler: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) },
	})

	generated := serve(t, registry, api.DenyAll, httptest.NewRequest(http.MethodGet, "/open", nil))
	if generated.Header().Get("X-Request-Id") == "" {
		t.Fatal("no request id was generated")
	}

	request := httptest.NewRequest(http.MethodGet, "/open", nil)
	request.Header.Set("X-Request-Id", "abc-123")
	echoed := serve(t, registry, api.DenyAll, request)
	if got := echoed.Header().Get("X-Request-Id"); got != "abc-123" {
		t.Fatalf("X-Request-Id = %q, want the supplied value", got)
	}
}

func TestFailWritesTheStableEnvelope(t *testing.T) {
	registry := api.NewRegistry()
	registry.Add(api.Operation{
		ID:     "getOpen",
		Method: http.MethodGet,
		Path:   "/open",
		Public: true,
		Handler: func(w http.ResponseWriter, r *http.Request) {
			api.Fail(w, r, http.StatusConflict, api.CodeConflict, map[string]string{"field": "idempotency_key"})
		},
	})

	recorder := serve(t, registry, api.DenyAll, httptest.NewRequest(http.MethodGet, "/open", nil))
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", recorder.Code)
	}
	if got := recorder.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Fatalf("content type = %q", got)
	}

	var body struct {
		Error struct {
			Code     string            `json:"code"`
			Severity string            `json:"severity"`
			Params   map[string]string `json:"params"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if body.Error.Code != api.CodeConflict || body.Error.Severity != api.SeverityError {
		t.Fatalf("envelope = %+v", body.Error)
	}
	if body.Error.Params["field"] != "idempotency_key" {
		t.Fatalf("params = %v", body.Error.Params)
	}
}

func TestUnregisteredPathIsNotFound(t *testing.T) {
	registry := api.NewRegistry()
	registry.Add(protected(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	recorder := serve(t, registry, acceptAll{}, httptest.NewRequest(http.MethodGet, "/api/v1/absent", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", recorder.Code)
	}
}
