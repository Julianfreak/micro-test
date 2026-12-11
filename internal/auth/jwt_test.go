package auth

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const testSecret = "0123456789abcdef0123456789abcdef"

func TestNewManagerRequiresCredentialsAndSigningKey(t *testing.T) {
	tests := []struct {
		name     string
		username string
		password string
		secret   string
	}{
		{name: "missing username", password: "password", secret: testSecret},
		{name: "missing password", username: "user", secret: testSecret},
		{name: "short signing key", username: "user", password: "password", secret: "too-short"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := NewManager(test.username, test.password, test.secret); err == nil {
				t.Fatal("NewManager() error = nil, want configuration error")
			}
		})
	}
}

func TestIssueAndValidateToken(t *testing.T) {
	manager, err := NewManager("operator", "strong-password", testSecret)
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	token, err := manager.IssueToken("operator", "strong-password")
	if err != nil {
		t.Fatalf("IssueToken() error = %v", err)
	}
	if err := manager.ValidateToken(token); err != nil {
		t.Fatalf("ValidateToken() error = %v", err)
	}
	sessionToken, err := manager.IssueSessionToken("google-subject")
	if err != nil {
		t.Fatalf("IssueSessionToken() error = %v", err)
	}
	if err := manager.ValidateToken(sessionToken); err != nil {
		t.Fatalf("ValidateToken(session) error = %v", err)
	}
	credentialSession, err := manager.IssueCredentialSessionToken("operator", "strong-password")
	if err != nil {
		t.Fatalf("IssueCredentialSessionToken() error = %v", err)
	}
	if err := manager.ValidateToken(credentialSession); err != nil {
		t.Fatalf("ValidateToken(credential session) error = %v", err)
	}
	if _, err := manager.IssueCredentialSessionToken("operator", "wrong-password"); err != ErrInvalidCredentials {
		t.Fatalf("IssueCredentialSessionToken() error = %v, want ErrInvalidCredentials", err)
	}
	if _, err := manager.IssueSessionToken(""); err == nil {
		t.Fatal("IssueSessionToken() error = nil, want empty-subject error")
	}
	if _, err := manager.IssueToken("operator", "wrong-password"); err != ErrInvalidCredentials {
		t.Fatalf("IssueToken() error = %v, want ErrInvalidCredentials", err)
	}
}

func TestValidateTokenRejectsExpiredAndWrongSubject(t *testing.T) {
	manager, err := NewManager("operator", "strong-password", testSecret)
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}

	tests := []struct {
		name   string
		claims tokenClaims
	}{
		{
			name: "expired",
			claims: tokenClaims{
				TokenType: apiTokenType,
				RegisteredClaims: jwt.RegisteredClaims{
					Issuer:    tokenIssuer,
					Subject:   "operator",
					IssuedAt:  jwt.NewNumericDate(time.Now().Add(-2 * TokenLifetime)),
					ExpiresAt: jwt.NewNumericDate(time.Now().Add(-TokenLifetime)),
				},
			},
		},
		{
			name: "wrong subject",
			claims: tokenClaims{
				TokenType: apiTokenType,
				RegisteredClaims: jwt.RegisteredClaims{
					Issuer:    tokenIssuer,
					Subject:   "another-user",
					IssuedAt:  jwt.NewNumericDate(time.Now()),
					ExpiresAt: jwt.NewNumericDate(time.Now().Add(TokenLifetime)),
				},
			},
		},
		{
			name: "missing expiration",
			claims: tokenClaims{
				TokenType: apiTokenType,
				RegisteredClaims: jwt.RegisteredClaims{
					Issuer:   tokenIssuer,
					Subject:  "operator",
					IssuedAt: jwt.NewNumericDate(time.Now()),
				},
			},
		},
		{
			name: "wrong issuer",
			claims: tokenClaims{
				TokenType: apiTokenType,
				RegisteredClaims: jwt.RegisteredClaims{
					Issuer:    "another-service",
					Subject:   "operator",
					IssuedAt:  jwt.NewNumericDate(time.Now()),
					ExpiresAt: jwt.NewNumericDate(time.Now().Add(TokenLifetime)),
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, &test.claims).SignedString(manager.secret)
			if err != nil {
				t.Fatalf("SignedString() error = %v", err)
			}
			if err := manager.ValidateToken(signed); err == nil {
				t.Fatal("ValidateToken() error = nil, want validation error")
			}
		})
	}
}
