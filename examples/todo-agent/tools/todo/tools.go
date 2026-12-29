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

// Add adds a new task to the user's todo list.
//
//lazel:tool name=todo_add
func (t *Todo) Add(_ context.Context, in AddInput) (Task, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return Task{}, errors.New("title must not be empty")
	}
	return t.add(title)
}

// List lists all tasks in the user's todo list.
//
//lazel:tool name=todo_list
func (t *Todo) List(_ context.Context, _ ListInput) (ListOutput, error) {
	return ListOutput{Tasks: t.list()}, nil
}

// Done marks a task as done by its id.
//
//lazel:tool name=todo_done
func (t *Todo) Done(_ context.Context, in DoneInput) (DoneOutput, error) {
	task, err := t.done(strings.TrimSpace(in.ID))
	if err != nil {
		return DoneOutput{}, err
	}
	return DoneOutput{Task: task}, nil
}

// Delete deletes a task by its id.
//
//lazel:tool name=todo_delete
func (t *Todo) Delete(_ context.Context, in DeleteInput) (DeleteOutput, error) {
	id := strings.TrimSpace(in.ID)
	if err := t.delete(id); err != nil {
		return DeleteOutput{}, err
	}
	return DeleteOutput{Deleted: id}, nil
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

// Todo holds the in-memory todo list state shared by its tool methods.
type Todo struct {
	mu       sync.Mutex
	nextID   int
	maxItems int
	tasks    []Task
}

// NewTodo loads the todo tool configuration and creates a todo list.
func NewTodo(deps lazeltool.Deps) (*Todo, error) {
	var cfg Config
	if err := deps.LoadConfig("todo", &cfg); err != nil {
		return nil, fmt.Errorf("load todo config: %w", err)
	}
	if cfg.MaxItems <= 0 {
		cfg.MaxItems = 100
	}
	return &Todo{maxItems: cfg.MaxItems}, nil
}

func (t *Todo) add(title string) (Task, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.tasks) >= t.maxItems {
		return Task{}, fmt.Errorf("todo list is full (max %d items)", t.maxItems)
	}
	t.nextID++
	task := Task{ID: fmt.Sprintf("t%d", t.nextID), Title: title}
	t.tasks = append(t.tasks, task)
	return task, nil
}

func (t *Todo) list() []Task {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Task, len(t.tasks))
	copy(out, t.tasks)
	return out
}

func (t *Todo) done(id string) (Task, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := range t.tasks {
		if t.tasks[i].ID == id {
			t.tasks[i].Done = true
			return t.tasks[i], nil
		}
	}
	return Task{}, fmt.Errorf("task %q not found", id)
}

func (t *Todo) delete(id string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := range t.tasks {
		if t.tasks[i].ID == id {
			t.tasks = append(t.tasks[:i], t.tasks[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("task %q not found", id)
}
