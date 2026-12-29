package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mrdan4es/lazel-agents/runtime/config"
)

type fakeRunner struct {
	output    string
	sessionID string
	err       error
	deltas    []string
}

func (f *fakeRunner) Run(_ context.Context, input, sessionID string) (string, string, error) {
	if f.err != nil {
		return "", sessionID, f.err
	}
	if sessionID == "" {
		sessionID = "s_auto"
	}
	return f.output, sessionID, nil
}

func (f *fakeRunner) RunStream(_ context.Context, input, sessionID string, onDelta func(string)) (string, error) {
	if f.err != nil {
		return sessionID, f.err
	}
	if sessionID == "" {
		sessionID = "s_auto"
	}
	for _, d := range f.deltas {
		onDelta(d)
	}
	return sessionID, nil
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
