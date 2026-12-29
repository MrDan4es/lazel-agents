package config

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mrdan4es/lazel-agents/runtime/zlog"
)

const testDefaults = `
logger:
  level: info
  outputStyle: json
http:
  listen_addr: ":8080"
  max_body_bytes: 1048576
  read_header_timeout: 5s
  read_timeout: 30s
  idle_timeout: 60s
metrics:
  listen_addr: ":9090"
model:
  base_url: ""
  api_key: "secret-default"
  name: "openai/default"
limits:
  max_model_calls: 16
  max_tool_calls: 32
  request_timeout: 2m
shutdown:
  timeout: 10s
tools:
  defaults:
    timeout: 10s
    max_result_bytes: 65536
  search:
    enabled: true
    endpoint: "http://localhost"
`

func TestLoadDefaults(t *testing.T) {
	c, err := Load([]byte(testDefaults), "")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.HTTP.ListenAddr != ":8080" {
		t.Fatalf("default listen addr = %q", c.HTTP.ListenAddr)
	}
	if c.Limits.MaxToolCalls != 32 {
		t.Fatalf("default max tool calls = %d", c.Limits.MaxToolCalls)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("defaults must validate: %v", err)
	}
}

func TestEnvOverride(t *testing.T) {
	t.Setenv("LAZEL_HTTP_LISTEN_ADDR", ":9999")
	t.Setenv("LAZEL_MODEL_API_KEY", "secret-env")
	t.Setenv("LAZEL_LIMITS_MAX_TOOL_CALLS", "7")
	t.Setenv("LAZEL_TOOLS_SEARCH_ENDPOINT", "http://env")

	loaded, err := Load([]byte(testDefaults), "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.HTTP.ListenAddr != ":9999" {
		t.Fatalf("listen = %q, want :9999", loaded.HTTP.ListenAddr)
	}
	if loaded.Model.APIKey != "secret-env" {
		t.Fatalf("api key = %q", loaded.Model.APIKey)
	}
	if loaded.Limits.MaxToolCalls != 7 {
		t.Fatalf("max tool calls = %d", loaded.Limits.MaxToolCalls)
	}
	tc := loaded.Tool("search")
	if !tc.Enabled {
		t.Fatal("search tool must be enabled")
	}
	var searchCfg struct {
		Endpoint string        `mapstructure:"endpoint"`
		Timeout  time.Duration `mapstructure:"timeout"`
	}
	if err := loaded.LoadTool("search", &searchCfg); err != nil {
		t.Fatalf("LoadTool: %v", err)
	}
	if searchCfg.Endpoint != "http://env" {
		t.Fatalf("endpoint = %q", searchCfg.Endpoint)
	}
	if searchCfg.Timeout != 10*time.Second {
		t.Fatalf("timeout = %v", searchCfg.Timeout)
	}
}

func TestEnvOverrideSecretMissingFromDefaults(t *testing.T) {
	defaults := strings.Replace(testDefaults, "  api_key: \"secret-default\"\n", "", 1)
	t.Setenv("LAZEL_MODEL_API_KEY", "secret-env-missing")

	loaded, err := Load([]byte(defaults), "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.Model.APIKey != "secret-env-missing" {
		t.Fatalf("api key = %q, want secret-env-missing", loaded.Model.APIKey)
	}
}

func TestConfigFileOverridesDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yml")
	if err := os.WriteFile(path, []byte("http:\n  listen_addr: \":7777\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load([]byte(testDefaults), path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.HTTP.ListenAddr != ":7777" {
		t.Fatalf("listen = %q", loaded.HTTP.ListenAddr)
	}
}

func TestCustomEnvPrefix(t *testing.T) {
	t.Setenv("TODO_AGENT_HTTP_LISTEN_ADDR", ":7000")
	t.Setenv("TODO_AGENT_MODEL_API_KEY", "todo-secret")

	loaded, err := LoadWithOptions([]byte(testDefaults), "", Options{EnvPrefix: "TODO_AGENT"})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.EnvPrefix() != "TODO_AGENT" {
		t.Fatalf("env prefix = %q", loaded.EnvPrefix())
	}
	if loaded.HTTP.ListenAddr != ":7000" {
		t.Fatalf("listen = %q, want :7000", loaded.HTTP.ListenAddr)
	}
	if loaded.Model.APIKey != "todo-secret" {
		t.Fatalf("api key = %q", loaded.Model.APIKey)
	}
}

func TestAuthConfigLoadAndEnv(t *testing.T) {
	t.Setenv("LAZEL_AUTH_ENABLED", "true")
	t.Setenv("LAZEL_AUTH_MODE", "bearer")
	t.Setenv("LAZEL_AUTH_TOKENS", "token-a,token-b")
	t.Setenv("LAZEL_AUTH_PUBLIC_PATHS", "/healthz,/readyz,/metadata")

	cfg, err := Load([]byte(testDefaults), "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.Auth.Enabled {
		t.Fatal("auth must be enabled from env")
	}
	if len(cfg.Auth.Tokens) != 2 || cfg.Auth.Tokens[0] != "token-a" || cfg.Auth.Tokens[1] != "token-b" {
		t.Fatalf("tokens = %v", cfg.Auth.Tokens)
	}
	if len(cfg.Auth.PublicPaths) != 3 {
		t.Fatalf("public_paths = %v", cfg.Auth.PublicPaths)
	}
}

