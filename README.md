<p align="center">
  <img src="docs/assets/mascot.png" alt="Lazel mascot" width="96">
</p>

<p align="center">
  <img src="docs/assets/logo.png" alt="lazel-agents — AI agents with Bazel" width="720">
</p>

<h1 align="center">lazel-agents</h1>

<p align="center">
  <b>Build AI agents like software.</b><br>
  A Bazel-native build system for declarative AI agent development.
</p>

<p align="center">
  Define agents in Starlark. Implement tools in Go. Build reproducible binaries and deployable OCI images.<br>
  Bazel-native. Go-powered. ADK-backed.
</p>

---

## What is Lazel?

Building an AI agent usually means writing the same infrastructure over and over: model setup,
tool registration, configuration loading, HTTP API, streaming, logging, graceful shutdown and
container packaging. That boilerplate has nothing to do with the agent's actual purpose.

**Lazel turns an agent into a normal Bazel target.** You describe the agent declaratively in
`BUILD.bazel`, implement tools as ordinary typed Go functions or methods, and Lazel generates the
bootstrap, tool registry and configuration — then builds a self-contained Go service and a
distroless/static OCI image.

| Problem | Lazel solution |
| --- | --- |
| Agent infrastructure is rewritten for every project | Built-in runtime: HTTP/SSE, config, logging, lifecycle |
| Tool registration is manual and error-prone | `//lazel:tool` directives generate the registry |
| Agent config is scattered across code and env | Layered configuration: defaults → file → env → flags |
| Agents need shared services, storage and custom transports | `lazel_plugin()` SPI: service registry, lifecycle hooks, routes, sessions |
| Tools lack trusted request context and structured side effects | Per-run context (`RequestFromContext`) and run artifacts |
| Packaging agents is ad-hoc | Repeatable `:agent` and `:agent_image` Bazel targets |
| Testing an agent in a browser needs extra tooling | Opt-in embedded chat UI (`web_ui = True`, assistant-ui) |
| Builds depend on local tooling and mutable images | Bazel build graph, pinned toolchain and base image digest |

Lazel does not replace Google ADK. It makes ADK part of a reproducible build-and-deploy workflow.

## Quick example

An agent is described in one small file:

```python
# BUILD.bazel
load("@lazel_agents//:defs.bzl", "lazel_agent", "lazel_tool")

lazel_tool(
    name = "search",
    library = "//agents/researcher/tools/search:search_lib",
)

lazel_agent(
    name = "researcher",
    description = "AI research assistant",
    model = "openai/<your-model>",
    instruction = "You are a research assistant.",
    tools = [":search"],
    web_ui = True,  # optional: serve a browser chat UI on GET /
)
```

The tool itself is ordinary Go code with a `//lazel:tool` directive:

```go
// Search searches the web for relevant information.
//
//lazel:tool
func Search(
    ctx context.Context,
    in SearchInput,
) (SearchOutput, error) {
    return searchClient.Search(ctx, in.Query)
}
```

Build, run and package it with Bazel:

```bash
# Build the agent binary
bazel build //agents/researcher:researcher

# Run locally
bazel run //agents/researcher:researcher

# Build a deployable OCI image (distroless/static, linux/amd64, non-root)
bazel build //agents/researcher:researcher_image
```

Ready-to-run examples live in [`examples/todo-agent`](examples/todo-agent) (stateful in-memory tools)
and [`examples/weather-agent`](examples/weather-agent) (real Open-Meteo API integration); each has
its own README. Each example is a standalone bzlmod module and Go module with its own
`MODULE.bazel`/`go.mod` (pointing to this checkout via `local_path_override`/`replace`), so it can be
built and copied on its own: `cd examples/todo-agent && bazel build //:todo_agent`.

## What you get

From Go code to a deployable agent:

