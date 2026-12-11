package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Julianfreak/micro-test/internal/auth"
)

func TestTokenHandlerIssuesBearerToken(t *testing.T) {
	manager, err := auth.NewManager("operator", "strong-password", "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/auth/token",
		strings.NewReader(`{"username":"operator","password":"strong-password"}`))
	NewTokenHandler(manager).ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", response.Code, http.StatusOK, response.Body)
	}
	var result tokenResponse
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode token response: %v", err)
	}
	if result.AccessToken == "" || result.TokenType != "Bearer" || result.ExpiresIn != 86400 {
		t.Fatalf("unexpected token response: %+v", result)
	}
	if err := manager.ValidateToken(result.AccessToken); err != nil {
		t.Fatalf("ValidateToken() error = %v", err)
	}
	if cookies := response.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("bearer response cookies = %d, want 0", len(cookies))
	}
}

func TestCredentialLoginHandlerSetsSessionCookie(t *testing.T) {
	manager, err := auth.NewManager("operator", "strong-password", "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/auth/login",
		strings.NewReader(`{"username":"operator","password":"strong-password"}`))
	NewCredentialLoginHandler(manager, true).ServeHTTP(response, request)

	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body: %s", response.Code, http.StatusNoContent, response.Body)
	}
	cookies := response.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != auth.SessionCookieName ||
		!cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].Path != "/" ||
		cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected credential session cookie: %+v", cookies)
	}
	if err := manager.ValidateToken(cookies[0].Value); err != nil {
		t.Fatalf("ValidateToken(session cookie) error = %v", err)
	}
}

func TestCredentialLoginHandlerRejectsInvalidCredentials(t *testing.T) {
	manager, err := auth.NewManager("operator", "strong-password", "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/auth/login",
		strings.NewReader(`{"username":"operator","password":"wrong"}`))
	NewCredentialLoginHandler(manager, false).ServeHTTP(response, request)

	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusUnauthorized)
	}
	if cookies := response.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("invalid credentials set %d cookies, want 0", len(cookies))
	}
}

func TestSessionHandlerReturnsAuthenticatedStatus(t *testing.T) {
	response := httptest.NewRecorder()
	NewSessionHandler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/auth/session", nil))

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("session response must not be cached")
	}
	var result sessionResponse
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode session response: %v", err)
	}
	if result.Status != "authenticated" {
		t.Fatalf("session status = %q, want authenticated", result.Status)
	}
}

func TestLogoutHandlerExpiresSessionCookie(t *testing.T) {
	response := httptest.NewRecorder()
	NewLogoutHandler(true).ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/auth/logout", nil))

	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNoContent)
	}
	cookies := response.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != auth.SessionCookieName ||
		!cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].MaxAge != -1 {
		t.Fatalf("unexpected logout cookie: %+v", cookies)
	}
}

func TestTokenHandlerRejectsInvalidCredentialsAndJSON(t *testing.T) {
	manager, err := auth.NewManager("operator", "strong-password", "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	tests := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{name: "invalid credentials", body: `{"username":"operator","password":"wrong"}`, wantStatus: http.StatusUnauthorized},
		{name: "malformed JSON", body: `{"username":`, wantStatus: http.StatusBadRequest},
		{name: "unknown field", body: `{"username":"operator","password":"strong-password","admin":true}`, wantStatus: http.StatusBadRequest},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/auth/token", strings.NewReader(test.body))
			NewTokenHandler(manager).ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s", response.Code, test.wantStatus, response.Body)
			}
		})
	}
}
