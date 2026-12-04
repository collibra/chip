package testutil

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// RecordedRequest is one request a RecordingServer received.
type RecordedRequest struct {
	Method string
	Path   string
	Query  string
	Body   string
}

// RecordingServer is a fake HTTP backend that answers each route with a canned
// raw response body and records every request, so tests can assert both what a
// tool returned and which writes it sent.
type RecordingServer struct {
	Client *http.Client

	mux      *http.ServeMux
	mu       sync.Mutex
	requests []RecordedRequest
}

// NewRecordingServer starts a fake backend closed with the test.
func NewRecordingServer(t *testing.T) *RecordingServer {
	t.Helper()
	s := &RecordingServer{mux: http.NewServeMux()}
	srv := httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(srv.Close)
	s.Client = NewClient(srv)
	return s
}

// Respond answers pattern (an http.ServeMux pattern such as
// "GET /rest/dq/1.0/ruleTemplates/{name}") with status and the raw body.
func (s *RecordingServer) Respond(pattern string, status int, body string) {
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	})
}

// Handle answers pattern with a custom handler, for responses that depend on
// the request.
func (s *RecordingServer) Handle(pattern string, handler http.HandlerFunc) {
	s.mux.HandleFunc(pattern, handler)
}

// Requests returns the requests received with the given method and path.
func (s *RecordingServer) Requests(method, path string) []RecordedRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	var matched []RecordedRequest
	for _, r := range s.requests {
		if r.Method == method && r.Path == path {
			matched = append(matched, r)
		}
	}
	return matched
}

// Writes returns every non-GET request received.
func (s *RecordingServer) Writes() []RecordedRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	var writes []RecordedRequest
	for _, r := range s.requests {
		if r.Method != http.MethodGet {
			writes = append(writes, r)
		}
	}
	return writes
}

// JSONBody decodes a recorded request body into a generic map.
func JSONBody(t *testing.T, r RecordedRequest) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(r.Body), &body); err != nil {
		t.Fatalf("request body %q is not a JSON object: %v", r.Body, err)
	}
	return body
}

func (s *RecordingServer) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.requests = append(s.requests, RecordedRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(body)})
	s.mu.Unlock()
	r.Body = io.NopCloser(bytes.NewReader(body))
	s.mux.ServeHTTP(w, r)
}
