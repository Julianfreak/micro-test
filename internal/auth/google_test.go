package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/oauth2"
)

func TestGoogleOIDCAuthenticatorVerifiesIdentityAndPKCE(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/keys":
			exponent := big.NewInt(int64(privateKey.PublicKey.E)).Bytes()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"keys": []map[string]string{{
					"kty": "RSA",
					"alg": "RS256",
					"use": "sig",
					"kid": "test-key",
					"n":   base64.RawURLEncoding.EncodeToString(privateKey.PublicKey.N.Bytes()),
					"e":   base64.RawURLEncoding.EncodeToString(exponent),
				}},
			})
		case "/token":
			if err := r.ParseForm(); err != nil {
				http.Error(w, "invalid form", http.StatusBadRequest)
				return
			}
			if r.Form.Get("code_verifier") != "valid-pkce-verifier" {
				http.Error(w, "invalid verifier", http.StatusBadRequest)
				return
			}
			nonce := "expected-nonce"
			emailVerified := true
			issuer := server.URL
			audience := "test-client"
			switch r.Form.Get("code") {
			case "wrong-nonce":
				nonce = "different-nonce"
			case "unverified-email":
				emailVerified = false
			case "wrong-issuer":
				issuer = "https://attacker.example"
			case "wrong-audience":
				audience = "different-client"
			}
			claims := jwt.MapClaims{
				"iss":            issuer,
				"sub":            "google-subject-123",
				"aud":            audience,
				"iat":            time.Now().Unix(),
				"exp":            time.Now().Add(time.Hour).Unix(),
				"nonce":          nonce,
				"email":          "user@example.com",
				"email_verified": emailVerified,
			}
			idToken := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
			idToken.Header["kid"] = "test-key"
			signed, err := idToken.SignedString(privateKey)
			if err != nil {
				http.Error(w, "could not sign token", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "google-access-token",
				"token_type":   "Bearer",
				"expires_in":   3600,
				"id_token":     signed,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	authenticator, err := newGoogleOIDCAuthenticator(
		"test-client",
		"test-secret",
		server.URL+"/auth/google/callback",
		server.URL,
		server.URL+"/authorize",
		server.URL+"/token",
		server.URL+"/keys",
		server.Client(),
	)
	if err != nil {
		t.Fatalf("newGoogleOIDCAuthenticator() error = %v", err)
	}

	authorizationURL, err := authenticator.AuthorizationURL("test-state", "expected-nonce", "valid-pkce-verifier")
	if err != nil {
		t.Fatalf("AuthorizationURL() error = %v", err)
	}
	authorization, err := url.Parse(authorizationURL)
	if err != nil {
		t.Fatalf("parse authorization URL: %v", err)
	}
	if authorization.Query().Get("state") != "test-state" ||
		authorization.Query().Get("nonce") != "expected-nonce" ||
		authorization.Query().Get("code_challenge") != oauth2.S256ChallengeFromVerifier("valid-pkce-verifier") ||
		authorization.Query().Get("code_challenge_method") != "S256" {
		t.Fatalf("authorization URL missing OAuth security parameters: %s", authorization)
	}

	subject, err := authenticator.Authenticate(context.Background(), "valid-code", "valid-pkce-verifier", "expected-nonce")
	if err != nil {
		t.Fatalf("Authenticate() error = %v", err)
	}
	if subject != "google-subject-123" {
		t.Fatalf("Authenticate() subject = %q, want %q", subject, "google-subject-123")
	}

	for _, test := range []struct {
		name  string
		code  string
		nonce string
	}{
		{name: "nonce mismatch", code: "wrong-nonce", nonce: "expected-nonce"},
		{name: "unverified email", code: "unverified-email", nonce: "expected-nonce"},
		{name: "wrong issuer", code: "wrong-issuer", nonce: "expected-nonce"},
		{name: "wrong audience", code: "wrong-audience", nonce: "expected-nonce"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := authenticator.Authenticate(context.Background(), test.code, "valid-pkce-verifier", test.nonce); err == nil {
				t.Fatal("Authenticate() error = nil, want identity validation error")
			}
		})
	}
}

func TestNewGoogleOIDCAuthenticatorValidatesConfiguration(t *testing.T) {
	tests := []struct {
		name        string
		clientID    string
		secret      string
		redirectURL string
	}{
		{name: "missing client ID", secret: "secret", redirectURL: "http://localhost:8080/auth/google/callback"},
		{name: "missing client secret", clientID: "client", redirectURL: "http://localhost:8080/auth/google/callback"},
		{name: "wrong callback path", clientID: "client", secret: "secret", redirectURL: "http://localhost:8080/callback"},
		{name: "insecure remote callback", clientID: "client", secret: "secret", redirectURL: "http://example.com/auth/google/callback"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := NewGoogleOIDCAuthenticator(test.clientID, test.secret, test.redirectURL); err == nil {
				t.Fatal("NewGoogleOIDCAuthenticator() error = nil, want configuration error")
			}
		})
	}
}