1. **Define** — describe agent behavior, model, tools and configuration in Starlark.
2. **Implement** — write typed Go functions or methods for tools.
3. **Generate** — Lazel generates bootstrap code, tool registry and configuration defaults.
4. **Build** — Bazel builds a reproducible, self-contained Go executable.
5. **Deploy** — produce an OCI image with a pinned base image, `/agent` entrypoint and non-root user.

The result is a small HTTP service, not just a library:

```bash
# Start the agent (example with a local OpenAI-compatible LLM endpoint)
LAZEL_MODEL_BASE_URL=http://127.0.0.1:18081/v1 \
LAZEL_MODEL_NAME=openai/<your-model> \
LAZEL_MODEL_API_KEY=... \
bazel run //:todo_agent   # from examples/todo-agent
```

```bash
curl -sS http://127.0.0.1:8080/healthz
# {"status":"ok"}

curl -sS http://127.0.0.1:8080/metadata
# {"schema_version":"v1","name":"todo_agent","description":"...","model":"..."}

curl -sS -X POST http://127.0.0.1:8080/v1/run \
  -H 'Content-Type: application/json' \
  -d '{"input":"Add buy milk","metadata":{"chat_id":"42"}}'
# {"session_id":"s_...","output":"Task added: ...","artifacts":{...}}
```

Streaming is available via `POST /v1/stream` (SSE `delta` / `done` / `error`); the `done` event
also carries run artifacts when tools produced any. Authentication is pluggable via
`auth.enabled`/Bearer tokens or a custom `auth.Authenticator`.

### Browser chat UI (`web_ui = True`)

