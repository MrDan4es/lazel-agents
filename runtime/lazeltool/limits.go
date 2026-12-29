package lazeltool

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"time"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"
)

// ErrToolCallLimit is returned when the per-run tool call limit is exceeded.
var ErrToolCallLimit = errors.New("tool call limit exceeded")

// Limits describes operational limits applied to tool invocations.
type Limits struct {
	// Timeout bounds a single tool call (0 means no extra timeout).
	Timeout time.Duration
	// MaxResultBytes bounds the JSON size of the tool result passed back to
	// the model (0 means unlimited).
	MaxResultBytes int
	// MaxToolCalls bounds the number of tool calls per agent run (0 means
	// unlimited).
	MaxToolCalls int
}

// Limit wraps an ADK tool with operational Limits, preserving the inner
// tool's declaration and metadata.
func Limit(adkTool tool.Tool, lim Limits) tool.Tool {
	if adkTool == nil {
		return nil
	}
	return &limitedTool{inner: adkTool, limits: lim}
}

type limitedTool struct {
	inner  tool.Tool
	limits Limits
}

func (t *limitedTool) Name() string        { return t.inner.Name() }
func (t *limitedTool) Description() string { return t.inner.Description() }
func (t *limitedTool) IsLongRunning() bool { return t.inner.IsLongRunning() }

// Declaration forwards the function declaration when the inner tool has one.
func (t *limitedTool) Declaration() *genai.FunctionDeclaration {
	if d, ok := t.inner.(interface {
		Declaration() *genai.FunctionDeclaration
	}); ok {
		return d.Declaration()
	}
	return nil
}

// ProcessRequest forwards declaration packing to the inner tool.
func (t *limitedTool) ProcessRequest(ctx agent.Context, req *model.LLMRequest) error {
	if p, ok := t.inner.(interface {
		ProcessRequest(agent.Context, *model.LLMRequest) error
	}); ok {
		return p.ProcessRequest(ctx, req)
	}
	return nil
}

// Run invokes the inner tool with the configured limits.
func (t *limitedTool) Run(ctx agent.Context, args any) (result map[string]any, err error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	// Panic recovery: a panic in user code becomes a model-visible error.
	defer func() {
		if r := recover(); r != nil {
			result = nil
			err = fmt.Errorf("tool %s panicked: %v (trace: %s)", t.inner.Name(), r, debug.Stack())
		}
	}()

	if t.limits.MaxToolCalls > 0 {
		if !consumeToolCall(ctx, t.limits.MaxToolCalls) {
			return nil, ErrToolCallLimit
		}
	}

	runCtx := agent.Context(ctx)
	if t.limits.Timeout > 0 {
		timed, cancel := context.WithTimeout(ctx, t.limits.Timeout)
		defer cancel()
		runCtx = ctx.WithAgentContext(timed)
	}

	inner, ok := t.inner.(interface {
		Run(agent.Context, any) (map[string]any, error)
	})
	if !ok {
		return nil, fmt.Errorf("tool %s is not runnable", t.inner.Name())
	}
	res, err := inner.Run(runCtx, args)
	if err != nil {
		return nil, err
	}

	if t.limits.MaxResultBytes > 0 {
		if size := resultSize(res); size > t.limits.MaxResultBytes {
			return nil, fmt.Errorf("tool %s result is too large: %d bytes (max %d)", t.inner.Name(), size, t.limits.MaxResultBytes)
		}
	}
	return res, nil
}

func resultSize(res map[string]any) int {
	n := 0
	for k, v := range res {
		n += len(k) + valueSize(v)
	}
	return n
}

func valueSize(v any) int {
	switch x := v.(type) {
	case string:
		return len(x) + 2
	case nil:
		return 4
	case bool:
		return 5
	case float64, int, int64:
		return 8
	case map[string]any:
		return resultSize(x)
	case []any:
		n := 2
		for _, e := range x {
			n += valueSize(e) + 1
		}
		return n
	default:
		return 16
	}
}

// toolCallBudgetKey is the context key for the per-run tool call counter.
type toolCallBudgetKey struct{}

// WithToolCallBudget attaches a per-run tool call budget to ctx.
func WithToolCallBudget(ctx context.Context, max int) context.Context {
	return context.WithValue(ctx, toolCallBudgetKey{}, &toolCallBudget{max: max})
}

type toolCallBudget struct {
	max   int
	count int
}

func consumeToolCall(ctx context.Context, max int) bool {
	b, ok := ctx.Value(toolCallBudgetKey{}).(*toolCallBudget)
	if !ok || b == nil {
		return true
	}
	if max > 0 && b.max > 0 && max > b.max {
		max = b.max
	}
	if b.count >= max {
		return false
	}
	b.count++
	return true
}
