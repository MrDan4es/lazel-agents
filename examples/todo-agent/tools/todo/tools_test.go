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
func (fakeDeps) Namespace() string                   { return "todo" }

func TestNewTodo(t *testing.T) {
	todo, err := NewTodo(fakeDeps{})
	if err != nil {
		t.Fatalf("NewTodo: %v", err)
	}
	if todo == nil {
		t.Fatal("nil Todo")
	}
	added, err := todo.Add(context.Background(), AddInput{Title: "  buy milk  "})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if added.ID != "t1" || added.Title != "buy milk" {
		t.Fatalf("added = %+v", added)
	}
	listed, err := todo.List(context.Background(), ListInput{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	tasks := listed.Tasks
	if len(tasks) != 1 || tasks[0].Title != "buy milk" {
		t.Fatalf("tasks = %+v", tasks)
	}
	if _, err := todo.Done(context.Background(), DoneInput{ID: "t1"}); err != nil {
		t.Fatalf("Done: %v", err)
	}
	if _, err := todo.Delete(context.Background(), DeleteInput{ID: "t1"}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := todo.Delete(context.Background(), DeleteInput{ID: "t1"}); err == nil {
		t.Fatal("expected error deleting missing task")
	}
}
