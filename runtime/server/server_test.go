package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mrdan4es/lazel-agents/runtime/agentapi"
	"github.com/mrdan4es/lazel-agents/runtime/auth"
	"github.com/mrdan4es/lazel-agents/runtime/config"
	"github.com/mrdan4es/lazel-agents/runtime/lazelplugin"
)

type fakeRunner struct {
	output    string
	sessionID string
	artifacts map[string]any
	err       error
	deltas    []string
	lastReq   agentapi.Request
}

func (f *fakeRunner) Run(_ context.Context, req agentapi.Request) (agentapi.Result, error) {
	f.lastReq = req
	if f.err != nil {
		return agentapi.Result{SessionID: req.SessionID}, f.err
	}
	sessionID := req.SessionID
	if sessionID == "" {
		sessionID = "s_auto"
	}
	return agentapi.Result{Output: f.output, SessionID: sessionID, Artifacts: f.artifacts}, nil
}

func (f *fakeRunner) RunStream(_ context.Context, req agentapi.Request, onDelta func(string)) (agentapi.Result, error) {
	f.lastReq = req
	if f.err != nil {
		return agentapi.Result{SessionID: req.SessionID}, f.err
	}
	sessionID := req.SessionID
	if sessionID == "" {
		sessionID = "s_auto"
	}
	for _, d := range f.deltas {
		onDelta(d)
	}
	return agentapi.Result{Output: f.output, SessionID: sessionID, Artifacts: f.artifacts}, nil
}

func testConfig() *config.AgentConfig {
	cfg, err := config.Load([]byte(`
http:
  listen_addr: ":0"
  max_body_bytes: 1024
limits:
  request_timeout: 5s
`), "")
	if err != nil {
		panic(err)
	}
	return cfg
}

func authTestConfig() *config.AgentConfig {
	cfg, err := config.Load([]byte(`
http:
  listen_addr: ":0"
  max_body_bytes: 1024
limits:
  request_timeout: 5s
auth:
  enabled: true
  mode: bearer
  tokens: ["secret-token"]
`), "")
	if err != nil {
		panic(err)
	}
	return cfg
}

