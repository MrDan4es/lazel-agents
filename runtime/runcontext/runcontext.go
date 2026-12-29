// Package runcontext carries trusted per-run metadata from the runtime/transport
// into tools and collects structured artifacts produced by the run.
package runcontext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sync"

	"github.com/mrdan4es/lazel-agents/runtime/auth"
)

// Context is the per-run context available to tools. It is created by the
// runtime for every agent turn and attached to context.Context before the ADK
// runner/tools are invoked.
type Context struct {
	RunID     string
	SessionID string
	Principal auth.Principal
	Metadata  map[string]string

	mu        sync.Mutex
	artifacts map[string]any
}

// New creates a run context with copied metadata.
func New(runID, sessionID string, principal auth.Principal, metadata map[string]string) *Context {
	meta := make(map[string]string, len(metadata))
	for k, v := range metadata {
		meta[k] = v
	}
	return &Context{
		RunID:     runID,
		SessionID: sessionID,
		Principal: principal,
		Metadata:  meta,
		artifacts: map[string]any{},
	}
}

// MetadataValue returns a single metadata value.
func (c *Context) MetadataValue(key string) (string, bool) {
	if c == nil {
		return "", false
	}
	v, ok := c.Metadata[key]
	return v, ok
}

// SetArtifact stores a JSON-serializable artifact under key, replacing any
// previous value. It returns an error if value cannot be marshaled to JSON.
func (c *Context) SetArtifact(key string, value any) error {
	if c == nil {
		return errors.New("runcontext: nil context")
	}
	if key == "" {
		return errors.New("runcontext: artifact key must not be empty")
	}
	if _, err := json.Marshal(value); err != nil {
		return fmt.Errorf("runcontext: artifact %q is not JSON-serializable: %w", key, err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.artifacts == nil {
		c.artifacts = map[string]any{}
	}
	c.artifacts[key] = value
	return nil
}

// AppendArtifact appends value to the list stored under key. Existing non-list
// values produce an error.
func (c *Context) AppendArtifact(key string, value any) error {
	if c == nil {
		return errors.New("runcontext: nil context")
	}
	if key == "" {
		return errors.New("runcontext: artifact key must not be empty")
	}
	if _, err := json.Marshal(value); err != nil {
		return fmt.Errorf("runcontext: artifact %q is not JSON-serializable: %w", key, err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.artifacts == nil {
		c.artifacts = map[string]any{}
	}
	existing, ok := c.artifacts[key]
	if !ok || existing == nil {
		c.artifacts[key] = []any{value}
		return nil
	}
	list := toAnySlice(existing)
	if list == nil {
		return fmt.Errorf("runcontext: artifact %q is not a list", key)
	}
	c.artifacts[key] = append(list, value)
	return nil
}

// Artifact returns a stored artifact.
func (c *Context) Artifact(key string) (any, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.artifacts[key]
	return v, ok
}

// Artifacts returns a snapshot of all artifacts.
func (c *Context) Artifacts() map[string]any {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.artifacts) == 0 {
		return nil
	}
	out := make(map[string]any, len(c.artifacts))
	for k, v := range c.artifacts {
		out[k] = v
	}
	return out
}

func toAnySlice(v any) []any {
	if list, ok := v.([]any); ok {
		return append([]any(nil), list...)
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return nil
	}
	out := make([]any, 0, rv.Len())
	for i := 0; i < rv.Len(); i++ {
		out = append(out, rv.Index(i).Interface())
	}
	return out
}

type contextKey struct{}

// With returns a context carrying the run context.
func With(ctx context.Context, rc *Context) context.Context {
	return context.WithValue(ctx, contextKey{}, rc)
}

// From returns the run context attached to ctx.
func From(ctx context.Context) (*Context, bool) {
	if ctx == nil {
		return nil, false
	}
	rc, ok := ctx.Value(contextKey{}).(*Context)
	return rc, ok && rc != nil
}
