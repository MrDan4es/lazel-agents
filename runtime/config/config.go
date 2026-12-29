// Package config implements layered agent configuration on top of viper:
// embedded defaults -> config file (-c) -> environment (LAZEL_*) -> flags.
package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/mitchellh/mapstructure"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"

	"github.com/mrdan4es/lazel-agents/runtime/zlog"
)

// DefaultEnvPrefix is the default prefix of all runtime environment
// variables. lazeltool()/lazel_agent() can override it per agent via
// env_prefix; the generated bootstrap passes the resolved prefix through
// AgentConfig.SetEnvPrefix.
const DefaultEnvPrefix = "LAZEL"

// EnvPrefix is kept as an alias of DefaultEnvPrefix for compatibility.
const EnvPrefix = DefaultEnvPrefix

// Config is the interface implemented by AgentConfig (mirrors the internal
// git.infinet.ru/golang/common/config contract).
type Config interface {
	EnvPrefix() string
	DefaultConfig() []byte
	LoggerLevel() string
	LoggerOutputStyle() zlog.OutputStyle
}

// LoggerConfig is a section mapped from the "logger" YAML block.
type LoggerConfig struct {
	Level       string           `mapstructure:"level"`
	OutputStyle zlog.OutputStyle `mapstructure:"outputStyle"`
}

// HTTPConfig is a section mapped from the "http" YAML block.
type HTTPConfig struct {
	ListenAddr        string        `mapstructure:"listen_addr"`
	MaxBodyBytes      int64         `mapstructure:"max_body_bytes"`
	ReadHeaderTimeout time.Duration `mapstructure:"read_header_timeout"`
	ReadTimeout       time.Duration `mapstructure:"read_timeout"`
	WriteTimeout      time.Duration `mapstructure:"write_timeout"`
	IdleTimeout       time.Duration `mapstructure:"idle_timeout"`
}

// MetricsConfig is a section mapped from the "metrics" YAML block.
type MetricsConfig struct {
	ListenAddr string `mapstructure:"listen_addr"`
}

// ModelConfig describes the default LLM provider.
type ModelConfig struct {
	BaseURL    string `mapstructure:"base_url"`
	APIKey     string `mapstructure:"api_key" json:"-"`
	Name       string `mapstructure:"name"`
	Parameters string `mapstructure:"parameters"`
}

// LimitsConfig bounds model and tool activity per request.
type LimitsConfig struct {
	MaxModelCalls  int           `mapstructure:"max_model_calls"`
	MaxToolCalls   int           `mapstructure:"max_tool_calls"`
	RequestTimeout time.Duration `mapstructure:"request_timeout"`
}

// ToolConfig describes service-level settings common to every tool
// namespace (tools.<name>.*).
type ToolConfig struct {
	Enabled        bool          `mapstructure:"enabled"`
	Timeout        time.Duration `mapstructure:"timeout"`
	MaxResultBytes int           `mapstructure:"max_result_bytes"`
}

// ShutdownConfig controls graceful shutdown timing.
type ShutdownConfig struct {
	Timeout time.Duration `mapstructure:"timeout"`
}

// AuthConfig controls HTTP API authentication. Tokens are secrets and are
// never logged (json:"-").
type AuthConfig struct {
	Enabled        bool     `mapstructure:"enabled"`
	Mode           string   `mapstructure:"mode"`
	Tokens         []string `mapstructure:"tokens" json:"-"`
	TokensFile     string   `mapstructure:"tokens_file" json:"-"`
	PublicPaths    []string `mapstructure:"public_paths"`
	RejectAnon     bool     `mapstructure:"reject_anonymous"`
	AuditPrincipal bool     `mapstructure:"audit_principal"`
}

// AgentConfig is the typed runtime configuration of an agent.
type AgentConfig struct {
	Logger   LoggerConfig   `mapstructure:"logger"`
	HTTP     HTTPConfig     `mapstructure:"http"`
	Metrics  MetricsConfig  `mapstructure:"metrics"`
	Model    ModelConfig    `mapstructure:"model"`
	Limits   LimitsConfig   `mapstructure:"limits"`
	Shutdown ShutdownConfig `mapstructure:"shutdown"`
	Auth     AuthConfig     `mapstructure:"auth"`

	// Tools holds all keys under the "tools" section, including tool
	// namespaces and the "defaults" block.
	Tools map[string]any `mapstructure:"tools"`

	// Plugins holds all keys under the "plugins" section, including plugin
	// namespaces and the "defaults" block.
	Plugins map[string]any `mapstructure:"plugins"`

	defaults  []byte
	envPrefix string
}