func TestBearerAuthRequired(t *testing.T) {
	h := NewHandler(authTestConfig(), &fakeRunner{output: "hello"}, Metadata{})

	// Public endpoints stay open.
	for _, path := range []string{"/healthz", "/readyz"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want 200", path, rec.Code)
		}
	}

	// Protected endpoints require a token.
	for _, tc := range []struct {
		name   string
		header string
	}{
		{name: "missing"},
		{name: "wrong", header: "Bearer nope"},
		{name: "wrong scheme", header: "Basic abc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/v1/run", strings.NewReader(`{"input":"hi"}`))
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
			if got := rec.Header().Get("WWW-Authenticate"); got != "Bearer" {
				t.Fatalf("WWW-Authenticate = %q, want Bearer", got)
			}
		})
	}

	// Metadata is protected too.
	req := httptest.NewRequest(http.MethodGet, "/metadata", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("metadata without token = %d, want 401", rec.Code)
	}

	// Valid token succeeds.
	req = httptest.NewRequest(http.MethodPost, "/v1/run", strings.NewReader(`{"input":"hi"}`))
	req.Header.Set("Authorization", "Bearer secret-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

func TestAuthAllowsPublicPathOverrideAndStream(t *testing.T) {
	cfg := authTestConfig()
	cfg.Auth.PublicPaths = append(cfg.Auth.PublicPaths, "/metadata")
	h := NewHandler(cfg, &fakeRunner{deltas: []string{"a"}}, Metadata{Name: "agent"})

	req := httptest.NewRequest(http.MethodGet, "/metadata", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("metadata public = %d", rec.Code)
	}

	// Stream without token rejected before SSE starts.
	req = httptest.NewRequest(http.MethodPost, "/v1/stream", strings.NewReader(`{"input":"hi"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("stream without token = %d, want 401", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "event:") {
		t.Fatalf("stream must not emit SSE events without auth: %s", rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/v1/stream", strings.NewReader(`{"input":"hi"}`))
	req.Header.Set("Authorization", "Bearer secret-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "event: done") {
		t.Fatalf("stream with token = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestCustomAuthenticator(t *testing.T) {
	custom := auth.AuthenticatorFunc(func(r *http.Request) (auth.Principal, error) {
		if r.Header.Get("X-Test-Auth") != "yes" {
			return auth.Principal{}, auth.ErrForbidden
		}
		return auth.Principal{Subject: "custom-user", Source: "custom"}, nil
	})
	cfg := authTestConfig()
	cfg.Auth.PublicPaths = nil
	h := NewHandler(cfg, &fakeRunner{output: "ok"}, Metadata{}, Options{Authenticator: custom})

	// Authenticator is used even though Bearer tokens are configured.
	req := httptest.NewRequest(http.MethodPost, "/v1/run", strings.NewReader(`{"input":"hi"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}

	// Health is protected when public_paths is empty.
	req = httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("healthz status = %d, want 403", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/v1/run", strings.NewReader(`{"input":"hi"}`))
	req.Header.Set("X-Test-Auth", "yes")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

func TestAuthFailClosedWithoutTokens(t *testing.T) {
	cfg := authTestConfig()
	cfg.Auth.Tokens = nil
	h := NewHandler(cfg, &fakeRunner{output: "ok"}, Metadata{})

	req := httptest.NewRequest(http.MethodPost, "/v1/run", strings.NewReader(`{"input":"hi"}`))
	req.Header.Set("Authorization", "Bearer anything")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestAuthDisabledByDefault(t *testing.T) {
	h := NewHandler(testConfig(), &fakeRunner{output: "ok"}, Metadata{})
	req := httptest.NewRequest(http.MethodPost, "/v1/run", strings.NewReader(`{"input":"hi"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

func TestHealthAndMetadata(t *testing.T) {
	h := NewHandler(testConfig(), &fakeRunner{}, Metadata{SchemaVersion: "v1", Name: "agent", Model: "openai/x"})

	for _, path := range []string{"/healthz", "/readyz"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d", path, rec.Code)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/metadata", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("metadata status = %d", rec.Code)
	}
	var meta Metadata
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatalf("decode metadata: %v", err)
	}
	if meta.Name != "agent" || meta.SchemaVersion != "v1" {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
}

func TestRun(t *testing.T) {
	h := NewHandler(testConfig(), &fakeRunner{output: "hello"}, Metadata{})

	req := httptest.NewRequest(http.MethodPost, "/v1/run", strings.NewReader(`{"input":"hi"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var resp RunResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Output != "hello" || resp.SessionID != "s_auto" {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

func TestRunValidation(t *testing.T) {
	h := NewHandler(testConfig(), &fakeRunner{}, Metadata{})
	req := httptest.NewRequest(http.MethodPost, "/v1/run", strings.NewReader(`{"input":"   "}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty input status = %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/v1/run", strings.NewReader(`{bad json`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad json status = %d", rec.Code)
	}

	h = NewHandler(testConfig(), &fakeRunner{err: errors.New("boom")}, Metadata{})
	req = httptest.NewRequest(http.MethodPost, "/v1/run", strings.NewReader(`{"input":"hi"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("runner error status = %d", rec.Code)
	}
}

func TestStreamSSE(t *testing.T) {
	h := NewHandler(testConfig(), &fakeRunner{deltas: []string{"hel", "lo"}}, Metadata{})

	req := httptest.NewRequest(http.MethodPost, "/v1/stream", strings.NewReader(`{"input":"hi"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type = %q", ct)
	}
	if rec.Header().Get("X-Accel-Buffering") != "no" {
		t.Fatal("missing X-Accel-Buffering: no")
	}
	body := rec.Body.String()
	if !strings.Contains(body, "event: delta\ndata: {\"delta\":\"hel\"") {
		t.Fatalf("missing first delta: %s", body)
	}
	if !strings.Contains(body, "event: delta\ndata: {\"delta\":\"lo\"") {
		t.Fatalf("missing second delta: %s", body)
	}
	if !strings.Contains(body, "event: done\ndata: {\"session_id\":\"s_auto\"}") {
		t.Fatalf("missing done: %s", body)
	}
}

func TestStreamSSEError(t *testing.T) {
	h := NewHandler(testConfig(), &fakeRunner{err: errors.New("boom")}, Metadata{})
	req := httptest.NewRequest(http.MethodPost, "/v1/stream", strings.NewReader(`{"input":"hi"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body := rec.Body.String()
	if !strings.Contains(body, "event: error") || !strings.Contains(body, "boom") {
		t.Fatalf("missing error event: %s", body)
	}
}

func TestRunMetadataPrincipalAndArtifacts(t *testing.T) {
	fr := &fakeRunner{
		output:    "ok",
		artifacts: map[string]any{"proposals": []any{map[string]any{"id": "p1"}}},
	}
	h := NewHandler(testConfig(), fr, Metadata{})

	req := httptest.NewRequest(http.MethodPost, "/v1/run", strings.NewReader(
		`{"input":"hi","session_id":"s1","metadata":{"chat_id":"42","message_id":"7"}}`,
	))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	if fr.lastReq.Metadata["chat_id"] != "42" || fr.lastReq.Metadata["message_id"] != "7" {
		t.Fatalf("metadata not forwarded: %+v", fr.lastReq.Metadata)
	}
	if !fr.lastReq.Principal.Anonymous || fr.lastReq.Principal.Source != auth.Anonymous {
		t.Fatalf("principal = %+v", fr.lastReq.Principal)
	}
	var resp RunResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Artifacts) == 0 {
		t.Fatalf("artifacts missing: %s", rec.Body.String())
	}
}

func TestStreamDoneIncludesArtifacts(t *testing.T) {
	fr := &fakeRunner{
		deltas:    []string{"hi"},
		artifacts: map[string]any{"proposals": []any{"p1"}},
	}
	h := NewHandler(testConfig(), fr, Metadata{})
	req := httptest.NewRequest(http.MethodPost, "/v1/stream", strings.NewReader(`{"input":"hi"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body := rec.Body.String()
	if !strings.Contains(body, `"artifacts"`) {
		t.Fatalf("done event missing artifacts: %s", body)
	}
}

func TestPluginRoutesAuthAndPublic(t *testing.T) {
	cfg := authTestConfig()
	cfg.Auth.PublicPaths = []string{"/healthz", "/readyz"}
	var seenPrincipal auth.Principal
	var seenRunReq agentapi.Request
	fr := &fakeRunner{output: "ok"}
	routes := []lazelplugin.Route{
		{
			Method:  http.MethodGet,
			Pattern: "/plugin/public",
			Public:  true,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seenPrincipal, _ = auth.PrincipalFromContext(r.Context())
				writeJSON(w, http.StatusOK, map[string]string{"ok": "public"})
			}),
		},
		{
			Method:  http.MethodGet,
			Pattern: "/plugin/private/{id}",
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seenPrincipal, _ = auth.PrincipalFromContext(r.Context())
				writeJSON(w, http.StatusOK, map[string]string{"id": r.PathValue("id")})
			}),
		},
	}
	h := NewHandler(cfg, fr, Metadata{}, Options{Routes: routes})

	// Public plugin route bypasses auth and gets an anonymous principal.
	req := httptest.NewRequest(http.MethodGet, "/plugin/public", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !seenPrincipal.Anonymous {
		t.Fatalf("public route: status=%d principal=%+v body=%s", rec.Code, seenPrincipal, rec.Body.String())
	}

	// Protected plugin route requires auth.
	req = httptest.NewRequest(http.MethodGet, "/plugin/private/abc", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("protected route without auth: status=%d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/plugin/private/abc", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || seenPrincipal.Subject != "bearer" {
		t.Fatalf("protected route with auth: status=%d principal=%+v body=%s", rec.Code, seenPrincipal, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"id":"abc"`) {
		t.Fatalf("path value missing: %s", rec.Body.String())
	}

	// Runner still receives the authenticated principal via metadata API.
	req = httptest.NewRequest(http.MethodPost, "/v1/run", strings.NewReader(`{"input":"hi"}`))
	req.Header.Set("Authorization", "Bearer secret-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("run status=%d body=%s", rec.Code, rec.Body.String())
	}
	seenRunReq = fr.lastReq
	if seenRunReq.Principal.Subject != "bearer" || seenRunReq.Principal.Anonymous {
		t.Fatalf("run principal = %+v", seenRunReq.Principal)
	}
}
