package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/Julianfreak/micro-test/internal/auth"
)

type TokenValidator interface {
	ValidateToken(string) error
}

func NewAuthMiddleware(validator TokenValidator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/auth/token" || r.URL.Path == "/auth/login" || r.URL.Path == "/auth/logout" ||
				r.URL.Path == "/auth/google/login" || r.URL.Path == "/auth/google/callback" {
				next.ServeHTTP(w, r)
				return
			}
			if r.URL.Path == "/health" || r.URL.Path == "/health/live" || r.URL.Path == "/health/ready" {
				next.ServeHTTP(w, r)
				return
			}

			token := ""
			if authorization := r.Header.Get("Authorization"); authorization != "" {
				parts := strings.Fields(authorization)
				if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
					token = parts[1]
				}
			} else if cookie, err := r.Cookie(auth.SessionCookieName); err == nil {
				token = cookie.Value
			}
			if token == "" || validator.ValidateToken(token) != nil {
				w.Header().Set("WWW-Authenticate", "Bearer")
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				if err := json.NewEncoder(w).Encode(errorResponse{Error: "unauthorized"}); err != nil {
					slog.Error("write unauthorized response", "error", err)
				}
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
