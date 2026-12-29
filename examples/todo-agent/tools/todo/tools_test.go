package todo

import (
	"context"
	"testing"

	"github.com/mrdan4es/lazel-agents/runtime/zlog"
)

type fakeDeps struct{}

func (fakeDeps) LoadConfig(_ string, out any) error {
	if c, ok := out.(*Config); ok {
		c.MaxItems = 2
	}
	return nil
}

func (fakeDeps) Logger(context.Context) *zlog.Logger { return nil }
func (fakeDeps) AgentName() string                   { return "todo_agent" }

func TestLazelToolsContract(t *testing.T) {
	tools, err := LazelTools(fakeDeps{})
	if err != nil {
		t.Fatalf("LazelTools: %v", err)
	}
	if len(tools) != 4 {
		t.Fatalf("tools len = %d, want 4", len(tools))
	}
	names := map[string]bool{}
	for _, tl := range tools {
		adk := tl.ADK()
		if adk == nil {
			t.Fatal("nil ADK tool")
		}
		names[adk.Name()] = true
		if adk.Description() == "" {
			t.Errorf("tool %q has empty description", adk.Name())
		}
	}
	for _, want := range []string{"todo_add", "todo_list", "todo_done", "todo_delete"} {
		if !names[want] {
			t.Errorf("missing tool %q", want)
		}
	}
}
