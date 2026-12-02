package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/Julianfreak/micro-test/internal/auth"
)

type fakeGoogleOAuthFlow struct {
	subject  string
	err      error
	code     string
	nonce    string
	verifier string
}

func (f *fakeGoogleOAuthFlow) AuthorizationURL(state, nonce, verifier string) (string, error) {
	query := url.Values{
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge":        {verifier},
		"code_challenge_method": {"S256"},
	}
	return "https://accounts.google.com/o/oauth2/v2/auth?" + query.Encode(), nil
}

func (f *fakeGoogleOAuthFlow) Authenticate(_ context.Context, code, verifier, nonce string) (string, error) {
	f.code = code
	f.verifier = verifier
	f.nonce = nonce
	return f.subject, f.err
}

func TestGoogleLoginHandlerCreatesSecureOAuthCookiesAndRedirects(t *testing.T) {
	flow := &fakeGoogleOAuthFlow{}
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/auth/google/login", nil)
	NewGoogleLoginHandler(flow, true).ServeHTTP(response, request)

	if response.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusFound)
	}
	location, err := url.Parse(response.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect location: %v", err)
	}
	cookies := response.Result().Cookies()
	if len(cookies) != 3 {
		t.Fatalf("OAuth cookies = %d, want 3", len(cookies))
	}
	values := make(map[string]string, len(cookies))
	for _, cookie := range cookies {
		if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode ||
			cookie.Path != googleOAuthCookiePath || cookie.MaxAge != int(googleOAuthCookieTTL.Seconds()) {
			t.Errorf("unexpected OAuth cookie: %+v", cookie)
		}
		values[cookie.Name] = cookie.Value
	}
	query := location.Query()
	if query.Get("state") != values[googleStateCookie] ||
		query.Get("nonce") != values[googleNonceCookie] ||
		query.Get("code_challenge") != values[googleVerifierCookie] ||
		query.Get("code_challenge_method") != "S256" {
		t.Fatalf("OAuth redirect does not match secure cookies: %s", location)
	}
}

func TestGoogleCallbackIssuesSessionOnlyAfterValidStateAndIdentity(t *testing.T) {
	manager, err := auth.NewManager("operator", "strong-password", "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	flow := &fakeGoogleOAuthFlow{subject: "google-subject"}
	cookies := googleOAuthCookies(t, flow)
	state := cookies[googleStateCookie].Value
	callback := NewGoogleCallbackHandler(flow, manager, true)

	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/auth/google/callback?state="+url.QueryEscape(state)+"&code=authorization-code", nil)
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	callback.ServeHTTP(response, request)

	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/" {
		t.Fatalf("callback response = %d %q, want redirect to /", response.Code, response.Header().Get("Location"))
	}
	if flow.code != "authorization-code" ||
		flow.verifier != cookies[googleVerifierCookie].Value ||
		flow.nonce != cookies[googleNonceCookie].Value {
		t.Fatal("callback did not pass the authorization code, PKCE verifier, and nonce to the identity verifier")
	}

	var sessionCookie *http.Cookie
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == auth.SessionCookieName {
			sessionCookie = cookie
		}
	}
	if sessionCookie == nil || !sessionCookie.HttpOnly || !sessionCookie.Secure ||
		sessionCookie.SameSite != http.SameSiteLaxMode || sessionCookie.Path != "/" {
		t.Fatalf("unexpected session cookie: %+v", sessionCookie)
	}
	if err := manager.ValidateToken(sessionCookie.Value); err != nil {
		t.Fatalf("ValidateToken(session cookie) error = %v", err)
	}
}

func TestGoogleCallbackRejectsInvalidStateAndProviderErrors(t *testing.T) {
	manager, err := auth.NewManager("operator", "strong-password", "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	tests := []struct {
		name                 string
		query                string
		cookieState          string
		flowError            error
		duplicateStateQuery  bool
		duplicateStateCookie bool
		wantFlowCall         bool
	}{
		{
			name:        "state mismatch",
			query:       "?state=invalid&code=authorization-code",
			cookieState: "state-from-cookie",
		},
		{
			name:        "duplicate state query",
			query:       "?state=valid-state&state=valid-state&code=authorization-code",
			cookieState: "valid-state",
		},
		{
			name:                 "duplicate state cookie",
			query:                "?state=valid-state&code=authorization-code",
			cookieState:          "valid-state",
			duplicateStateCookie: true,
		},
		{
			name:        "provider denied",
			query:       "?state=valid-state&error=access_denied",
			cookieState: "valid-state",
		},
		{
			name:         "identity verification failed",
			query:        "?state=valid-state&code=authorization-code",
			cookieState:  "valid-state",
			flowError:    errors.New("invalid ID token"),
			wantFlowCall: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			flow := &fakeGoogleOAuthFlow{subject: "google-subject", err: test.flowError}
			cookies := googleOAuthCookies(t, flow)
			cookies[googleStateCookie] = &http.Cookie{Name: googleStateCookie, Value: test.cookieState}

			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/auth/google/callback"+test.query, nil)
			for _, cookie := range cookies {
				request.AddCookie(cookie)
			}
			if test.duplicateStateCookie {
				request.AddCookie(&http.Cookie{Name: googleStateCookie, Value: test.cookieState})
			}
			NewGoogleCallbackHandler(flow, manager, false).ServeHTTP(response, request)

			if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/?auth_error=google" {
				t.Fatalf("callback response = %d %q, want sign-in error redirect", response.Code, response.Header().Get("Location"))
			}
			for _, cookie := range response.Result().Cookies() {
				if cookie.Name == auth.SessionCookieName {
					t.Fatal("failed callback must not create a session")
				}
			}
			if (flow.code != "") != test.wantFlowCall {
				t.Fatalf("flow called = %t, want %t", flow.code != "", test.wantFlowCall)
			}
		})
	}
}

func googleOAuthCookies(t *testing.T, flow *fakeGoogleOAuthFlow) map[string]*http.Cookie {
	t.Helper()
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/auth/google/login", nil)
	NewGoogleLoginHandler(flow, false).ServeHTTP(response, request)
	if response.Code != http.StatusFound {
		t.Fatalf("login response = %d, want %d", response.Code, http.StatusFound)
	}
	cookies := make(map[string]*http.Cookie, 3)
	for _, cookie := range response.Result().Cookies() {
		cookies[cookie.Name] = cookie
	}
	return cookies
}
