package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const (
	googleIssuer   = "https://accounts.google.com"
	googleAuthURL  = "https://accounts.google.com/o/oauth2/v2/auth"
	googleTokenURL = "https://oauth2.googleapis.com/token"
	googleJWKSURL  = "https://www.googleapis.com/oauth2/v3/certs"
)

type GoogleAuthenticator interface {
	AuthorizationURL(state, nonce, verifier string) (string, error)
	Authenticate(context.Context, string, string, string) (string, error)
}

type GoogleOIDCAuthenticator struct {
	oauth      oauth2.Config
	verifier   *oidc.IDTokenVerifier
	httpClient *http.Client
}

func NewGoogleOIDCAuthenticator(clientID, clientSecret, redirectURL string) (*GoogleOIDCAuthenticator, error) {
	return newGoogleOIDCAuthenticator(
		clientID,
		clientSecret,
		redirectURL,
		googleIssuer,
		googleAuthURL,
		googleTokenURL,
		googleJWKSURL,
		&http.Client{Timeout: 10 * time.Second},
	)
}

func newGoogleOIDCAuthenticator(
	clientID, clientSecret, redirectURL, issuer, authURL, tokenURL, jwksURL string,
	httpClient *http.Client,
) (*GoogleOIDCAuthenticator, error) {
	parsedRedirect, err := url.Parse(redirectURL)
	if err != nil || parsedRedirect.Host == "" || !parsedRedirect.IsAbs() ||
		(parsedRedirect.Scheme != "https" && parsedRedirect.Scheme != "http") ||
		parsedRedirect.User != nil || parsedRedirect.Path != "/auth/google/callback" ||
		parsedRedirect.RawQuery != "" || parsedRedirect.Fragment != "" {
		return nil, errors.New("GOOGLE_REDIRECT_URL must be an absolute HTTP or HTTPS callback URL ending in /auth/google/callback")
	}
	if parsedRedirect.Scheme == "http" && !isLoopbackHost(parsedRedirect.Hostname()) {
		return nil, errors.New("GOOGLE_REDIRECT_URL must use HTTPS except for localhost development")
	}
	if clientID == "" {
		return nil, errors.New("GOOGLE_CLIENT_ID must not be empty")
	}
	if clientSecret == "" {
		return nil, errors.New("GOOGLE_CLIENT_SECRET must not be empty")
	}
	if httpClient == nil {
		return nil, errors.New("Google OAuth HTTP client must not be nil")
	}

	keySet := oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), httpClient), jwksURL)
	return &GoogleOIDCAuthenticator{
		oauth: oauth2.Config{
			ClientID:     clientID,
			ClientSecret: clientSecret,
			RedirectURL:  redirectURL,
			Scopes:       []string{oidc.ScopeOpenID, "email"},
			Endpoint: oauth2.Endpoint{
				AuthURL:   authURL,
				TokenURL:  tokenURL,
				AuthStyle: oauth2.AuthStyleInParams,
			},
		},
		verifier:   oidc.NewVerifier(issuer, keySet, &oidc.Config{ClientID: clientID}),
		httpClient: httpClient,
	}, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (g *GoogleOIDCAuthenticator) AuthorizationURL(state, nonce, verifier string) (string, error) {
	if state == "" || nonce == "" || verifier == "" {
		return "", errors.New("OAuth state, nonce, and verifier are required")
	}
	return g.oauth.AuthCodeURL(
		state,
		oauth2.SetAuthURLParam("nonce", nonce),
		oauth2.S256ChallengeOption(verifier),
	), nil
}

func (g *GoogleOIDCAuthenticator) Authenticate(ctx context.Context, code, verifier, nonce string) (string, error) {
	if code == "" || verifier == "" || nonce == "" {
		return "", errors.New("OAuth code, verifier, and nonce are required")
	}
	ctx = oidc.ClientContext(ctx, g.httpClient)
	token, err := g.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return "", fmt.Errorf("exchange Google authorization code: %w", err)
	}

	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		return "", errors.New("Google token response did not contain an ID token")
	}
	idToken, err := g.verifier.Verify(ctx, rawIDToken)
	if err != nil {
		return "", fmt.Errorf("verify Google ID token: %w", err)
	}
	if len(idToken.Nonce) != len(nonce) ||
		subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(nonce)) != 1 {
		return "", errors.New("Google ID token nonce does not match")
	}

	var claims struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return "", fmt.Errorf("decode Google ID token claims: %w", err)
	}
	if idToken.Subject == "" || claims.Email == "" || !claims.EmailVerified {
		return "", errors.New("Google account must have a verified email address")
	}
	return idToken.Subject, nil
}
