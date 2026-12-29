// Package agentapi defines the transport-neutral contract between the runtime,
// HTTP server, plugins and the agent runner.
package agentapi

import (
	"context"

	"github.com/mrdan4es/lazel-agents/runtime/auth"
	"github.com/mrdan4es/lazel-agents/runtime/runcontext"
)

// Request is one agent turn. Principal comes from trusted authentication, while
// Metadata contains caller-supplied/transport-specific values (for example
// Telegram chat_id/message_id from a plugin).
type Request struct {
	Input     string
	SessionID string
	Principal auth.Principal
	Metadata  runcontext.Metadata
}

// Result is the outcome of one agent turn.
type Result struct {
	Output    string
	SessionID string
	Artifacts map[string]any
}

// Runner executes agent turns.
type Runner interface {
	Run(ctx context.Context, req Request) (Result, error)
	RunStream(ctx context.Context, req Request, onDelta func(delta string)) (Result, error)
}

// SessionManager is implemented by runners that can reset a session.
type SessionManager interface {
	ResetSession(ctx context.Context, sessionID string) error
}

// Metadata is the agent metadata exposed via /metadata and plugin deps.
type Metadata struct {
	SchemaVersion string `json:"schema_version"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Model         string `json:"model"`
}
