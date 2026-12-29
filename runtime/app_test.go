package runtime

import (
	"context"
	"errors"
	"testing"
	"time"

	"google.golang.org/adk/v2/session"

	"github.com/mrdan4es/lazel-agents/runtime/agentapi"
	"github.com/mrdan4es/lazel-agents/runtime/config"
	"github.com/mrdan4es/lazel-agents/runtime/lazelplugin"
	"github.com/mrdan4es/lazel-agents/runtime/lazelservice"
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
	deps := newRuntimeDeps(newRuntimeState(agentapi.Metadata{}), cfg, "a", "tools")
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

type testPlugin struct {
	name    string
	onStart func(context.Context) error
	onStop  func(context.Context) error
}

func (p *testPlugin) Name() string                               { return p.name }
func (p *testPlugin) Routes(agentapi.Runner) []lazelplugin.Route { return nil }
func (p *testPlugin) OnStart(ctx context.Context) error {
	if p.onStart != nil {
		return p.onStart(ctx)
	}
	return nil
}
func (p *testPlugin) OnStop(ctx context.Context) error {
	if p.onStop != nil {
		return p.onStop(ctx)
	}
	return nil
}

func TestPluginsProvideSharedServicesAndLifecycle(t *testing.T) {
	defaults := []byte("plugins:\n  core:\n    enabled: true\n    endpoint: http://x\n")
	cfg, err := config.Load(defaults, "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	state := newRuntimeState(agentapi.Metadata{Name: "a"})
	var events []string
	var pluginCfg struct {
		Endpoint string `mapstructure:"endpoint"`
	}
	opts := Options{
		Name: "a",
		Plugins: []PluginFactory{{
			Name: "core",
			Factory: func(deps lazelplugin.Deps) (lazelplugin.Plugin, error) {
				if err := deps.LoadConfig("core", &pluginCfg); err != nil {
					return nil, err
				}
				if err := lazeltool.Provide(deps, "core.store", "shared"); err != nil {
					return nil, err
				}
				if err := lazeltool.OnStart(deps, func(context.Context) error {
					events = append(events, "deps-start")
					return nil
				}); err != nil {
					return nil, err
				}
				if err := lazeltool.OnStop(deps, func(context.Context) error {
					events = append(events, "deps-stop")
					return nil
				}); err != nil {
					return nil, err
				}
				return &testPlugin{
					name: "core",
					onStart: func(context.Context) error {
						events = append(events, "plugin-start")
						return nil
					},
					onStop: func(context.Context) error {
						events = append(events, "plugin-stop")
						return nil
					},
				}, nil
			},
		}},
	}

	pluginDeps := newRuntimeDeps(state, cfg, opts.Name, "plugins")
	plugins, err := buildPlugins(opts, cfg, zlog.Nop(), pluginDeps)
	if err != nil {
		t.Fatalf("buildPlugins: %v", err)
	}
	if len(plugins) != 1 || pluginCfg.Endpoint != "http://x" {
		t.Fatalf("plugins=%v cfg=%+v", plugins, pluginCfg)
	}

	toolDeps := newRuntimeDeps(state, cfg, opts.Name, "tools")
	got, err := lazeltool.Resolve[string](toolDeps, "core.store")
	if err != nil || got != "shared" {
		t.Fatalf("Resolve = %q, %v", got, err)
	}
	if err := lazeltool.Provide(toolDeps, "core.store", "duplicate"); err == nil {
		t.Fatal("expected duplicate service error")
	}

	if err := state.start(context.Background()); err != nil {
		t.Fatalf("state.start: %v", err)
	}
	if err := state.stop(context.Background()); err != nil {
		t.Fatalf("state.stop: %v", err)
	}
	if len(events) != 2 || events[0] != "deps-start" || events[1] != "deps-stop" {
		t.Fatalf("lifecycle events = %v", events)
	}
}

func TestBuildPluginsDisabledAndErrors(t *testing.T) {
	cfg, err := config.Load([]byte("plugins:\n  disabled:\n    enabled: false\n  broken:\n    enabled: true\n"), "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	opts := Options{
		Name: "a",
		Plugins: []PluginFactory{
			{Name: "disabled", Factory: func(lazelplugin.Deps) (lazelplugin.Plugin, error) {
				t.Error("disabled plugin must not be called")
				return nil, nil
			}},
			{Name: "broken", Factory: func(lazelplugin.Deps) (lazelplugin.Plugin, error) {
				return nil, errors.New("boom")
			}},
		},
	}
	state := newRuntimeState(agentapi.Metadata{})
	deps := newRuntimeDeps(state, cfg, opts.Name, "plugins")
	if _, err := buildPlugins(opts, cfg, zlog.Nop(), deps); err == nil {
		t.Fatal("expected factory error")
	}
}

func TestPluginCanProvideSessionService(t *testing.T) {
	cfg, err := config.Load([]byte("plugins:\n  store:\n    enabled: true\n"), "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	state := newRuntimeState(agentapi.Metadata{})
	pluginDeps := newRuntimeDeps(state, cfg, "a", "plugins")
	if err := lazeltool.ProvideSession(pluginDeps, session.InMemoryService()); err != nil {
		t.Fatalf("ProvideSession: %v", err)
	}
	toolDeps := newRuntimeDeps(state, cfg, "a", "tools")
	if _, err := lazeltool.ResolveSession(toolDeps); err != nil {
		t.Fatalf("ResolveSession: %v", err)
	}
}

type typedPluginConfig struct {
	Endpoint string `mapstructure:"endpoint"`
}

func (c *typedPluginConfig) Validate() error {
	if c.Endpoint == "" {
		return errors.New("endpoint is required")
	}
	return nil
}

type typedTestService struct{ value string }

func TestTypedConfigAndServiceKeysAcrossPluginAndTool(t *testing.T) {
	defaults := []byte("plugins:\n  core:\n    enabled: true\n    endpoint: http://plugin\ntools:\n  search:\n    enabled: true\n")
	cfg, err := config.Load(defaults, "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	state := newRuntimeState(agentapi.Metadata{})
	serviceKey := lazelservice.NewKey[*typedTestService]("test.typed.service")

	pluginOpts := Options{
		Name: "a",
		Plugins: []PluginFactory{{
			Name: "core",
			Factory: func(deps lazelplugin.Deps) (lazelplugin.Plugin, error) {
				if deps.Namespace() != "core" {
					return nil, errors.New("unexpected plugin namespace: " + deps.Namespace())
				}
				pc, err := lazeltool.LoadConfig[typedPluginConfig](deps)
				if err != nil {
					return nil, err
				}
				if pc.Endpoint != "http://plugin" {
					return nil, errors.New("unexpected endpoint: " + pc.Endpoint)
				}
				if err := serviceKey.Provide(deps, &typedTestService{value: "provided"}); err != nil {
					return nil, err
				}
				return &testPlugin{name: "core"}, nil
			},
		}},
	}
	plugins, err := buildPlugins(pluginOpts, cfg, zlog.Nop(), newRuntimeDeps(state, cfg, "a", "plugins"))
	if err != nil || len(plugins) != 1 {
		t.Fatalf("buildPlugins: %v, %v", plugins, err)
	}

	var resolved *typedTestService
	toolOpts := Options{
		Name: "a",
		Tools: []ToolFactory{{
			Name: "search",
			Factory: func(deps lazeltool.Deps) ([]lazeltool.Tool, error) {
				if deps.Namespace() != "search" {
					return nil, errors.New("unexpected tool namespace: " + deps.Namespace())
				}
				svc, err := serviceKey.Resolve(deps)
				if err != nil {
					return nil, err
				}
				resolved = svc
				return nil, nil
			},
		}},
	}
	if _, _, err := buildToolsWithDeps(toolOpts, cfg, zlog.Nop(), newRuntimeDeps(state, cfg, "a", "tools")); err != nil {
		t.Fatalf("buildTools: %v", err)
	}
	if resolved == nil || resolved.value != "provided" {
		t.Fatalf("resolved service = %+v", resolved)
	}
}
