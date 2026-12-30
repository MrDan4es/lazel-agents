// Package agentapi defines the transport-neutral contract between the runtime,
// HTTP server, plugins and the agent runner.
package agentapi

import (
	"context"
	"errors"
	"time"

	"github.com/mrdan4es/lazel-agents/runtime/auth"
	"github.com/mrdan4es/lazel-agents/runtime/runcontext"
)

// ErrSessionNotFound is returned by SessionStore methods when a session does
// not exist.
var ErrSessionNotFound = errors.New("session not found")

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

// StreamEventType identifies a streaming event emitted by an agent run.
type StreamEventType string

const (
	// StreamDelta carries incremental assistant text.
	StreamDelta StreamEventType = "delta"
	// StreamToolCall announces a tool invocation requested by the model.
	StreamToolCall StreamEventType = "tool_call"
	// StreamToolResult reports the completed tool invocation result.
	StreamToolResult StreamEventType = "tool_result"
)

// ToolCall describes a model-requested tool invocation.
type ToolCall struct {
	ID   string         `json:"tool_call_id"`
	Name string         `json:"name"`
	Args map[string]any `json:"args,omitempty"`
}

// ToolResult describes the outcome of a tool invocation.
type ToolResult struct {
	ID      string         `json:"tool_call_id"`
	Name    string         `json:"name"`
	Result  map[string]any `json:"result,omitempty"`
	IsError bool           `json:"is_error,omitempty"`
}

// StreamEvent is one event emitted by EventStreamRunner. Exactly one of
// Delta, ToolCall or ToolResult is populated according to Type.
type StreamEvent struct {
	Type       StreamEventType
	Delta      string
	ToolCall   *ToolCall
	ToolResult *ToolResult
}

// EventStreamRunner is implemented by runners that can stream structured
// events (text deltas plus tool calls/results). Runners that only implement
// Runner keep working through RunStream.
type EventStreamRunner interface {
	RunStreamEvents(ctx context.Context, req Request, onEvent func(StreamEvent)) (Result, error)
}

// SessionSummary is the session list item exposed via the sessions API.
type SessionSummary struct {
	ID        string    `json:"id"`
	Title     string    `json:"title,omitempty"`
	Status    string    `json:"status"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SessionPart is one piece of a stored message.
type SessionPart struct {
	Type       string         `json:"type"`
	Text       string         `json:"text,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	ToolName   string         `json:"tool_name,omitempty"`
	Args       map[string]any `json:"args,omitempty"`
	Result     map[string]any `json:"result,omitempty"`
	IsError    bool           `json:"is_error,omitempty"`
}

// SessionMessage is one stored user or assistant message.
type SessionMessage struct {
	ID        string        `json:"id"`
	Role      string        `json:"role"`
	Parts     []SessionPart `json:"parts"`
	CreatedAt time.Time     `json:"created_at,omitempty"`
}

// SessionDetail is the full stored session including its messages.
type SessionDetail struct {
	ID        string           `json:"id"`
	Title     string           `json:"title,omitempty"`
	Status    string           `json:"status"`
	UpdatedAt time.Time        `json:"updated_at"`
	Messages  []SessionMessage `json:"messages"`
}

// SessionMetaPatch updates mutable session metadata.
type SessionMetaPatch struct {
	Title    *string
	Archived *bool
}

// SessionStore is implemented by runners that expose their ADK session
// storage as a listable, editable history.
type SessionStore interface {
	ListSessions(ctx context.Context) ([]SessionSummary, error)
	GetSession(ctx context.Context, sessionID string) (*SessionDetail, error)
	CreateSession(ctx context.Context, sessionID string) (SessionSummary, error)
	DeleteSession(ctx context.Context, sessionID string) error
	UpdateSessionMeta(ctx context.Context, sessionID string, patch SessionMetaPatch) error
}

// Metadata is the agent metadata exposed via /metadata and plugin deps.
type Metadata struct {
	SchemaVersion string `json:"schema_version"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Model         string `json:"model"`
}
