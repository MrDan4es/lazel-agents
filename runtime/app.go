package runtime

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"go.uber.org/fx"
	"google.golang.org/adk/v2/tool"

	"github.com/mrdan4es/lazel-agents/runtime/agent"
	"github.com/mrdan4es/lazel-agents/runtime/config"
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
func runApp(_ context.Context, opts Options) error {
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

	loaded, err := config.LoadWithOptions(defaults, configFlag, config.Options{EnvPrefix: opts.EnvPrefix})
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if err := loaded.Validate(); err != nil {
		return err
	}

	logger := zlog.New(opts.Name, mustLevel(loaded.Logger.Level), loaded.Logger.OutputStyle, os.Stdout)
	ctx := zlog.WithContext(context.Background(), logger)
	config.Log(ctx, loaded)

	toolList, closer, err := buildTools(opts, loaded, logger)
	if err != nil {
		return err
	}

	modelName := loaded.Model.Name
	if modelName == "" {
		modelName = opts.Model
	}

	appOpts := fx.Options(
		fx.Supply(loaded, logger, server.Options{}),
		fx.Provide(
			func() server.Metadata {
				return server.Metadata{
					SchemaVersion: "v1",
					Name:          opts.Name,
					Description:   opts.Description,
					Model:         modelName,
				}
			},
			func(cfg *config.AgentConfig) []tool.Tool {
				out := make([]tool.Tool, 0, len(toolList))
				for _, tl := range toolList {
					lim := toolLimits(cfg, tl, opts.Tools)
					out = append(out, lazeltool.Limit(tl.ADK(), lim))
				}
				return out
			},
			func(cfg *config.AgentConfig, tools []tool.Tool, log *zlog.Logger) (*agent.Service, error) {
				return agent.New(ctx, opts.Name, opts.Description, instruction, modelName, cfg.Model, cfg.Limits, tools, log)
			},
			func(svc *agent.Service) server.Runner { return svc },
			server.New,
		),
		fx.Invoke(func(*server.Server) {}),
		fx.Invoke(func(lc fx.Lifecycle) {
			lc.Append(fx.Hook{
				OnStop: func(context.Context) error { return closer.Close() },
			})
		}),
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

// buildTools calls every enabled tool factory and returns all tools. Tools
// whose namespace is disabled (tools.<name>.enabled: false) are skipped.
func buildTools(opts Options, cfg *config.AgentConfig, logger *zlog.Logger) ([]lazeltool.Tool, *multiCloser, error) {
	deps := &toolDeps{agentName: opts.Name, cfg: cfg}
	closer := &multiCloser{}
	var out []lazeltool.Tool
	for _, tf := range opts.Tools {
		if !cfg.Tool(tf.Name).Enabled {
			logger.Info().Str("tool", tf.Name).Msg("tool disabled by config, skipping")
			continue
		}
		tools, err := tf.Factory(deps)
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
