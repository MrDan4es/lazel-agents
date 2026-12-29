package agent

import (
	"context"
	"encoding/json"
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
