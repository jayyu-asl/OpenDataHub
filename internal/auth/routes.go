package auth

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
)

const maxBodyBytes = 1 << 20

type SignInRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type SignInResponse struct {
	Identity          string    `json:"identity"`
	CSRFToken         string    `json:"csrf_token"`
	IdleExpiresAt     time.Time `json:"idle_expires_at"`
	AbsoluteExpiresAt time.Time `json:"absolute_expires_at"`
}

type SessionResponse struct {
	Identity          string      `json:"identity"`
	DisplayName       string      `json:"display_name"`
	Method            string      `json:"method"`
	Scope             string      `json:"scope"`
	Grants            []api.Grant `json:"grants"`
	IdleExpiresAt     *time.Time  `json:"idle_expires_at" jsonschema:"nullable"`
	AbsoluteExpiresAt *time.Time  `json:"absolute_expires_at" jsonschema:"nullable"`
}

type BootstrapRequest struct {
	Token    string `json:"token"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type BootstrapResponse struct {
	Identity string `json:"identity"`
	Username string `json:"username"`
}

type TokenRequest struct {
	Name string `json:"name"`
}

type TokenIssuedResponse struct {
	TokenID   string    `json:"token_id"`
	Name      string    `json:"name"`
	Token     string    `json:"token"`
	CreatedAt time.Time `json:"created_at"`
}

type TokenSummaryResponse struct {
	TokenID    string     `json:"token_id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at" jsonschema:"nullable"`
	RevokedAt  *time.Time `json:"revoked_at" jsonschema:"nullable"`
}

type TokenListResponse struct {
	Tokens []TokenSummaryResponse `json:"tokens"`
}

type RevocationResponse struct {
	Revoked bool `json:"revoked"`
}

func Register(registry *api.Registry, service *Service) {
	registry.Add(api.Operation{
		ID:       "createSession",
		Success:  http.StatusCreated,
		Method:   http.MethodPost,
		Path:     "/api/v1/session",
		Summary:  "Sign in and open a cookie session",
		Tags:     []string{"session"},
		Public:   true,
		Request:  SignInRequest{},
		Response: SignInResponse{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			var request SignInRequest
			if !decode(w, r, &request) {
				return
			}
			signed, err := service.SignIn(r.Context(), r, request.Username, request.Password)
			if err != nil {
				refuse(w, r, err)
				return
			}
			http.SetCookie(w, &http.Cookie{
				Name:     CookieName,
				Value:    signed.SessionSecret,
				Path:     cookiePath,
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
				Secure:   service.CookieSecure(),
			})
			api.WriteJSON(w, r, http.StatusCreated, SignInResponse{
				Identity:          signed.Identity,
				CSRFToken:         signed.CSRFToken,
				IdleExpiresAt:     signed.IdleExpiresAt,
				AbsoluteExpiresAt: signed.AbsoluteExpiresAt,
			})
		},
	})

	registry.Add(api.Operation{
		ID:       "getSession",
		Method:   http.MethodGet,
		Path:     "/api/v1/session",
		Summary:  "Report the signed-in identity, its grants and its session lifetimes",
		Tags:     []string{"session"},
		Response: SessionResponse{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			principal, ok := api.PrincipalFrom(r.Context())
			if !ok {
				api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
				return
			}
			view, err := service.SelfView(r.Context(), r, principal)
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, sessionResponse(view))
		},
	})

	registry.Add(api.Operation{
		ID:       "deleteSession",
		Method:   http.MethodDelete,
		Path:     "/api/v1/session",
		Summary:  "Sign out and revoke the current session",
		Tags:     []string{"session"},
		Response: RevocationResponse{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			cookie, err := r.Cookie(CookieName)
			if err != nil || cookie.Value == "" {
				api.Fail(w, r, http.StatusUnauthorized, api.CodeUnauthorized, map[string]string{"field": "session"})
				return
			}
			if err := service.SignOut(r.Context(), r, cookie.Value); err != nil {
				refuse(w, r, err)
				return
			}
			http.SetCookie(w, &http.Cookie{
				Name:     CookieName,
				Value:    "",
				Path:     cookiePath,
				MaxAge:   -1,
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
				Secure:   service.CookieSecure(),
			})
			api.WriteJSON(w, r, http.StatusOK, RevocationResponse{Revoked: true})
		},
	})

	registry.Add(api.Operation{
		ID:       "createToken",
		Success:  http.StatusCreated,
		Method:   http.MethodPost,
		Path:     "/api/v1/tokens",
		Summary:  "Issue a named bearer token for the signed-in identity",
		Tags:     []string{"token"},
		Mutating: true,
		Request:  TokenRequest{},
		Response: TokenIssuedResponse{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			principal, ok := api.PrincipalFrom(r.Context())
			if !ok {
				api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
				return
			}
			var request TokenRequest
			if !decode(w, r, &request) {
				return
			}
			issued, err := service.CreateToken(r.Context(), r, principal, request.Name)
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusCreated, TokenIssuedResponse{
				TokenID:   issued.TokenID,
				Name:      issued.Name,
				Token:     issued.Token,
				CreatedAt: issued.CreatedAt,
			})
		},
	})

	registry.Add(api.Operation{
		ID:       "listTokens",
		Method:   http.MethodGet,
		Path:     "/api/v1/tokens",
		Summary:  "List the bearer tokens of the signed-in identity",
		Tags:     []string{"token"},
		Response: TokenListResponse{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			principal, ok := api.PrincipalFrom(r.Context())
			if !ok {
				api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
				return
			}
			summaries, err := service.ListTokens(r.Context(), principal)
			if err != nil {
				refuse(w, r, err)
				return
			}
			listed := make([]TokenSummaryResponse, 0, len(summaries))
			for _, summary := range summaries {
				listed = append(listed, TokenSummaryResponse{
					TokenID:    summary.TokenID,
					Name:       summary.Name,
					CreatedAt:  summary.CreatedAt,
					LastUsedAt: summary.LastUsedAt,
					RevokedAt:  summary.RevokedAt,
				})
			}
			api.WriteJSON(w, r, http.StatusOK, TokenListResponse{Tokens: listed})
		},
	})

	registry.Add(api.Operation{
		ID:       "deleteToken",
		Method:   http.MethodDelete,
		Path:     "/api/v1/tokens/{token_id}",
		Summary:  "Revoke one of the bearer tokens of the signed-in identity",
		Tags:     []string{"token"},
		Mutating: true,
		Response: RevocationResponse{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			principal, ok := api.PrincipalFrom(r.Context())
			if !ok {
				api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
				return
			}
			if err := service.RevokeToken(r.Context(), r, principal, r.PathValue("token_id")); err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusOK, RevocationResponse{Revoked: true})
		},
	})

	registry.Add(api.Operation{
		ID:       "bootstrapAdministrator",
		Success:  http.StatusCreated,
		Method:   http.MethodPost,
		Path:     "/api/v1/bootstrap",
		Summary:  "Create the first administrator from a single-use bootstrap token",
		Tags:     []string{"session"},
		Public:   true,
		Mutating: true,
		Request:  BootstrapRequest{},
		Response: BootstrapResponse{},
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if service == nil {
				unavailable(w, r)
				return
			}
			var request BootstrapRequest
			if !decode(w, r, &request) {
				return
			}
			created, err := service.Bootstrap(r.Context(), r, request.Token, request.Username, request.Password)
			if err != nil {
				refuse(w, r, err)
				return
			}
			api.WriteJSON(w, r, http.StatusCreated, BootstrapResponse{Identity: created.Identity, Username: created.Username})
		},
	})
}

func sessionResponse(view SessionView) SessionResponse {
	grants := view.Grants
	if grants == nil {
		grants = []api.Grant{}
	}
	return SessionResponse{
		Identity:          view.Identity,
		DisplayName:       view.DisplayName,
		Method:            view.Method,
		Scope:             view.Scope,
		Grants:            grants,
		IdleExpiresAt:     view.IdleExpiresAt,
		AbsoluteExpiresAt: view.AbsoluteExpiresAt,
	}
}

func decode(w http.ResponseWriter, r *http.Request, target any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err := decoder.Decode(target); err != nil {
		api.Fail(w, r, http.StatusBadRequest, api.CodeInvalidRequest, map[string]string{"field": "body"})
		return false
	}
	return true
}

func refuse(w http.ResponseWriter, r *http.Request, err error) {
	if api.FailDenial(w, r, err) {
		return
	}
	var field *FieldError
	if errors.As(err, &field) {
		api.Fail(w, r, http.StatusBadRequest, api.CodeInvalidRequest, map[string]string{"field": field.Field})
		return
	}
	if errors.Is(err, ErrBootstrapDone) {
		api.Fail(w, r, http.StatusConflict, api.CodeConflict, map[string]string{"reason": "bootstrap_completed"})
		return
	}
	slog.Error("auth: cannot serve the request", "request_id", requestID(r), "error", err)
	api.Fail(w, r, http.StatusInternalServerError, api.CodeInternal, nil)
}

func unavailable(w http.ResponseWriter, r *http.Request) {
	api.Fail(w, r, http.StatusServiceUnavailable, api.CodeUnavailable, map[string]string{
		"component": api.ComponentDatabase,
		"reason":    api.ReasonDatabaseUnreachable,
	})
}
