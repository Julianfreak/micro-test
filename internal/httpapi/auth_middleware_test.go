package httpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Julianfreak/micro-test/internal/auth"
)

type fakeTokenValidator struct {
	validToken string
}

func (v fakeTokenValidator) ValidateToken(token string) error {
	if token != v.validToken {
		return errors.New("invalid token")
	}
	return nil
}

func TestAuthMiddlewareProtectsRoutesAndAllowsConfiguredCredentials(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := NewAuthMiddleware(fakeTokenValidator{validToken: "valid"})(next)

	tests := []struct {
		name       string
		path       string
		authHeader string
		cookie     string
		wantStatus int
	}{
		{name: "missing token", path: "/items", wantStatus: http.StatusUnauthorized},
		{name: "image route requires authentication", path: "/items/SKU-1/images", wantStatus: http.StatusUnauthorized},
		{name: "token route is public", path: "/auth/token", wantStatus: http.StatusNoContent},
		{name: "credential login route is public", path: "/auth/login", wantStatus: http.StatusNoContent},
		{name: "session route requires authentication", path: "/auth/session", wantStatus: http.StatusUnauthorized},
		{name: "logout route is public", path: "/auth/logout", wantStatus: http.StatusNoContent},
		{name: "Google login route is public", path: "/auth/google/login", wantStatus: http.StatusNoContent},
		{name: "Google callback route is public", path: "/auth/google/callback", wantStatus: http.StatusNoContent},
		{name: "health alias is public", path: "/health", wantStatus: http.StatusNoContent},
		{name: "liveness route is public", path: "/health/live", wantStatus: http.StatusNoContent},
		{name: "readiness route is public", path: "/health/ready", wantStatus: http.StatusNoContent},
		{name: "health route does not accept a suffix", path: "/health/other", wantStatus: http.StatusUnauthorized},
		{name: "valid bearer token", path: "/items", authHeader: "Bearer valid", wantStatus: http.StatusNoContent},
		{name: "valid session cookie", path: "/items", cookie: "valid", wantStatus: http.StatusNoContent},
		{name: "valid session cookie authenticates image route", path: "/items/SKU-1/images", cookie: "valid", wantStatus: http.StatusNoContent},
		{name: "valid session cookie authenticates session route", path: "/auth/session", cookie: "valid", wantStatus: http.StatusNoContent},
		{name: "wrong authorization scheme", path: "/items", authHeader: "Basic token", wantStatus: http.StatusUnauthorized},
		{name: "invalid bearer token", path: "/items", authHeader: "Bearer invalid", wantStatus: http.StatusUnauthorized},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, test.path, nil)
			if test.authHeader != "" {
				request.Header.Set("Authorization", test.authHeader)
			}
			if test.cookie != "" {
				request.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: test.cookie})
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d", response.Code, test.wantStatus)
			}
			if test.wantStatus == http.StatusUnauthorized &&
				response.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Fatal("unauthorized response missing WWW-Authenticate header")
			}
		})
	}
}