With `web_ui = True`, start the agent and open the printed link (`web UI available at ...`, e.g.
<http://127.0.0.1:8080/>) to chat with the agent in a browser. The UI is built on
[assistant-ui](https://www.assistant-ui.com/) (MIT) with a dark theme, a session sidebar, markdown,
an action bar and collapsible tool-call rows (`Used tool: <name>`).

<p align="center">
  <img src="docs/assets/webui.png" alt="Lazel browser chat UI with a todo_agent tool call" width="900">
</p>

Sessions are listed and restored through `/v1/sessions` on top of the runtime's ADK session service
(in memory by default, or a persistent service provided by a plugin). Streaming responses come from
`POST /v1/stream`, which emits `delta`, `tool_call`, `tool_result`, `done` and `error` SSE events.
Static assets are embedded into the agent binary; when API authentication is enabled the UI asks for
a bearer token while API endpoints stay protected.

## Why Lazel?

| Capability | Plain Google ADK | Lazel |
| --- | --- | --- |
| Agent definition | Go code | Declarative Starlark |
| Tool wiring | Manual Go registration | `lazel_tool()` Bazel targets |
| Tool metadata | Manual | GoDoc + `//lazel:tool` AST generation |
| Configuration | Your own convention | Layered config (`defaults → file → env → flags`) |
| Build | Your own scripts | Bazel build graph |
| OCI packaging | DIY Dockerfile | Built-in `:<agent>_image` target |
| Reproducible builds | Configure separately | Bazel + pinned base image digest |

## How it works

```text
BUILD.bazel (lazel_agent, lazel_tool, lazel_plugin)
        │
        ▼
Starlark analysis + AST tool generation
        │
        ▼
Go bootstrap + tool/plugin registries + embedded config
        │
        ▼
Go runtime (HTTP/SSE, plugins/routes, run context, config, logging, ADK v2, Fx lifecycle)
        │
        ▼
Bazel artifacts: binary, descriptor, config, OCI image
```

## Tool development

Tools are plain typed Go functions — or methods on a struct for stateful tool sets. Mark them with
`//lazel:tool`; `lazel_tool()` scans the library at build time and generates `LazelTools`.

```go
// Add adds a new task to the user's todo list.
//
//lazel:tool name=todo_add
func (t *Todo) Add(ctx context.Context, in AddInput) (Task, error) {
    return t.add(in.Title)
}
```

The generator derives the tool name from the function (`SearchDocs` → `search_docs`), takes the
description from GoDoc, and supports optional `*Config` parameters. For method tools it calls
`New<Type>(deps lazeltool.Deps) (*<Type>, error)` once per receiver type and reuses that instance
for all methods. On shutdown the same instance is cleaned up: if it implements
`OnStop(context.Context) error` and/or `io.Closer`, those methods are called in reverse order.

Full rules — naming, signatures, constructors, validation and manual `LazelTools` fallback — are in
[`docs/api.md`](docs/api.md).

## Plugins, services and run context

Agents that need a database, shared domain services, custom HTTP transports or persistent sessions
can add plugins. Plugins are constructed before tools, can provide shared services, register
lifecycle hooks and mount extra HTTP routes:

```python
load("@lazel_agents//:defs.bzl", "lazel_agent", "lazel_plugin", "lazel_tool")

lazel_plugin(
    name = "core",
    library = "//plugins/core:core_lib",
)

lazel_agent(
    name = "assistant",
    model = "openai/<your-model>",
    instruction = "You are a helpful assistant.",
    tools = [":search"],
    plugins = [":core"],
)
```

```go
// Plugin entrypoint: config is read from plugins.core.*.
func LazelPlugin(deps lazelplugin.Deps) (lazelplugin.Plugin, error) {
    if err := lazeltool.Provide(deps, "db", pool); err != nil {
        return nil, err
    }
    if err := lazeltool.OnStart(deps, func(ctx context.Context) error {
        return pool.Ping(ctx)
    }); err != nil {
        return nil, err
    }
    return &Plugin{}, nil
}

// Inside a tool: read trusted per-run context and emit structured artifacts.
func Search(ctx context.Context, in SearchInput) (SearchOutput, error) {
    rc, ok := lazeltool.RequestFromContext(ctx)
    if !ok {
        return SearchOutput{}, errors.New("missing run context")
    }
    _ = lazeltool.AppendArtifact(ctx, "proposals", map[string]any{"id": "p1"})
    // rc.Principal, rc.SessionID, rc.Metadata
    return runSearch(ctx, rc.Principal, in.Query)
}
```

Plugins can also expose routes via `Plugin.Routes(runner)` (`Route{Method, Pattern, Handler, Public}`),
provide a custom ADK `session.Service` via `lazeltool.ProvideSession`, and implement optional
`OnStart`/`OnStop`/`Close`. See [`docs/api.md`](docs/api.md) for the full plugin, service registry,
run-context and artifact contracts.

## Features

- Declarative agent definitions with `lazel_agent()` and `lazel_tool()`.
- AST-based tool registry generation from `//lazel:tool` directives (stateless functions and
  stateful method sets with constructors).
- Layered configuration: embedded defaults → file → env (`<PREFIX>_*`, prefix configurable via
  `env_prefix`) → flags.
- Generated bootstrap, descriptor and embedded configuration defaults.
- Plugins (`lazel_plugin()`): shared service registry (`lazeltool.Provide`/`Resolve`), lifecycle
  hooks (`OnStart`/`OnStop`/`Close`), extra HTTP routes and optional custom session storage; plugin
  config under `plugins.<name>.*`.
- Per-run context (`lazeltool.RequestFromContext`) with trusted principal/metadata and structured
  run artifacts, plus typed `runcontext.Key[T]` / `ArtifactKey[T]` APIs returned through `/v1/run`
  and SSE `done`.
- Typed service keys (`lazelservice.Key[T]`), typed `lazeltool.LoadConfig[T]` with validation and
  embedded per-tool/per-plugin `config_defaults`.
- Per-session serialization of concurrent runs and `ResetSession` support.
- HTTP API: `POST /v1/run`, `POST /v1/stream` (SSE `delta`/`tool_call`/`tool_result`/`done`/`error`),
  `GET /healthz`, `GET /readyz`, `GET /metadata`, sessions CRUD/history under `/v1/sessions`, plus
  plugin routes.
- Opt-in embedded browser chat UI (`lazel_agent(web_ui = True)`): assistant-ui frontend served on
  `GET /` with session sidebar, tool-call cards and persisted session history.
- Pluggable HTTP API authentication with a built-in Bearer token authenticator (`auth.enabled`,
  `auth.tokens`, `LAZEL_AUTH_*`); custom implementations via `auth.Authenticator`.
- Structured logging (`zerolog`) without secrets, graceful shutdown on SIGTERM/SIGINT.
- Model/tool call limits, tool timeouts, result size limits and panic recovery.
- OCI image target: pinned `distroless/static` base, non-root `65532`, `/agent` entrypoint, tarball
  target and build-time secret validation.
- Reproducible Bazel builds with `rules_go`, `rules_oci` and `rules_pkg`.

## Using Lazel in your project

Lazel is consumed as a bzlmod module. Pick the revision you want (use a commit sha; `git_override` does not accept refs/tags for the `commit` attribute):

```python
# MODULE.bazel in your repository
module(name = "my_agents")

bazel_dep(name = "lazel_agents", version = "0.4.1")
git_override(
    module_name = "lazel_agents",
    remote = "https://github.com/MrDan4es/lazel-agents.git",
    commit = "<commit-sha>",
)
```

Then import the public API in your `BUILD.bazel`:

```python
load("@lazel_agents//:defs.bzl", "lazel_agent", "lazel_plugin", "lazel_tool")
```

`git_override` is the only Bazel setup step: the module brings its own `rules_go`, `rules_oci`,
`rules_pkg` and distroless base image pin. Go code imports the runtime as
`github.com/mrdan4es/lazel-agents/runtime/...`; for standalone Go modules (outside Bazel) use
`go get github.com/mrdan4es/lazel-agents/runtime@v0.4.1` (the module has its own `go.mod` in
`runtime/`, so Go expects a `runtime/v0.4.1` tag).

## Getting started

Requirements:

- Bazel 9 + bzlmod
- Go toolchain (version pinned by the module)
- `rules_go`, `rules_oci`, `rules_pkg`
- An OpenAI-compatible LLM endpoint (or the mock LLM in `tests/e2e/mock_llm.py` for local testing)

1. Load model settings from your environment. The runtime reads `LAZEL_MODEL_*` variables:

   ```bash
   set -a
   source ./.env
   set +a

   export LAZEL_MODEL_API_KEY="$MODEL_API_KEY"
   export LAZEL_MODEL_BASE_URL="$MODEL_BASE_URL"
   export LAZEL_MODEL_NAME="$MODEL_NAME"
   ```

2. Run an example:

   ```bash
   cd examples/todo-agent && bazel run //:todo_agent
   ```

3. Call it:

   ```bash
   curl -sS http://127.0.0.1:8080/healthz
   curl -sS -X POST http://127.0.0.1:8080/v1/run \
     -H 'Content-Type: application/json' \
     -d '{"input":"Add buy milk"}'
   ```

4. Build the image:

   ```bash
   cd examples/todo-agent
   bazel build //:todo_agent_image
   bazel build //:todo_agent_image_tarball
   ```

See [`docs/getting-started.md`](docs/getting-started.md) for configuration, the mock LLM and
container usage.

## Project status

Early development (`v0.4.1`, design v0.9). The Starlark rules, Go runtime, AST tool generator,
plugins/service registry/lifecycle, per-run context and artifacts, custom sessions, examples and
OCI image target are implemented and covered by tests; metrics/telemetry, proxy-aware HTTP
configuration and production hardening are still ahead. APIs may change before 1.0. `v0.4.1`
adds a responsive mobile layout for the embedded chat UI (off-canvas session sidebar on narrow
screens) on top of the `v0.4.0` web UI, tool-call/tool-result SSE events and `/v1/sessions`.

## Documentation

- [Getting started](docs/getting-started.md)
- [Tools and API reference](docs/api.md)
- [Design document](lazel-agents-design.md)
- [AGENTS.md](AGENTS.md) — guide for developers and AI agents working on this repository

## License

MIT — see [LICENSE](LICENSE).
