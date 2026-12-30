// Package runtime is the entrypoint used by the generated agent bootstrap.
//
// User code never imports this package directly except for the generated
// main.go; runtime.Options/AgentDescriptor describe the agent.
package runtime

import (
	"context"

	"github.com/mrdan4es/lazel-agents/runtime/config"
	"github.com/mrdan4es/lazel-agents/runtime/lazelplugin"
	"github.com/mrdan4es/lazel-agents/runtime/lazeltool"
)

// SectionDefaults is an embedded config_defaults YAML snippet for a tool or
// plugin namespace.
type SectionDefaults = config.SectionDefaults

// ToolFactory builds a tool package's tools from the runtime dependencies.
type ToolFactory struct {
	// Name is the tool namespace (matches lazeltool() name in BUILD.bazel);
	// used for configuration lookup (tools.<name>) and logging.
	Name    string
	Factory func(lazeltool.Deps) ([]lazeltool.Tool, error)

	// ConfigDefaults is the embedded YAML (from config_defaults); optional.
	ConfigDefaults []byte

	// Cleanup is an optional package-level cleanup hook called on shutdown
	// for stateful tool instances created by Factory (e.g. generated
	// LazelCleanup from //lazel:tool method tools).
	Cleanup func(ctx context.Context) error
}

// Options is the declarative description of an agent passed by the
// generated bootstrap to Run.
type Options struct {
	Name        string
	Description string
	Model       string

	// Instruction is either the inline system prompt text (when instruction =
	// "..." was set in BUILD.bazel) or the basename of an embedded prompt file
	// (when instruction_src was set). The generated bootstrap fills this field;
	// runtime resolves it against Assets when the value names an embedded file.
	Instruction string

	// EnvPrefix is the resolved environment variable prefix for this agent
	// (e.g. "LAZEL" by default or "TODO_AGENT" from env_prefix). Passed to
	// config.LoadWithOptions.
	EnvPrefix string

	// Assets is the embedded filesystem (prompt file when instruction_src is
	// used, config defaults). May be nil when nothing is embedded.
	Assets FS

	// WebUI serves the embedded browser chat UI on GET / when true. It is set
	// by lazel_agent(web_ui = True).
	WebUI bool

	Tools   []ToolFactory
	Plugins []PluginFactory

	// Defaults contains embedded config_defaults snippets from tools/plugins.
	Defaults []SectionDefaults
}

// PluginFactory builds a plugin from the runtime dependencies. Plugins run
// before tool factories and can provide shared services and HTTP routes.
type PluginFactory struct {
	// Name is the plugin namespace (matches lazel_plugin() name in BUILD.bazel);
	// used for configuration lookup (plugins.<name>) and logging.
	Name    string
	Factory func(lazelplugin.Deps) (lazelplugin.Plugin, error)
}

// FS is a minimal embed.FS-like interface (provided by //go:embed in the
// generated code).
type FS interface {
	ReadFile(name string) ([]byte, error)
}

// Descriptor is the versioned declarative description of an agent. It is
// generated at build time (:<agent>_descriptor) and embeds the same values
// as Options.
type Descriptor struct {
	SchemaVersion  string            `json:"schema_version"`
	Name           string            `json:"name"`
	Description    string            `json:"description"`
	Model          string            `json:"model"`
	Instruction    string            `json:"instruction"`
	InstructionSrc string            `json:"instruction_src"`
	EnvPrefix      string            `json:"env_prefix"`
	WebUI          bool              `json:"web_ui"`
	Tools          []AgentToolInfo   `json:"tools"`
	Plugins        []AgentPluginInfo `json:"plugins,omitempty"`
}

// AgentToolInfo is the declarative tool info inside Descriptor.
type AgentToolInfo struct {
	Name       string `json:"name"`
	Importpath string `json:"importpath"`
	Label      string `json:"label"`
}

// AgentPluginInfo is the declarative plugin info inside Descriptor.
type AgentPluginInfo struct {
	Name       string `json:"name"`
	Importpath string `json:"importpath"`
	Label      string `json:"label"`
}

// Run builds the Fx application for an agent and blocks until SIGINT/SIGTERM.
// It is called from the generated main.go.
func Run(ctx context.Context, opts Options) error {
	return runApp(ctx, opts)
}