var _ Config = (*AgentConfig)(nil)

// EnvPrefix implements Config. Returns DefaultEnvPrefix unless overridden by
// SetEnvPrefix (from lazeltool() env_prefix).
func (c *AgentConfig) EnvPrefix() string {
	if c.envPrefix != "" {
		return c.envPrefix
	}
	return DefaultEnvPrefix
}

// SetEnvPrefix sets the environment prefix for this agent config.
func (c *AgentConfig) SetEnvPrefix(prefix string) { c.envPrefix = prefix }

// DefaultConfig implements Config.
func (c *AgentConfig) DefaultConfig() []byte { return c.defaults }

// LoggerLevel implements Config.
func (c *AgentConfig) LoggerLevel() string { return c.Logger.Level }

// LoggerOutputStyle implements Config.
func (c *AgentConfig) LoggerOutputStyle() zlog.OutputStyle { return c.Logger.OutputStyle }

// Tool returns the service-level config of a tool namespace.
func (c *AgentConfig) Tool(name string) ToolConfig {
	cfg := c.ToolDefaults()
	cfg.Enabled = true
	if raw, ok := c.Tools[name].(map[string]any); ok {
		_ = decode(raw, &cfg)
	}
	return cfg
}

// ToolDefaults returns the global tools.defaults settings.
func (c *AgentConfig) ToolDefaults() ToolConfig {
	cfg := ToolConfig{Enabled: true}
	if raw, ok := c.Tools["defaults"].(map[string]any); ok {
		_ = decode(raw, &cfg)
	}
	return cfg
}

// Plugin returns the service-level config of a plugin namespace.
func (c *AgentConfig) Plugin(name string) ToolConfig {
	cfg := c.PluginDefaults()
	cfg.Enabled = true
	if raw, ok := c.Plugins[name].(map[string]any); ok {
		_ = decode(raw, &cfg)
	}
	return cfg
}

// PluginDefaults returns the global plugins.defaults settings.
func (c *AgentConfig) PluginDefaults() ToolConfig {
	cfg := ToolConfig{Enabled: true}
	if raw, ok := c.Plugins["defaults"].(map[string]any); ok {
		_ = decode(raw, &cfg)
	}
	return cfg
}

// Options tunes configuration loading.
type Options struct {
	// EnvPrefix overrides the default "LAZEL" environment prefix.
	EnvPrefix string
}

// Load reads configuration from the given embedded defaults, the optional
// config file, environment variables (<prefix>_*) and pflag command-line
// flags. It uses the default "LAZEL" prefix; use LoadWithOptions to
// override it.
func Load(defaults []byte, configFilename string) (*AgentConfig, error) {
	return LoadWithOptions(defaults, configFilename, Options{})
}

