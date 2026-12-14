package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

const goodToken = "0123456789abcdef0123456789abcdef"

func TestRequireBearer(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	handler := requireBearer("secret", next)

	tests := []struct {
		name   string
		header string
		want   int
	}{
		{"no header", "", http.StatusUnauthorized},
		{"wrong token", "Bearer nope", http.StatusUnauthorized},
		{"basic scheme", "Basic secret", http.StatusUnauthorized},
		{"bare token", "secret", http.StatusUnauthorized},
		{"correct token", "Bearer secret", http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", nil)
			if tt.header != "" {
				req.Header.Set("Authorization", tt.header)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

func TestNewBearerTokenIsUnique(t *testing.T) {
	a, err := newBearerToken()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := newBearerToken()
	if len(a) != 64 || a == b {
		t.Fatalf("token %q (len %d) should be 64 hex chars and differ from %q", a, len(a), b)
	}
}

func TestWarnsServerWideCredentialsOverHttp(t *testing.T) {
	cfg := func(mode, user, pass string, h HttpConfig) *Config {
		return &Config{
			Api: CollibraApiConfig{Username: user, Password: pass},
			Mcp: McpConfig{Mode: mode, Http: h},
		}
	}
	tests := []struct {
		name string
		c    *Config
		want bool
	}{
		{"http with credentials", cfg("http", "u", "p", HttpConfig{}), true},
		{"sse with credentials", cfg("http-sse", "u", "p", HttpConfig{}), true},
		{"streamable with credentials", cfg("http-streamable", "u", "p", HttpConfig{}), true},
		{"stdio with credentials", cfg("stdio", "u", "p", HttpConfig{}), false},
		{"http without credentials", cfg("http", "", "", HttpConfig{}), false},
		{"http with credentials and generated token", cfg("http", "u", "p", HttpConfig{GenerateAuthToken: true}), false},
		{"http with credentials and given token", cfg("http", "u", "p", HttpConfig{AuthToken: goodToken}), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := warnsServerWideCredentialsOverHttp(tt.c); got != tt.want {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTokenConfigError(t *testing.T) {
	const good = goodToken
	cfg := func(mode, user, pass string, h HttpConfig) *Config {
		return &Config{
			Api: CollibraApiConfig{Username: user, Password: pass},
			Mcp: McpConfig{Mode: mode, Http: h},
		}
	}
	tests := []struct {
		name    string
		c       *Config
		wantErr bool
	}{
		{"neither set, per-request credentials", cfg("http", "", "", HttpConfig{}), false},
		{"generate, server-wide credentials", cfg("http", "u", "p", HttpConfig{GenerateAuthToken: true}), false},
		{"given token, server-wide credentials", cfg("http", "u", "p", HttpConfig{AuthToken: good}), false},
		{"generate, per-request credentials", cfg("http", "", "", HttpConfig{GenerateAuthToken: true}), true},
		{"given token, per-request credentials", cfg("http", "", "", HttpConfig{AuthToken: good}), true},
		{"generate, only a username", cfg("http", "u", "", HttpConfig{GenerateAuthToken: true}), true},
		{"generate, stdio", cfg("stdio", "u", "p", HttpConfig{GenerateAuthToken: true}), true},
		{"given token, stdio", cfg("stdio", "u", "p", HttpConfig{AuthToken: good}), true},
		{"both set", cfg("http", "u", "p", HttpConfig{GenerateAuthToken: true, AuthToken: good}), true},
		{"given token one short of minimum", cfg("http", "u", "p", HttpConfig{AuthToken: goodToken[:minTokenLength-1]}), true},
		{"given token at minimum", cfg("http", "u", "p", HttpConfig{AuthToken: goodToken[:minTokenLength]}), false},
		{"given token far too short", cfg("http", "u", "p", HttpConfig{AuthToken: "short"}), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tokenConfigError(tt.c) != ""; got != tt.wantErr {
				t.Fatalf("error = %q, wantErr %v", tokenConfigError(tt.c), tt.wantErr)
			}
		})
	}
}

func TestResolveBearerToken(t *testing.T) {
	given, generated, err := resolveBearerToken(HttpConfig{AuthToken: goodToken})
	if err != nil || generated || given != goodToken {
		t.Fatalf("given token: got %q generated=%v err=%v", given, generated, err)
	}
	made, generated, err := resolveBearerToken(HttpConfig{GenerateAuthToken: true})
	if err != nil || !generated || len(made) != 64 {
		t.Fatalf("generated token: got %q generated=%v err=%v", made, generated, err)
	}
}
