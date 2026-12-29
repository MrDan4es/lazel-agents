package lazeltool

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolconfirmation"
)

type echoIn struct {
	Text string `json:"text"`
}

type echoOut struct {
	Result string `json:"result"`
}

// testCtx implements agent.Context via ContextMock for everything except
// standard context.Context methods, which it forwards to a real context.
type testCtx struct {
	agent.ContextMock
	ctx context.Context
}

func (c *testCtx) Deadline() (time.Time, bool) { return c.ctx.Deadline() }
func (c *testCtx) Done() <-chan struct{}       { return c.ctx.Done() }
func (c *testCtx) Err() error                  { return c.ctx.Err() }
func (c *testCtx) Value(key any) any           { return c.ctx.Value(key) }

// Explicitly implement the methods the ADK functiontool touches, so the
// zero-value ContextMock cannot panic on nil embedded state.
func (c *testCtx) ToolConfirmation() *toolconfirmation.ToolConfirmation { return nil }
func (c *testCtx) Actions() *session.EventActions                       { return &session.EventActions{} }
func (c *testCtx) RequestConfirmation(string, any) error                { return nil }
func (c *testCtx) FunctionCallID() string                               { return "" }
func (c *testCtx) State() session.State                                 { return nil }
func (c *testCtx) WithAgentContext(ctx context.Context) agent.Context {
	return &testCtx{ctx: ctx}
}
func (c *testCtx) WithContext(ctx context.Context) agent.InvocationContext {
	return &testCtx{ctx: ctx}
}

func newTestCtx(ctx context.Context) agent.Context { return &testCtx{ctx: ctx} }

func newEcho(t *testing.T, fn func(context.Context) (echoOut, error)) tool.Tool {
	t.Helper()
	tl, err := Func("echo", "echo", func(ctx context.Context, in echoIn) (echoOut, error) {
		return fn(ctx)
	})
	if err != nil {
		t.Fatalf("Func: %v", err)
	}
	return tl.ADK()
}

func TestLimitResultTooLarge(t *testing.T) {
	inner := newEcho(t, func(context.Context) (echoOut, error) {
		return echoOut{Result: strings.Repeat("x", 100)}, nil
	})
	limited := Limit(inner, Limits{MaxResultBytes: 16})
	run, ok := limited.(interface {
		Run(ctx agent.Context, args any) (map[string]any, error)
	})
	if !ok {
		t.Fatal("limited tool is not runnable")
	}
	_, err := run.Run(newTestCtx(context.Background()), map[string]any{"text": "x"})
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("expected too-large error, got %v", err)
	}
}

func TestLimitTimeout(t *testing.T) {
	inner := newEcho(t, func(ctx context.Context) (echoOut, error) {
		select {
		case <-ctx.Done():
			return echoOut{}, ctx.Err()
		case <-time.After(5 * time.Second):
			return echoOut{Result: "late"}, nil
		}
	})
	limited := Limit(inner, Limits{Timeout: 20 * time.Millisecond})
	run := limited.(interface {
		Run(ctx agent.Context, args any) (map[string]any, error)
	})
	_, err := run.Run(newTestCtx(context.Background()), map[string]any{"text": "x"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded, got %v", err)
	}
}

func TestLimitPanicRecovery(t *testing.T) {
	inner, err := Func("boom", "boom", func(_ context.Context, _ struct{}) (echoOut, error) {
		panic("kaboom")
	})
	if err != nil {
		t.Fatalf("Func: %v", err)
	}
	limited := Limit(inner.ADK(), Limits{Timeout: time.Second})
	run := limited.(interface {
		Run(ctx agent.Context, args any) (map[string]any, error)
	})
	_, err = run.Run(newTestCtx(context.Background()), map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "kaboom") {
		t.Fatalf("expected panic error, got %v", err)
	}
}

func TestLimitPanicRecoveryThreshold(t *testing.T) {
	// A user function panicking inside the ADK functiontool is recovered
	// either by the ADK wrapper itself or by Limit's own recover; both turn
	// the panic into a model-visible error instead of crashing the process.
	inner, err := Func("boom2", "boom2", func(_ context.Context, _ struct{}) (echoOut, error) {
		panic("boom2")
	})
	if err != nil {
		t.Fatalf("Func: %v", err)
	}
	limited := Limit(inner.ADK(), Limits{})
	run := limited.(interface {
		Run(ctx agent.Context, args any) (map[string]any, error)
	})
	_, err = run.Run(newTestCtx(context.Background()), map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "boom2") {
		t.Fatalf("expected panic error mentioning boom2, got %v", err)
	}
}

func TestLimitToolCallBudget(t *testing.T) {
	inner := newEcho(t, func(context.Context) (echoOut, error) {
		return echoOut{Result: "ok"}, nil
	})
	limited := Limit(inner, Limits{MaxToolCalls: 2})
	run := limited.(interface {
		Run(ctx agent.Context, args any) (map[string]any, error)
	})
	ctx := WithToolCallBudget(context.Background(), 2)
	for i := 0; i < 2; i++ {
		if _, err := run.Run(newTestCtx(ctx), map[string]any{"text": "x"}); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if _, err := run.Run(newTestCtx(ctx), map[string]any{"text": "x"}); !errors.Is(err, ErrToolCallLimit) {
		t.Fatalf("expected ErrToolCallLimit, got %v", err)
	}
}

func TestLimitCancelledContext(t *testing.T) {
	inner := newEcho(t, func(ctx context.Context) (echoOut, error) {
		return echoOut{Result: "ok"}, nil
	})
	limited := Limit(inner, Limits{Timeout: time.Second})
	run := limited.(interface {
		Run(ctx agent.Context, args any) (map[string]any, error)
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := run.Run(newTestCtx(ctx), map[string]any{"text": "x"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled, got %v", err)
	}
}