// LoadWithOptions is Load with an explicit Options.
func LoadWithOptions(defaults []byte, configFilename string, opts Options) (*AgentConfig, error) {
	if configFilename != "" {
		if _, err := os.Stat(configFilename); err != nil {
			return nil, errors.New("config file not found: " + configFilename)
		}
	}

	c := &AgentConfig{defaults: append([]byte(nil), defaults...)}
	if len(defaults) == 0 {
		defaults = []byte("{}")
	}
	if opts.EnvPrefix != "" {
		c.envPrefix = opts.EnvPrefix
	}

	v := viper.New()
	v.SetConfigType("yml")
	// Secret fields are intentionally absent from embedded defaults; register
	// them so AutomaticEnv can still populate them from LAZEL_MODEL_API_KEY.
	v.SetDefault("model.api_key", "")
	v.SetDefault("auth.enabled", false)
	v.SetDefault("auth.mode", "bearer")
	v.SetDefault("auth.tokens", []string{})
	v.SetDefault("auth.reject_anonymous", true)
	v.SetDefault("auth.audit_principal", true)
	v.SetDefault("auth.public_paths", []string{"/healthz", "/readyz"})
	v.SetDefault("plugins", map[string]any{})
	if configFilename != "" {
		v.SetConfigFile(configFilename)
	}
	v.AutomaticEnv()
	v.SetEnvPrefix(c.EnvPrefix())
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_", "-", "_"))

	if err := v.ReadConfig(bytes.NewReader(defaults)); err != nil {
		return nil, err
	}
	if configFilename != "" {
		if err := v.MergeInConfig(); err != nil {
			return nil, err
		}
	}
	if err := v.BindPFlags(pflag.CommandLine); err != nil {
		return nil, err
	}

	decodeHooks := []mapstructure.DecodeHookFunc{
		mapstructure.StringToTimeDurationHookFunc(),
		mapstructure.StringToSliceHookFunc(","),
		mapstructure.TextUnmarshallerHookFunc(),
	}
	if err := v.Unmarshal(c, viper.DecodeHook(mapstructure.ComposeDecodeHookFunc(decodeHooks...))); err != nil {
		return nil, err
	}
	return c, nil
}

// Validate gathers all configuration errors at once.
func (c *AgentConfig) Validate() error {
	var errs []string
	if c.HTTP.ListenAddr == "" {
		errs = append(errs, "http.listen_addr must not be empty")
	}
	if _, err := zlog.ParseLevel(c.Logger.Level); err != nil {
		errs = append(errs, "logger.level: "+err.Error())
	}
	if c.Limits.MaxModelCalls < 0 {
		errs = append(errs, "limits.max_model_calls must be >= 0")
	}
	if c.Limits.MaxToolCalls < 0 {
		errs = append(errs, "limits.max_tool_calls must be >= 0")
	}
	if c.Shutdown.Timeout <= 0 {
		errs = append(errs, "shutdown.timeout must be > 0")
	}
	if c.Auth.Enabled {
		mode := c.Auth.Mode
		if mode == "" {
			mode = "bearer"
		}
		if mode != "bearer" {
			errs = append(errs, "auth.mode must be \"bearer\" (got "+mode+")")
		}
		if len(c.Auth.Tokens) == 0 && c.Auth.TokensFile == "" {
			// Custom authenticators may be supplied programmatically via
			// server.Options, so a missing token list is not necessarily an
			// error here; the empty bearer authenticator rejects all requests
			// in fail-closed mode instead.
			_ = mode
		}
	}
	if len(errs) > 0 {
		return errors.New("invalid agent config: " + strings.Join(errs, "; "))
	}
	return nil
}

// LoadTool decodes the namespace tools.<name> into out. The namespace is
// merged over global tools.defaults when present.
func (c *AgentConfig) LoadTool(name string, out any) error {
	return decodeNamespace(c.Tools, name, out)
}

// LoadPlugin decodes the namespace plugins.<name> into out. The namespace is
// merged over global plugins.defaults when present.
func (c *AgentConfig) LoadPlugin(name string, out any) error {
	return decodeNamespace(c.Plugins, name, out)
}

func decodeNamespace(sections map[string]any, name string, out any) error {
	merged := map[string]any{}
	if d, ok := sections["defaults"].(map[string]any); ok {
		for k, v := range d {
			merged[k] = v
		}
	}
	if t, ok := sections[name].(map[string]any); ok {
		for k, v := range t {
			merged[k] = v
		}
	}
	return decode(merged, out)
}

func decode(in any, out any) error {
	dec, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		Result:           out,
		TagName:          "mapstructure",
		WeaklyTypedInput: true,
		DecodeHook: mapstructure.ComposeDecodeHookFunc(
			mapstructure.StringToTimeDurationHookFunc(),
			mapstructure.StringToSliceHookFunc(","),
		),
	})
	if err != nil {
		return err
	}
	return dec.Decode(in)
}

// Log writes the effective configuration JSON to the logger. Fields tagged
// json:"-" (secrets) are excluded.
func Log(ctx context.Context, cfg any) {
	msg, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		zlog.FromContext(ctx).Err(err).Msg("failed to marshal agent config")
		return
	}
	zlog.FromContext(ctx).Info().Str("config", string(msg)).Msg("effective agent config")
}
