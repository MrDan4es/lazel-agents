package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func parseSources(t *testing.T, sources map[string]string) (*token.FileSet, []*ast.File) {
	t.Helper()
	fset := token.NewFileSet()
	files := make([]*ast.File, 0, len(sources))
	for name, src := range sources {
		f, err := parser.ParseFile(fset, name, src, parser.ParseComments)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		files = append(files, f)
	}
	return fset, files
}

func TestSnakeCase(t *testing.T) {
	cases := map[string]string{
		"SearchDocs": "search_docs",
		"GetID":      "get_id",
		"HTTPServer": "http_server",
		"V2API":      "v2_api",
	}
	for in, want := range cases {
		if got := snakeCase(in); got != want {
			t.Errorf("snakeCase(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGenerateWithConfigAndGoDoc(t *testing.T) {
	fset, files := parseSources(t, map[string]string{
		"tools.go": `package search

import "context"

type SearchInput struct{ Query string }
type SearchOutput struct{ Results []string }
type Config struct{ Endpoint string }

// SearchDocs searches documents by a natural language query.
//
// It returns matching documents from the configured search endpoint.
//
//lazel:tool
func SearchDocs(ctx context.Context, in SearchInput, cfg *Config) (SearchOutput, error) {
	return SearchOutput{}, nil
}
`,
	})
	out, err := generate(fset, files, "search")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	got := string(out)
	for _, want := range []string{
		"package search",
		`lazeltool.FuncWithConfig(deps, "search", "search_docs", "SearchDocs searches documents by a natural language query.\n\nIt returns matching documents from the configured search endpoint.", SearchDocs)`,
		"func LazelTools(deps lazeltool.Deps)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("generated code missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "lazel:tool") || strings.Contains(got, "search.go") {
		t.Errorf("generated code contains directive/source path:\n%s", got)
	}
}

func TestGenerateNameOverrideWithoutConfig(t *testing.T) {
	fset, files := parseSources(t, map[string]string{
		"tools.go": `package demo

import "context"

type In struct{}
type Out struct{}

// SearchDocs searches docs.
//
//lazel:tool name=search
func SearchDocs(ctx context.Context, in In) (Out, error) {
	return Out{}, nil
}
`,
	})
	out, err := generate(fset, files, "demo")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	got := string(out)
	if !strings.Contains(got, `lazeltool.Func("search", "SearchDocs searches docs.", SearchDocs)`) {
		t.Fatalf("unexpected generated code:\n%s", got)
	}
}

func TestGenerateMethodsWithConstructor(t *testing.T) {
	fset, files := parseSources(t, map[string]string{
		"tools.go": `package todo

import (
	"context"
	"github.com/mrdan4es/lazel-agents/runtime/lazeltool"
)

type In struct{}
type Out struct{}
type Todo struct{}

func NewTodo(deps lazeltool.Deps) (*Todo, error) { return &Todo{}, nil }

// Add adds a task.
//
//lazel:tool name=todo_add
func (t *Todo) Add(ctx context.Context, in In) (Out, error) { return Out{}, nil }
`,
	})
	out, err := generate(fset, files, "todo")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	got := string(out)
	for _, want := range []string{
		"todo, err := NewTodo(deps)",
		`lazeltool.Func("todo_add", "Add adds a task.", todo.Add)`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("generated code missing %q:\n%s", want, got)
		}
	}
}

func TestGenerateMultipleMethodsShareOneConstructor(t *testing.T) {
	fset, files := parseSources(t, map[string]string{
		"tools.go": `package todo

import (
	"context"
	"github.com/mrdan4es/lazel-agents/runtime/lazeltool"
)

type AddInput struct{}
type ListInput struct{}
type DeleteInput struct{}
type Task struct{}
type Todo struct{}

func NewTodo(deps lazeltool.Deps) (*Todo, error) { return &Todo{}, nil }

// Add adds a task.
//
//lazel:tool name=todo_add
func (t *Todo) Add(ctx context.Context, in AddInput) (Task, error) { return Task{}, nil }

// List lists tasks.
//
//lazel:tool name=todo_list
func (t *Todo) List(ctx context.Context, in ListInput) ([]Task, error) { return nil, nil }

// Delete deletes a task.
//
//lazel:tool name=todo_delete
func (t *Todo) Delete(ctx context.Context, in DeleteInput) (struct{}, error) { return struct{}{}, nil }
`,
	})
	out, err := generate(fset, files, "todo")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	got := string(out)
	lazelToolsIdx := strings.Index(got, "func LazelTools")
	cleanupIdx := strings.Index(got, "func LazelCleanup")
	if lazelToolsIdx < 0 || cleanupIdx < 0 {
		t.Fatalf("expected LazelTools and LazelCleanup:\n%s", got)
	}
	if count := strings.Count(got[lazelToolsIdx:cleanupIdx], "NewTodo(deps)"); count != 1 {
		t.Fatalf("NewTodo called %d times in LazelTools, want exactly 1:\n%s", count, got)
	}
	for _, want := range []string{
		"todo, err := NewTodo(deps)",
		"todo.Add)",
		"todo.List)",
		"todo.Delete)",
		"func LazelCleanup(ctx context.Context) error",
		`for _, name := range []string{"Todo"}`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("generated code missing %q:\n%s", want, got)
		}
	}
}

func TestGenerateAlwaysEmitsCleanup(t *testing.T) {
	fset, files := parseSources(t, map[string]string{
		"tools.go": `package demo

import "context"

type In struct{}
type Out struct{}
// Ping pings.
//
//lazel:tool
func Ping(ctx context.Context, in In) (Out, error) { return Out{}, nil }
`,
	})
	out, err := generate(fset, files, "demo")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	got := string(out)
	if !strings.Contains(got, "func LazelCleanup(ctx context.Context) error") {
		t.Fatalf("LazelCleanup missing:\n%s", got)
	}
}

func TestManualLazelToolsFallback(t *testing.T) {
	fset, files := parseSources(t, map[string]string{
		"tools.go": `package demo

import "github.com/mrdan4es/lazel-agents/runtime/lazeltool"

func LazelTools(deps lazeltool.Deps) ([]lazeltool.Tool, error) {
	return nil, nil
}
`,
	})
	out, err := generate(fset, files, "demo")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if strings.Contains(string(out), "func LazelTools") {
		t.Fatalf("generator must not duplicate manual LazelTools:\n%s", out)
	}
}

func TestGenerateRejectsInvalidDeclarations(t *testing.T) {
	cases := map[string]string{
		"duplicate names": `package demo
import "context"
type In struct{}
type Out struct{}
// One does a thing.
//lazel:tool name=dup
func One(ctx context.Context, in In) (Out, error) { return Out{}, nil }
// Two does a thing.
//lazel:tool name=dup
func Two(ctx context.Context, in In) (Out, error) { return Out{}, nil }
`,
		"bad signature": `package demo
import "context"
type In struct{}
type Out struct{}
// Bad does a thing.
//lazel:tool
func Bad(ctx context.Context, in In) (Out, error, error) { return Out{}, nil, nil }
`,
		"missing doc": `package demo
import "context"
type In struct{}
type Out struct{}
//lazel:tool
func NoDoc(ctx context.Context, in In) (Out, error) { return Out{}, nil }
`,
		"method without constructor": `package demo
import "context"
type In struct{}
type Out struct{}
type S struct{}
// One does a thing.
//lazel:tool
func (s *S) One(ctx context.Context, in In) (Out, error) { return Out{}, nil }
`,
		"method with value receiver": `package demo
import (
	"context"
	"github.com/mrdan4es/lazel-agents/runtime/lazeltool"
)
type In struct{}
type Out struct{}
type S struct{}
func NewS(deps lazeltool.Deps) (*S, error) { return &S{}, nil }
// One does a thing.
//lazel:tool
func (s S) One(ctx context.Context, in In) (Out, error) { return Out{}, nil }
`,
		"manual conflict": `package demo
import "context"
import "github.com/mrdan4es/lazel-agents/runtime/lazeltool"
type In struct{}
type Out struct{}
func LazelTools(deps lazeltool.Deps) ([]lazeltool.Tool, error) { return nil, nil }
// One does a thing.
//lazel:tool
func One(ctx context.Context, in In) (Out, error) { return Out{}, nil }
`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			fset, files := parseSources(t, map[string]string{"tools.go": src})
			if _, err := generate(fset, files, "demo"); err == nil {
				t.Fatal("expected generation error")
			}
		})
	}
}
