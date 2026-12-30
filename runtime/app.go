package runtime

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"go.uber.org/fx"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"

	"github.com/mrdan4es/lazel-agents/runtime/agent"
	"github.com/mrdan4es/lazel-agents/runtime/agentapi"
	"github.com/mrdan4es/lazel-agents/runtime/config"
	"github.com/mrdan4es/lazel-agents/runtime/lazelplugin"
	"github.com/mrdan4es/lazel-agents/runtime/lazelservice"
	"github.com/mrdan4es/lazel-agents/runtime/lazeltool"
	"github.com/mrdan4es/lazel-agents/runtime/lifecycle"
	"github.com/mrdan4es/lazel-agents/runtime/server"
	"github.com/mrdan4es/lazel-agents/runtime/zlog"
)

// configFlag holds the path from -c/--config.
var configFlag string

func init() {
	flag.StringVar(&configFlag, "config", "", "path to agent config file")
	flag.StringVar(&configFlag, "c", "", "path to agent config file (shorthand)")
}

// runApp wires the Fx application for an agent and blocks until shutdown.
func runApp(ctx context.Context, opts Options) error {
	// Read embedded config defaults (config.yml) when present.
	var defaults []byte
	if opts.Assets != nil {
		if b, err := opts.Assets.ReadFile("config.yml"); err == nil {
			defaults = b
		}
	}
	// Instruction may be inline text or an embedded file name; resolve file
	// references against Assets.
	instruction := opts.Instruction
	if opts.Assets != nil && instruction != "" && !strings.Contains(instruction, "\n") {
		if b, err := opts.Assets.ReadFile(instruction); err == nil {
			instruction = string(b)
		}
	}

	loaded, err := config.LoadWithOptions(defaults, configFlag, config.Options{
		EnvPrefix:       opts.EnvPrefix,
		SectionDefaults: opts.Defaults,
	})
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if err := loaded.Validate(); err != nil {
		return err
	}

	logger := zlog.New(opts.Name, mustLevel(loaded.Logger.Level), loaded.Logger.OutputStyle, os.Stdout)
	logCtx := zlog.WithContext(ctx, logger)
	config.Log(logCtx, loaded)

	modelName := loaded.Model.Name
	if modelName == "" {
		modelName = opts.Model
	}
	meta := agentapi.Metadata{
		SchemaVersion: "v1",
		Name:          opts.Name,
		Description:   opts.Description,
		Model:         modelName,
	}

	state := newRuntimeState(meta)
	pluginDeps := newRuntimeDeps(state, loaded, opts.Name, "plugins")
	plugins, err := buildPlugins(opts, loaded, logger, pluginDeps)
	if err != nil {
		return err
	}

	toolDeps := newRuntimeDeps(state, loaded, opts.Name, "tools")
	toolList, closer, err := buildToolsWithDeps(opts, loaded, logger, toolDeps)
	if err != nil {
		return err
	}

	var sessions session.Service
	if svc, resolveErr := lazelservice.Session.Resolve(toolDeps); resolveErr == nil {
		sessions = svc
	}

	adkTools := make([]tool.Tool, 0, len(toolList))
	for _, tl := range toolList {
		adkTools = append(adkTools, lazeltool.Limit(tl.ADK(), toolLimits(loaded, tl, opts.Tools)))
	}
	svc, err := agent.New(ctx, opts.Name, opts.Description, instruction, modelName, loaded.Model, loaded.Limits, adkTools, sessions, logger)
	if err != nil {
		return err
	}

	var routes []lazelplugin.Route
	for _, p := range plugins {
		if p == nil {
			continue
		}
		for _, route := range p.Routes(svc) {
			routes = append(routes, route)
		}
	}

	serverOpts := server.Options{Routes: routes, WebUI: opts.WebUI}
	appOpts := fx.Options(
		fx.Supply(loaded, logger, meta),
		fx.Provide(
			func() agentapi.Runner { return svc },
			func(lc fx.Lifecycle, cfg *config.AgentConfig, log *zlog.Logger, runner agentapi.Runner, meta server.Metadata) *server.Server {
				return server.New(lc, cfg, log, runner, meta, serverOpts)
			},
		),
		fx.Invoke(func(lc fx.Lifecycle) {
			lc.Append(fx.Hook{
				OnStart: func(startCtx context.Context) error {
					for _, p := range plugins {
						if p == nil {
							continue
						}
						if h, ok := p.(lazelplugin.StartHook); ok {
							if err := h.OnStart(startCtx); err != nil {
								return fmt.Errorf("plugin %s: start: %w", p.Name(), err)
							}
						}
					}
					return state.start(startCtx)
				},
				OnStop: func(stopCtx context.Context) error {
					var errs []error
					if err := state.stop(stopCtx); err != nil {
						errs = append(errs, err)
					}
					for i := len(plugins) - 1; i >= 0; i-- {
						p := plugins[i]
						if p == nil {
							continue
						}
						if h, ok := p.(lazelplugin.StopHook); ok {
							if err := h.OnStop(stopCtx); err != nil {
								errs = append(errs, fmt.Errorf("plugin %s: stop: %w", p.Name(), err))
							}
						}
						if c, ok := p.(lazelplugin.Closer); ok {
							if err := c.Close(); err != nil {
								errs = append(errs, fmt.Errorf("plugin %s: close: %w", p.Name(), err))
							}
						}
					}
					if err := closer.Close(); err != nil {
						errs = append(errs, err)
					}
					return errors.Join(errs...)
				},
			})
		}),
		fx.Invoke(func(*server.Server) {}),
	)
	return lifecycle.Run(logger, appOpts)
}

