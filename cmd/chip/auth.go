package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
)

func newBearerToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func requireBearer(token string, next http.Handler) http.Handler {
	want := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(got), want) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

const ignoredAuthorizationWarning = "Authorization header ignored: server-wide credentials are configured, so every call runs as the configured account."

const minTokenLength = 32

func authRequired(h HttpConfig) bool {
	return h.GenerateAuthToken || h.AuthToken != ""
}

func resolveBearerToken(h HttpConfig) (token string, generated bool, err error) {
	if h.AuthToken != "" {
		return h.AuthToken, false, nil
	}
	token, err = newBearerToken()
	return token, true, err
}

func tokenConfigError(c *Config) string {
	h := c.Mcp.Http
	switch {
	case !authRequired(h):
		return ""
	case h.GenerateAuthToken && h.AuthToken != "":
		return "set either generate-http-auth-token or http-auth-token, not both"
	case !isHttpMode(c.Mcp.Mode):
		return "generate-http-auth-token and http-auth-token require an HTTP mode"
	case h.AuthToken != "" && len(h.AuthToken) < minTokenLength:
		return fmt.Sprintf("http-auth-token must be at least %d characters (for example: openssl rand -hex 16)", minTokenLength)
	case c.Api.Username == "" || c.Api.Password == "":
		return "generate-http-auth-token and http-auth-token are only supported with server-wide credentials (api.username and api.password): without them the Authorization header carries the caller's Collibra credential"
	}
	return ""
}

func isHttpMode(mode string) bool {
	return strings.HasPrefix(mode, "http")
}

func warnsServerWideCredentialsOverHttp(c *Config) bool {
	return isHttpMode(c.Mcp.Mode) &&
		c.Api.Username != "" && c.Api.Password != "" &&
		!authRequired(c.Mcp.Http)
}
