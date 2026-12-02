package httpapi

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/Julianfreak/micro-test/internal/auth"
)

const (
	googleOAuthCookiePath = "/auth/google/"
	googleOAuthCookieTTL  = 5 * time.Minute
	googleStateCookie     = "micro_test_google_state"
	googleNonceCookie     = "micro_test_google_nonce"
	googleVerifierCookie  = "micro_test_google_verifier"
)

type SessionTokenIssuer interface {
	IssueSessionToken(subject string) (string, error)
}

// @Summary      Start Google OpenID Connect login
// @Tags         auth
// @Success      302
// @Failure      500 {object} errorResponse
// @Router       /auth/google/login [get]
func NewGoogleLoginHandler(flow auth.GoogleAuthenticator, secureCookie bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state, err := randomOAuthValue()
		if err != nil {
			slog.ErrorContext(r.Context(), "generate Google OAuth state", "error", err)
			writeError(w, http.StatusInternalServerError, "could not start Google sign-in")
			return
		}
		nonce, err := randomOAuthValue()
		if err != nil {
			slog.ErrorContext(r.Context(), "generate Google OIDC nonce", "error", err)
			writeError(w, http.StatusInternalServerError, "could not start Google sign-in")
			return
		}
		verifier, err := randomOAuthValue()
		if err != nil {
			slog.ErrorContext(r.Context(), "generate Google PKCE verifier", "error", err)
			writeError(w, http.StatusInternalServerError, "could not start Google sign-in")
			return
		}

		authorizationURL, err := flow.AuthorizationURL(state, nonce, verifier)
		if err != nil {
			slog.ErrorContext(r.Context(), "build Google authorization URL", "error", err)
			writeError(w, http.StatusInternalServerError, "could not start Google sign-in")
			return
		}
		parsedAuthorizationURL, err := url.ParseRequestURI(authorizationURL)
		if err != nil {
			slog.ErrorContext(r.Context(), "invalid Google authorization URL", "error", err)
			writeError(w, http.StatusInternalServerError, "could not start Google sign-in")
			return
		}
		if parsedAuthorizationURL.Scheme != "https" || parsedAuthorizationURL.Host != "accounts.google.com" {
			slog.ErrorContext(r.Context(), "unexpected Google authorization endpoint", "host", parsedAuthorizationURL.Host)
			writeError(w, http.StatusInternalServerError, "could not start Google sign-in")
			return
		}

		w.Header().Set("Cache-Control", "no-store")
		setOAuthCookie(w, googleStateCookie, state, secureCookie)
		setOAuthCookie(w, googleNonceCookie, nonce, secureCookie)
		setOAuthCookie(w, googleVerifierCookie, verifier, secureCookie)
		http.Redirect(w, r, authorizationURL, http.StatusFound)
	})
}

// @Summary      Complete Google OpenID Connect login
// @Tags         auth
// @Success      303
// @Router       /auth/google/callback [get]
func NewGoogleCallbackHandler(flow auth.GoogleAuthenticator, issuer SessionTokenIssuer, secureCookie bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		clearOAuthCookies(w, secureCookie)

		query := r.URL.Query()
		state, hasState := singleQueryValue(query, "state")
		code, hasCode := singleQueryValue(query, "code")
		stateCookie, hasStateCookie := singleRequestCookie(r, googleStateCookie)
		nonceCookie, hasNonceCookie := singleRequestCookie(r, googleNonceCookie)
		verifierCookie, hasVerifierCookie := singleRequestCookie(r, googleVerifierCookie)
		if query.Get("error") != "" || !hasState || !hasCode ||
			!hasStateCookie || !hasNonceCookie || !hasVerifierCookie ||
			stateCookie.Value == "" || nonceCookie.Value == "" || verifierCookie.Value == "" ||
			!constantTimeEqual(state, stateCookie.Value) {
			redirectToSignInError(w, r)
			return
		}

		subject, err := flow.Authenticate(
			r.Context(),
			code,
			verifierCookie.Value,
			nonceCookie.Value,
		)
		if err != nil {
			slog.WarnContext(r.Context(), "Google sign-in failed", "error", err)
			redirectToSignInError(w, r)
			return
		}
		token, err := issuer.IssueSessionToken(subject)
		if err != nil {
			slog.ErrorContext(r.Context(), "issue Google session token", "error", err)
			redirectToSignInError(w, r)
			return
		}

		setSessionCookie(w, token, secureCookie)
		http.Redirect(w, r, "/", http.StatusSeeOther)
	})
}

func randomOAuthValue() (string, error) {
	value := make([]byte, 32)
	if _, err := rand.Read(value); err != nil {
		return "", fmt.Errorf("generate cryptographically secure OAuth value: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}

func setOAuthCookie(w http.ResponseWriter, name, value string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     googleOAuthCookiePath,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(googleOAuthCookieTTL.Seconds()),
		Expires:  time.Now().Add(googleOAuthCookieTTL),
	})
}

func clearOAuthCookies(w http.ResponseWriter, secure bool) {
	for _, name := range []string{googleStateCookie, googleNonceCookie, googleVerifierCookie} {
		http.SetCookie(w, &http.Cookie{
			Name:     name,
			Value:    "",
			Path:     googleOAuthCookiePath,
			HttpOnly: true,
			Secure:   secure,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   -1,
			Expires:  time.Unix(0, 0),
		})
	}
}

func singleRequestCookie(r *http.Request, name string) (*http.Cookie, bool) {
	var found *http.Cookie
	for _, cookie := range r.Cookies() {
		if cookie.Name != name {
			continue
		}
		if found != nil {
			return nil, false
		}
		found = cookie
	}
	return found, found != nil
}

func singleQueryValue(query url.Values, name string) (string, bool) {
	values := query[name]
	if len(values) != 1 || values[0] == "" {
		return "", false
	}
	return values[0], true
}

func constantTimeEqual(left, right string) bool {
	return len(left) == len(right) && subtle.ConstantTimeCompare([]byte(left), []byte(right)) == 1
}

func redirectToSignInError(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/?auth_error=google", http.StatusSeeOther)
}
