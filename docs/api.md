# Tools and API reference

This document complements the README with the rules of the `//lazel:tool` generator and the
`lazel_tool()` / `lazel_agent()` Starlark API.

## `lazel_agent()`

```python
lazel_agent(
    name = "researcher",
    description = "AI research assistant",
    model = "openai/<your-model>",
    instruction = "You are a research assistant.",
    tools = [":search"],
    config_defaults = "config.yml",
    env_prefix = None,
    visibility = None,
)
```

Creates the targets:

- `:<name>` — agent binary for `bazel build` / `bazel run`;
- `:<name>_image` — OCI image (`distroless/static`, `linux/amd64`, non-root `65532`,
  entrypoint `/agent`, OCI labels);
- `:<name>_image_tarball` — docker/podman-loadable tarball (`oci_load` output group);
- `:<name>_image_load` — runnable `oci_load` target;
- `:<name>_descriptor` — generated declarative JSON descriptor;
- `:<name>_bootstrap_lib` / `:<name>` — generated bootstrap and compiled binary.

`instruction` and `instruction_src` are mutually exclusive and one of them is required.

## `lazel_tool()`

```python
lazel_tool(
    name = "todo",
    library = "//examples/todo-agent/tools/todo:todo_lib",
    config_defaults = "//examples/todo-agent/tools/todo:defaults.yml",
)
```

`name` is also the configuration namespace `tools.<name>`. The user `go_library` may:

- export a manual `func LazelTools(deps lazeltool.Deps) ([]lazeltool.Tool, error)`, or
- mark functions/methods with `//lazel:tool`; the generator then creates `LazelTools` in the same Go
  package by compiling the generated file together with the user library via `embed`.

## `//lazel:tool` directive

```go
// SearchDocs searches documents by a natural language query.
//
// It returns matching documents from the configured search endpoint.
//
//lazel:tool
func SearchDocs(
    ctx context.Context,
    in SearchInput,
    cfg *Config,
) (SearchOutput, error) {
    ...
}
```

- **Name:** `SearchDocs` → `search_docs`. Override with `//lazel:tool name=search`.
- **Description:** the GoDoc comment excluding directive lines; required and must be non-empty.
- **Config:** presence of a `*Config` parameter selects `lazeltool.FuncWithConfig`, which loads
  `tools.<lazel_tool name>` config; otherwise `lazeltool.Func` is used.

Supported signatures:

```go
func(context.Context, In) (Out, error)
func(context.Context, In, *Config) (Out, error)
```

### Stateful tools: methods and constructors

Methods on a pointer receiver are grouped by receiver type. The generator expects one constructor
per type:

```go
func NewTodo(deps lazeltool.Deps) (*Todo, error)
```

It calls the constructor once for the type and passes method values to `lazeltool.Func` /
`FuncWithConfig`:

```go
func LazelTools(deps lazeltool.Deps) ([]lazeltool.Tool, error) {
    todo, err := NewTodo(deps)
    if err != nil {
        return nil, err
    }
    tool0, err := lazeltool.Func("todo_add", "...", todo.Add)
    if err != nil {
        return nil, err
    }
    tool1, err := lazeltool.Func("todo_list", "...", todo.List)
    if err != nil {
        return nil, err
    }
    return []lazeltool.Tool{tool0, tool1}, nil
}
```

### Validation

The generator fails the build on:

- duplicate tool names;
- missing or empty GoDoc;
- unsupported signatures (wrong parameter count, non-`context.Context` first parameter,
  non-`*Config` third parameter, variadic arguments, wrong return types);
- generic functions;
- value-receiver methods;
- methods without a matching `New<Type>(deps lazeltool.Deps) (*<Type>, error)` constructor;
- a manual `LazelTools` function in a package that also has `//lazel:tool` directives.

### Manual fallback

A `go_library` without `//lazel:tool` directives may export `LazelTools` manually:

```go
func LazelTools(deps lazeltool.Deps) ([]lazeltool.Tool, error) {
    tool, err := lazeltool.FuncWithConfig(deps, "search", "search_docs", "Search documents",
        func(ctx context.Context, in SearchInput, cfg *Config) (SearchOutput, error) {
            return searchClient(cfg.Endpoint).Search(ctx, in.Query)
        })
    if err != nil {
        return nil, err
    }
    return []lazeltool.Tool{tool}, nil
}
```

## Runtime HTTP API

- `POST /v1/run` — `{"input":"...","session_id":"..."}` → `{"session_id":"...","output":"..."}`
- `POST /v1/stream` — same request, SSE events `delta`, `done`, `error`
- `GET /healthz` — liveness
- `GET /readyz` — readiness
- `GET /metadata` — agent name, description and model

## Configuration

Layered: embedded defaults → file (`-c`/`--config`) → env (`<PREFIX>_*`, default prefix `LAZEL`,
configurable via `env_prefix`) → flags. Secret fields (`model.api_key`) are excluded from logs
(`json:"-"`).
