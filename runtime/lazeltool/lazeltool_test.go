package lazeltool

import (
	"context"
	"testing"

	"github.com/mrdan4es/lazel-agents/runtime/zlog"
)

type in struct {
	Query string `json:"query" jsonschema:"search query"`
}

type out struct {
	Result string `json:"result"`
}

func TestFuncRegistersADKTools(t *testing.T) {
	tl, err := Func("search_docs", "search docs", func(_ context.Context, in in) (out, error) {
		return out{Result: in.Query}, nil
	})
	if err != nil {
		t.Fatalf("Func: %v", err)
	}
	adapter, ok := tl.(*Adapter)
	if !ok {
		t.Fatalf("tool type = %T", tl)
	}
	if adapter.Name() != "search_docs" {
		t.Fatalf("name = %q", adapter.Name())
	}
	if adapter.Description() != "search docs" {
		t.Fatalf("description = %q", adapter.Description())
	}
	if tl.ADK() == nil {
		t.Fatal("ADK tool is nil")
	}

	ts := Toolset(tl)
	tools, err := ts.Tools(nil)
	if err != nil {
		t.Fatalf("Tools: %v", err)
	}
	if len(tools) != 1 || tools[0].Name() != "search_docs" {
		t.Fatalf("unexpected tools: %v", tools)
	}
}

type fakeDeps struct {
	key string
	cfg map[string]string
}

func (f *fakeDeps) LoadConfig(key string, out any) error {
	f.key = key
	if c, ok := out.(*searchCfg); ok {
		c.Endpoint = f.cfg["endpoint"]
	}
	return nil
}

func (f *fakeDeps) Logger(context.Context) *zlog.Logger { return nil }
func (f *fakeDeps) AgentName() string                   { return "test_agent" }
func (f *fakeDeps) Namespace() string                   { return "search" }

type searchCfg struct {
	Endpoint string `mapstructure:"endpoint"`
}

func TestFuncWithConfig(t *testing.T) {
	deps := &fakeDeps{cfg: map[string]string{"endpoint": "http://x"}}

	tl, err := FuncWithConfig(deps, "search", "search_docs", "search docs",
		func(_ context.Context, in in, cfg *searchCfg) (out, error) {
			return out{Result: in.Query + "@" + cfg.Endpoint}, nil
		})
	if err != nil {
		t.Fatalf("FuncWithConfig: %v", err)
	}
	adapter, ok := tl.(*Adapter)
	if !ok {
		t.Fatalf("tool type = %T", tl)
	}
	if adapter.Name() != "search_docs" {
		t.Fatalf("name = %q", adapter.Name())
	}
	if deps.key != "search" {
		t.Fatalf("LoadConfig key = %q", deps.key)
	}
}

func TestFuncWithConfigValidation(t *testing.T) {
	if _, err := FuncWithConfig(nil, "k", "n", "d", func(context.Context, in, *searchCfg) (out, error) {
		return out{}, nil
	}); err == nil {
		t.Fatal("expected error for nil deps")
	}

	var nilFn func(context.Context, in, *searchCfg) (out, error)
	if _, err := FuncWithConfig(&fakeDeps{}, "k", "n", "d", nilFn); err == nil {
		t.Fatal("expected error for nil handler")
	}
}

func TestFuncValidation(t *testing.T) {
	if _, err := Func[in, out]("", "d", func(context.Context, in) (out, error) { return out{}, nil }); err == nil {
		t.Fatal("expected error for empty name")
	}
	if _, err := Func[in, out]("x", "d", nil); err == nil {
		t.Fatal("expected error for nil handler")
	}
	if _, err := Func[int, out]("bad", "d", func(context.Context, int) (out, error) { return out{}, nil }); err == nil {
		t.Fatal("expected error for non-struct input")
	}
}