func TestAuthConfigValidation(t *testing.T) {
	cfg, err := Load([]byte("auth:\n  enabled: true\n  mode: jwt\n"), "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected validation error for unsupported auth.mode")
	}
}

func TestDefaultEnvPrefix(t *testing.T) {
	c, err := Load([]byte(testDefaults), "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.EnvPrefix() != "LAZEL" {
		t.Fatalf("default env prefix = %q", c.EnvPrefix())
	}
}

func TestMissingConfigFile(t *testing.T) {
	if _, err := Load([]byte(testDefaults), "/nonexistent/config.yml"); err == nil {
		t.Fatal("expected error for missing config file")
	}
}

func TestValidateGathersErrors(t *testing.T) {
	c, err := Load([]byte(testDefaults), "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	c.HTTP.ListenAddr = ""
	c.Logger.Level = "nope"
	c.Shutdown.Timeout = 0
	verr := c.Validate()
	if verr == nil {
		t.Fatal("expected validation error")
	}
	msg := verr.Error()
	for _, part := range []string{"http.listen_addr", "logger.level", "shutdown.timeout"} {
		if !strings.Contains(msg, part) {
			t.Fatalf("error %q missing %q", msg, part)
		}
	}
}

func TestLogRedactsSecrets(t *testing.T) {
	var buf strings.Builder
	l := zlog.New("test", zlog.InfoLevel, zlog.JSONOutputStyle, &buf)
	ctx := zlog.WithContext(context.Background(), l)

	c, err := Load([]byte(testDefaults), "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	c.Model.APIKey = "super-secret"
	Log(ctx, c)

	if strings.Contains(buf.String(), "super-secret") {
		t.Fatalf("secret leaked into logs: %s", buf.String())
	}
	if !strings.Contains(buf.String(), "effective agent config") {
		t.Fatalf("config log missing: %s", buf.String())
	}
}

func TestPluginsConfigLoadAndEnv(t *testing.T) {
	t.Setenv("LAZEL_PLUGINS_CORE_ENDPOINT", "http://env-plugin")
	defaults := []byte(`
plugins:
  defaults:
    timeout: 5s
  core:
    enabled: true
    endpoint: http://local
`)
	cfg, err := Load(defaults, "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.Plugin("core").Enabled {
		t.Fatal("plugin core must be enabled")
	}
	var out struct {
		Endpoint string        `mapstructure:"endpoint"`
		Timeout  time.Duration `mapstructure:"timeout"`
	}
	if err := cfg.LoadPlugin("core", &out); err != nil {
		t.Fatalf("LoadPlugin: %v", err)
	}
	if out.Endpoint != "http://env-plugin" || out.Timeout != 5*time.Second {
		t.Fatalf("plugin config = %+v", out)
	}
	if cfg.Plugin("missing").Enabled == false {
		t.Fatal("unknown plugin should default to enabled")
	}
}

func TestSectionDefaultsAndEnvAbsentFromDefaults(t *testing.T) {
	t.Setenv("LAZEL_PLUGINS_CORE_BOT_TOKEN", "env-secret")
	t.Setenv("LAZEL_PLUGINS_CORE_POSTGRES_PORT", "6543")
	t.Setenv("LAZEL_TOOLS_SEARCH_ENDPOINT", "http://env-search")

	defaults := []byte(`
plugins:
  core:
    enabled: true
`)
	sections := []SectionDefaults{
		{Scope: "plugins", Name: "core", Data: []byte("postgres:\n  host: localhost\n  port: 5432\n")},
		{Scope: "tools", Name: "search", Data: []byte("endpoint: http://default-search\n")},
	}
	cfg, err := LoadWithOptions(defaults, "", Options{SectionDefaults: sections})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	var pluginCfg struct {
		Postgres struct {
			Host string `mapstructure:"host"`
			Port int    `mapstructure:"port"`
		} `mapstructure:"postgres"`
		BotToken string `mapstructure:"bot_token"`
	}
	if err := cfg.LoadPlugin("core", &pluginCfg); err != nil {
		t.Fatalf("LoadPlugin: %v", err)
	}
	if pluginCfg.Postgres.Host != "localhost" || pluginCfg.Postgres.Port != 6543 || pluginCfg.BotToken != "env-secret" {
		t.Fatalf("plugin config = %+v", pluginCfg)
	}
	var toolCfg struct {
		Endpoint string `mapstructure:"endpoint"`
	}
	if err := cfg.LoadTool("search", &toolCfg); err != nil {
		t.Fatalf("LoadTool: %v", err)
	}
	if toolCfg.Endpoint != "http://env-search" {
		t.Fatalf("tool endpoint = %q", toolCfg.Endpoint)
	}
}