// toolLimits resolves per-tool limits from tools.<name> (falling back to
// tools.defaults and limits.max_tool_calls).
func toolLimits(cfg *config.AgentConfig, tl lazeltool.Tool, factories []ToolFactory) lazeltool.Limits {
	defaults := cfg.ToolDefaults()
	lim := lazeltool.Limits{
		Timeout:        defaults.Timeout,
		MaxResultBytes: defaults.MaxResultBytes,
		MaxToolCalls:   cfg.Limits.MaxToolCalls,
	}
	name := ""
	if named, ok := tl.(interface{ Name() string }); ok {
		name = named.Name()
	}
	if name != "" {
		// Tool names are namespaced as tools.<factory>.<tool> when present;
		// look up the factory namespace by matching known tool names is not
		// possible here, so consult tools.<name> directly and also any
		// factory namespace whose configured tools contain this tool.
		_ = factories
		tc := cfg.Tool(name)
		if tc.Enabled {
			if tc.Timeout > 0 {
				lim.Timeout = tc.Timeout
			}
			if tc.MaxResultBytes > 0 {
				lim.MaxResultBytes = tc.MaxResultBytes
			}
		}
	}
	return lim
}

// buildPlugins calls every enabled plugin factory.
func buildPlugins(opts Options, cfg *config.AgentConfig, logger *zlog.Logger, deps *runtimeDeps) ([]lazelplugin.Plugin, error) {
	var out []lazelplugin.Plugin
	for _, pf := range opts.Plugins {
		if !cfg.Plugin(pf.Name).Enabled {
			logger.Info().Str("plugin", pf.Name).Msg("plugin disabled by config, skipping")
			continue
		}
		if pf.Factory == nil {
			return nil, fmt.Errorf("plugin %q factory is nil", pf.Name)
		}
		p, err := pf.Factory(deps.withNamespace(pf.Name))
		if err != nil {
			return nil, fmt.Errorf("plugin %q factory: %w", pf.Name, err)
		}
		if p == nil {
			return nil, fmt.Errorf("plugin %q factory returned nil", pf.Name)
		}
		out = append(out, p)
	}
	return out, nil
}

// buildTools calls every enabled tool factory using a fresh runtime state.
// Kept for tests and programmatic callers; runApp uses buildToolsWithDeps to
// share state with plugins.
func buildTools(opts Options, cfg *config.AgentConfig, logger *zlog.Logger) ([]lazeltool.Tool, *multiCloser, error) {
	deps := newRuntimeDeps(newRuntimeState(agentapi.Metadata{}), cfg, opts.Name, "tools")
	return buildToolsWithDeps(opts, cfg, logger, deps)
}

// buildToolsWithDeps calls every enabled tool factory and returns all tools.
// Tools whose namespace is disabled (tools.<name>.enabled: false) are skipped.
func buildToolsWithDeps(opts Options, cfg *config.AgentConfig, logger *zlog.Logger, deps *runtimeDeps) ([]lazeltool.Tool, *multiCloser, error) {
	closer := &multiCloser{}
	var out []lazeltool.Tool
	for _, tf := range opts.Tools {
		if !cfg.Tool(tf.Name).Enabled {
			logger.Info().Str("tool", tf.Name).Msg("tool disabled by config, skipping")
			continue
		}
		tools, err := tf.Factory(deps.withNamespace(tf.Name))
		if err != nil {
			return nil, nil, fmt.Errorf("tool %q factory: %w", tf.Name, err)
		}
		for _, tl := range tools {
			if c, ok := tl.(interface{ Close() error }); ok {
				closer.add(c.Close)
			}
		}
		if tf.Cleanup != nil {
			cleanup := tf.Cleanup
			closer.add(func() error { return cleanup(context.Background()) })
		}
		out = append(out, tools...)
	}
	if len(out) == 0 {
		logger.Warn().Msg("no tools registered")
	}
	return out, closer, nil
}

func mustLevel(level string) zlog.Level {
	l, err := zlog.ParseLevel(level)
	if err != nil {
		return zlog.InfoLevel
	}
	return l
}
