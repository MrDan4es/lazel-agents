// Package todo implements a tiny in-memory todo-list tool set using the
// lazel-agents tool contract. No database is required.
package todo

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/mrdan4es/lazel-agents/runtime/lazeltool"
)

// Config is the tools.todo.* namespace.
type Config struct {
	MaxItems int `mapstructure:"max_items"`
}

type Task struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Done  bool   `json:"done"`
}

type AddInput struct {
	Title string `json:"title" jsonschema:"task title"`
}

type ListInput struct{}

type ListOutput struct {
	Tasks []Task `json:"tasks"`
}

type DoneInput struct {
	ID string `json:"id" jsonschema:"task id"`
}

type DoneOutput struct {
	Task Task `json:"task"`
}

type DeleteInput struct {
	ID string `json:"id" jsonschema:"task id"`
}

type DeleteOutput struct {
	Deleted string `json:"deleted"`
}

type store struct {
	mu       sync.Mutex
	nextID   int
	maxItems int
	tasks    []Task
}

func (s *store) add(title string) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.tasks) >= s.maxItems {
		return Task{}, fmt.Errorf("todo list is full (max %d items)", s.maxItems)
	}
	s.nextID++
	t := Task{ID: fmt.Sprintf("t%d", s.nextID), Title: title}
	s.tasks = append(s.tasks, t)
	return t, nil
}

func (s *store) list() []Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Task, len(s.tasks))
	copy(out, s.tasks)
	return out
}

func (s *store) done(id string) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.tasks {
		if s.tasks[i].ID == id {
			s.tasks[i].Done = true
			return s.tasks[i], nil
		}
	}
	return Task{}, fmt.Errorf("task %q not found", id)
}

func (s *store) delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.tasks {
		if s.tasks[i].ID == id {
			s.tasks = append(s.tasks[:i], s.tasks[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("task %q not found", id)
}

// LazelTools is the tool package contract: it is discovered by the
// generated bootstrap and called with runtime dependencies.
func LazelTools(deps lazeltool.Deps) ([]lazeltool.Tool, error) {
	var cfg Config
	if err := deps.LoadConfig("todo", &cfg); err != nil {
		return nil, fmt.Errorf("load todo config: %w", err)
	}
	if cfg.MaxItems <= 0 {
		cfg.MaxItems = 100
	}

	st := &store{maxItems: cfg.MaxItems}

	addTool, err := lazeltool.Func("todo_add", "Add a new task to the user's todo list",
		func(_ context.Context, in AddInput) (Task, error) {
			title := strings.TrimSpace(in.Title)
			if title == "" {
				return Task{}, errors.New("title must not be empty")
			}
			return st.add(title)
		})
	if err != nil {
		return nil, err
	}

	listTool, err := lazeltool.Func("todo_list", "List all tasks in the user's todo list",
		func(_ context.Context, _ ListInput) (ListOutput, error) {
			return ListOutput{Tasks: st.list()}, nil
		})
	if err != nil {
		return nil, err
	}

	doneTool, err := lazeltool.Func("todo_done", "Mark a task as done by its id",
		func(_ context.Context, in DoneInput) (DoneOutput, error) {
			t, err := st.done(strings.TrimSpace(in.ID))
			if err != nil {
				return DoneOutput{}, err
			}
			return DoneOutput{Task: t}, nil
		})
	if err != nil {
		return nil, err
	}

	deleteTool, err := lazeltool.Func("todo_delete", "Delete a task by its id",
		func(_ context.Context, in DeleteInput) (DeleteOutput, error) {
			id := strings.TrimSpace(in.ID)
			if err := st.delete(id); err != nil {
				return DeleteOutput{}, err
			}
			return DeleteOutput{Deleted: id}, nil
		})
	if err != nil {
		return nil, err
	}

	return []lazeltool.Tool{addTool, listTool, doneTool, deleteTool}, nil
}
