// Package todo implements a tiny in-memory todo-list tool set.
//
// This file is the lazel-facing part: config schema, tool input/output and
// tool methods. The in-memory store lives in store.go.
package todo

import (
	"context"
	"errors"
	"strings"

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

// Todo holds the in-memory todo list state shared by its tool methods.
type Todo struct {
	store *store
}

// NewTodo loads the todo tool configuration and creates a todo list.
func NewTodo(deps lazeltool.Deps) (*Todo, error) {
	cfg, err := lazeltool.LoadConfig[Config](deps)
	if err != nil {
		return nil, err
	}
	return &Todo{store: newStore(cfg.MaxItems)}, nil
}

// Add adds a new task to the user's todo list.
//
//lazel:tool name=todo_add
func (t *Todo) Add(_ context.Context, in AddInput) (Task, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return Task{}, errors.New("title must not be empty")
	}
	return t.store.add(title)
}

// List lists all tasks in the user's todo list.
//
//lazel:tool name=todo_list
func (t *Todo) List(_ context.Context, _ ListInput) (ListOutput, error) {
	return ListOutput{Tasks: t.store.list()}, nil
}

// Done marks a task as done by its id.
//
//lazel:tool name=todo_done
func (t *Todo) Done(_ context.Context, in DoneInput) (DoneOutput, error) {
	task, err := t.store.done(strings.TrimSpace(in.ID))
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
	if err := t.store.delete(id); err != nil {
		return DeleteOutput{}, err
	}
	return DeleteOutput{Deleted: id}, nil
}
