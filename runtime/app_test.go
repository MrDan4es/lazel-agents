package runtime

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mrdan4es/lazel-agents/runtime/config"
	"github.com/mrdan4es/lazel-agents/runtime/lazeltool"
	"github.com/mrdan4es/lazel-agents/runtime/zlog"
)

func TestBuildToolsSkipsDisabled(t *testing.T) {
	t.Setenv("LAZEL_TOOLS_A_ENABLED", "false")

	defaults := []byte("tools:\n  a:\n    enabled: true\n  b:\n    enabled: true\n")
	cfg, err := config.Load(defaults, "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	opts := Options{
		Name: "test_agent",
		Tools: []ToolFactory{
			{Name: "a", Factory: func(lazeltool.Deps) ([]lazeltool.Tool, error) {
				t.Error("disabled tool factory must not be called")
				return nil, nil
			}},
			{Name: "b", Factory: func(lazeltool.Deps) ([]lazeltool.Tool, error) {
				return nil, nil
			}},
		},
	}

	tools, _, err := buildTools(opts, cfg, zlog.Nop())
	if err != nil {
		t.Fatalf("buildTools: %v", err)
	}
	if len(tools) != 0 {
		t.Fatalf("tools = %d", len(tools))
	}
}

func TestBuildToolsFactoryError(t *testing.T) {
	defaults := []byte("tools:\n  a:\n    enabled: true\n")
	cfg, err := config.Load(defaults, "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	opts := Options{
		Name: "test_agent",
		Tools: []ToolFactory{
			{Name: "a", Factory: func(lazeltool.Deps) ([]lazeltool.Tool, error) {
				return nil, errors.New("factory failed")
			}},
		},
	}
	if _, _, err := buildTools(opts, cfg, zlog.Nop()); err == nil {
		t.Fatal("expected factory error")
	}
}

func TestBuildToolsRegistersCleanup(t *testing.T) {
	defaults := []byte("tools:\n  a:\n    enabled: true\n")
	cfg, err := config.Load(defaults, "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	called := false
	opts := Options{
		Name: "test_agent",
		Tools: []ToolFactory{
			{
				Name: "a",
				Factory: func(lazeltool.Deps) ([]lazeltool.Tool, error) {
					return nil, nil
				},
				Cleanup: func(context.Context) error {
					called = true
					return nil
				},
			},
		},
	}
	_, closer, err := buildTools(opts, cfg, zlog.Nop())
	if err != nil {
		t.Fatalf("buildTools: %v", err)
	}
	if err := closer.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !called {
		t.Fatal("expected cleanup callback to be called on shutdown")
	}
}

func TestToolLimitsResolve(t *testing.T) {
	defaults := []byte(`
tools:
  defaults:
    timeout: 10s
    max_result_bytes: 65536
  search:
    enabled: true
    timeout: 3s
    max_result_bytes: 1024
limits:
  max_tool_calls: 5
`)
	cfg, err := config.Load(defaults, "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	tl, err := lazeltool.Func("search", "search docs", func(_ context.Context, _ struct{}) (struct{}, error) {
		return struct{}{}, nil
	})
	if err != nil {
		t.Fatalf("Func: %v", err)
	}
	lim := toolLimits(cfg, tl, nil)
	if lim.Timeout != 3*time.Second {
		t.Fatalf("timeout = %v, want 3s", lim.Timeout)
	}
	if lim.MaxResultBytes != 1024 {
		t.Fatalf("max_result_bytes = %d, want 1024", lim.MaxResultBytes)
	}
	if lim.MaxToolCalls != 5 {
		t.Fatalf("max_tool_calls = %d, want 5", lim.MaxToolCalls)
	}
}

func TestToolDepsLoadConfig(t *testing.T) {
	defaults := []byte("tools:\n  search:\n    endpoint: http://x\n")
	cfg, err := config.Load(defaults, "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	deps := &toolDeps{agentName: "a", cfg: cfg}
	var out struct {
		Endpoint string `mapstructure:"endpoint"`
	}
	if err := deps.LoadConfig("search", &out); err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if out.Endpoint != "http://x" {
		t.Fatalf("endpoint = %q", out.Endpoint)
	}
	if deps.AgentName() != "a" {
		t.Fatalf("agent name = %q", deps.AgentName())
	}
	_ = context.Background()
}
