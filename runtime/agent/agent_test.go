package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/adk/v2/session"
	toolpkg "google.golang.org/adk/v2/tool"

	"github.com/mrdan4es/lazel-agents/runtime/agentapi"
	"github.com/mrdan4es/lazel-agents/runtime/auth"
	"github.com/mrdan4es/lazel-agents/runtime/config"
	"github.com/mrdan4es/lazel-agents/runtime/lazeltool"
	"github.com/mrdan4es/lazel-agents/runtime/zlog"
)

type probeOut struct {
	Value string `json:"value"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type chatRequest struct {
	Messages []chatMessage `json:"messages"`
}

func TestRunContextReachesToolAndArtifactsReturn(t *testing.T) {
	var sawToolCall bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req chatRequest
		_ = json.Unmarshal(body, &req)
		hasToolResult := false
		for _, m := range req.Messages {
			if m.Role == "tool" {
				hasToolResult = true
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if !hasToolResult {
			sawToolCall = true
			_, _ = w.Write([]byte(`{
				"id":"chatcmpl-test",
				"object":"chat.completion",
				"created":0,
				"model":"mock",
				"choices":[{
					"index":0,
					"message":{
						"role":"assistant",
						"content":null,
						"tool_calls":[{
							"id":"call_1",
							"type":"function",
							"function":{"name":"probe","arguments":"{}"}
						}]
					},
					"finish_reason":"tool_calls"
				}],
				"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}
			}`))
			return
		}
		var toolContent string
		for _, m := range req.Messages {
			if m.Role == "tool" {
				if s, ok := m.Content.(string); ok {
					toolContent = s
				}
			}
		}
		msg, _ := json.Marshal(map[string]any{
			"role":    "assistant",
			"content": "done: " + toolContent,
		})
		_, _ = w.Write([]byte(`{"id":"chatcmpl-test","object":"chat.completion","created":0,"model":"mock","choices":[{"index":0,"message":` + string(msg) + `,"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer srv.Close()

	tl, err := lazeltool.Func("probe", "probe run context", func(ctx context.Context, _ struct{}) (probeOut, error) {
		rc, ok := lazeltool.RequestFromContext(ctx)
		if !ok {
			return probeOut{}, context.Canceled
		}
		value := rc.Principal.Subject + ":" + rc.Metadata["chat_id"]
		if err := lazeltool.SetArtifact(ctx, "probe", map[string]string{
			"subject": rc.Principal.Subject,
			"chat_id": rc.Metadata["chat_id"],
		}); err != nil {
			return probeOut{}, err
		}
		return probeOut{Value: value}, nil
	})
	if err != nil {
		t.Fatalf("Func: %v", err)
	}

	svc, err := New(
		context.Background(),
		"test_agent",
		"test",
		"system",
		"openai/mock",
		config.ModelConfig{BaseURL: srv.URL + "/v1", APIKey: "test"},
		config.LimitsConfig{MaxModelCalls: 4},
		[]toolpkg.Tool{tl.ADK()},
		session.InMemoryService(),
		zlog.Nop(),
	)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	res, err := svc.Run(context.Background(), agentapi.Request{
		Input:     "hello",
		SessionID: "s_1",
		Principal: auth.Principal{Subject: "alice", Source: "test"},
		Metadata:  map[string]string{"chat_id": "42"},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !sawToolCall {
		t.Fatal("model was not called with tool declarations / tool call flow")
	}
	if !strings.Contains(res.Output, "alice:42") {
		t.Fatalf("tool did not receive run context; output = %q", res.Output)
	}
	artifact, ok := res.Artifacts["probe"].(map[string]string)
	if !ok || artifact["subject"] != "alice" || artifact["chat_id"] != "42" {
		t.Fatalf("artifact = %#v", res.Artifacts)
	}
}

func TestStreamEventsAndSessionHistory(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req chatRequest
		_ = json.Unmarshal(body, &req)
		hasToolResult := false
		var toolContent string
		for _, m := range req.Messages {
			if m.Role == "tool" {
				hasToolResult = true
				if s, ok := m.Content.(string); ok {
					toolContent = s
				}
			}
		}

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		send := func(data string) {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
			if flusher != nil {
				flusher.Flush()
			}
		}
		base := `"id":"chatcmpl-test","object":"chat.completion.chunk","created":0,"model":"mock"`

		if !hasToolResult {
			send(`{` + base + `,"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"probe","arguments":"{}"}}]},"finish_reason":null}]}`)
			send(`{` + base + `,"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`)
		} else {
			text := "done: " + toolContent
			for i := 0; i < len(text); i += 4 {
				end := i + 4
				if end > len(text) {
					end = len(text)
				}
				part, _ := json.Marshal(text[i:end])
				send(`{` + base + `,"choices":[{"index":0,"delta":{"content":` + string(part) + `},"finish_reason":null}]}`)
			}
			send(`{` + base + `,"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`)
		}
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer srv.Close()

	tl, err := lazeltool.Func("probe", "probe run context", func(context.Context, struct{}) (probeOut, error) {
		return probeOut{Value: "42"}, nil
	})
	if err != nil {
		t.Fatalf("Func: %v", err)
	}
	svc, err := New(
		context.Background(),
		"test_agent",
		"test",
		"system",
		"openai/mock",
		config.ModelConfig{BaseURL: srv.URL + "/v1", APIKey: "test"},
		config.LimitsConfig{MaxModelCalls: 4},
		[]toolpkg.Tool{tl.ADK()},
		session.InMemoryService(),
		zlog.Nop(),
	)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	var events []agentapi.StreamEvent
	res, err := svc.RunStreamEvents(context.Background(), agentapi.Request{
		Input:     "hello",
		SessionID: "s_hist",
	}, func(ev agentapi.StreamEvent) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatalf("RunStreamEvents: %v", err)
	}
	if res.SessionID != "s_hist" || !strings.Contains(res.Output, "done:") {
		t.Fatalf("result = %+v", res)
	}

	var sawCall, sawResult bool
	var streamed strings.Builder
	for _, ev := range events {
		switch ev.Type {
		case agentapi.StreamDelta:
			streamed.WriteString(ev.Delta)
		case agentapi.StreamToolCall:
			if ev.ToolCall == nil || ev.ToolCall.Name != "probe" || ev.ToolCall.ID != "call_1" {
				t.Fatalf("tool_call event = %+v", ev.ToolCall)
			}
			if _, ok := ev.ToolCall.Args["unexpected"]; ok {
				t.Fatalf("unexpected args: %+v", ev.ToolCall.Args)
			}
			sawCall = true
		case agentapi.StreamToolResult:
			if ev.ToolResult == nil || ev.ToolResult.Name != "probe" || ev.ToolResult.ID != "call_1" {
				t.Fatalf("tool_result event = %+v", ev.ToolResult)
			}
			raw, _ := json.Marshal(ev.ToolResult.Result)
			if !strings.Contains(string(raw), "42") {
				t.Fatalf("tool result missing value: %s", raw)
			}
			sawResult = true
		}
	}
	if !sawCall || !sawResult {
		t.Fatalf("events missing tool call/result: %+v", events)
	}
	if !strings.Contains(streamed.String(), "done:") {
		t.Fatalf("streamed text = %q", streamed.String())
	}

	detail, err := svc.GetSession(context.Background(), "s_hist")
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if detail.Title != "hello" {
		t.Fatalf("derived title = %q", detail.Title)
	}
	if len(detail.Messages) < 2 {
		t.Fatalf("messages = %+v", detail.Messages)
	}
	if detail.Messages[0].Role != "user" || detail.Messages[0].Parts[0].Text != "hello" {
		t.Fatalf("user message = %+v", detail.Messages[0])
	}
	var assistant *agentapi.SessionMessage
	for i := range detail.Messages {
		if detail.Messages[i].Role == "assistant" {
			assistant = &detail.Messages[i]
		}
	}
	if assistant == nil {
		t.Fatalf("assistant message missing: %+v", detail.Messages)
	}
	var toolPart *agentapi.SessionPart
	var textFound bool
	for i := range assistant.Parts {
		part := &assistant.Parts[i]
		if part.Type == "tool-call" {
			toolPart = part
		}
		if part.Type == "text" && strings.Contains(part.Text, "done:") {
			textFound = true
		}
	}
	if toolPart == nil || toolPart.ToolName != "probe" || toolPart.Result == nil {
		t.Fatalf("assistant tool part = %+v", assistant.Parts)
	}
	rawResult, _ := json.Marshal(toolPart.Result)
	if !strings.Contains(string(rawResult), "42") {
		t.Fatalf("stored tool result = %s", rawResult)
	}
	if !textFound {
		t.Fatalf("assistant text part missing: %+v", assistant.Parts)
	}

	title := "Renamed"
	archived := true
	if err := svc.UpdateSessionMeta(context.Background(), "s_hist", agentapi.SessionMetaPatch{
		Title:    &title,
		Archived: &archived,
	}); err != nil {
		t.Fatalf("UpdateSessionMeta: %v", err)
	}
	detail, err = svc.GetSession(context.Background(), "s_hist")
	if err != nil {
		t.Fatalf("GetSession after update: %v", err)
	}
	if detail.Title != "Renamed" || detail.Status != "archived" {
		t.Fatalf("updated detail = title %q status %q", detail.Title, detail.Status)
	}

	created, err := svc.CreateSession(context.Background(), "")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if created.ID == "" {
		t.Fatal("created session has empty ID")
	}
	sessions, err := svc.ListSessions(context.Background())
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	foundHist, foundNew := false, false
	for _, s := range sessions {
		if s.ID == "s_hist" && s.Title == "Renamed" && s.Status == "archived" {
			foundHist = true
		}
		if s.ID == created.ID {
			foundNew = true
		}
	}
	if !foundHist || !foundNew {
		t.Fatalf("sessions = %+v", sessions)
	}

	if err := svc.DeleteSession(context.Background(), created.ID); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if _, err := svc.GetSession(context.Background(), created.ID); !errors.Is(err, agentapi.ErrSessionNotFound) {
		t.Fatalf("deleted session err = %v", err)
	}
}
