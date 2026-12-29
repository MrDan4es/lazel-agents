<p align="center">
  <img src="docs/assets/logo.png" alt="lazel-agents — AI agents with Bazel" width="720">
</p>

<p align="center">
  <b>Describe agents. Build agents. Ship agents.</b>
</p>

<p align="center">
  <i>Bazel Lazy Agents</i> — a set of Bazel rules and a Go runtime for declarative definition, build and packaging of AI agents.
</p>

---

## What is it?

`lazel-agents` is an **Agent Build System**, not yet another agent framework. You describe an agent in
`BUILD.bazel`: name and description, model, system prompt, tool list and behavior settings.
`lazel-agents` wires your Go code into Google ADK v2, generates the bootstrap code and default
configuration, and builds the executable binary and the OCI image.

You do not have to write the agent infrastructure by hand every time: ADK initialization, HTTP API,
streaming, configuration, logging, health checks, graceful shutdown and container packaging.

- **Bazel** — build graph, reproducibility and artifacts.
- **Starlark** — declarative description and composition.
- **Go** — tool business logic and runtime.
- **Google ADK v2** — the core agent construction and execution machinery.

## Example

```python
load("@lazel_agents//:defs.bzl", "lazel_agent", "lazel_tool")

lazel_tool(
    name = "search",
    library = "//agents/researcher/tools/search:search_lib",
    config_defaults = "//agents/researcher/tools/search:defaults.yml",
)

lazel_agent(
    name = "researcher",
    description = "Research assistant",
    model = "openai/Qwen4-35B-A3B",
    instruction = "You are a research assistant.",
    tools = [
        ":search",
    ],
    config_defaults = "config.yml",
)
```

```bash
# Build the agent binary
bazel build //agents/researcher:researcher

# Run locally (env and flags work as usual for Go)
bazel run //agents/researcher:researcher -- -c ./config.yml

# Build the OCI image (distroless/static)
bazel build //agents/researcher:researcher_image
```

A tool is a plain typed Go function in a user `go_library`:

```go
func LazelTools(deps lazeltool.Deps) ([]lazeltool.Tool, error) {
    return []lazeltool.Tool{
        lazeltool.Func("search_docs", "Search documents by query",
            func(ctx context.Context, in SearchInput) (SearchOutput, error) {
                return client.Search(ctx, in.Query)
            }),
    }, nil
}
```

Or with a typed configuration loaded via `deps.LoadConfig`:

```go
func LazelTools(deps lazeltool.Deps) ([]lazeltool.Tool, error) {
    tool, err := lazeltool.FuncWithConfig(deps, "search", "search_docs", "Search documents",
        func(ctx context.Context, in SearchInput, cfg *Config) (SearchOutput, error) {
            return client(cfg.Endpoint).Search(ctx, in.Query)
        })
    if err != nil {
        return nil, err
    }
    return []lazeltool.Tool{tool}, nil
}
```

## Features

- Compact declarative Starlark API: `lazel_agent()`, `lazel_tool()`.
- User tools are Go functions with no direct dependency on the Google ADK API.
- Automatic tools integration with ADK and JSON Schema generation from typed structs
  (`functiontool`).
- Self-contained Go binary and OCI image (minimal base image).
- Standard HTTP API: `POST /v1/run`, `POST /v1/stream` (SSE `delta`/`done`/`error`), `GET /healthz`,
  `GET /readyz`, `GET /metadata`.
- Layered configuration: embedded defaults → file (`-c`) → env (`LAZEL_*`, prefix configurable
  via `env_prefix`) → flags.
- Structured logs (`zerolog`/`zlog`) without secrets, graceful shutdown on SIGTERM/SIGINT.
- Model/tool call limits, timeouts, result size limits and tool error policy.
- Ready-made targets: `:<agent>` (binary), `:<agent>_image`, `:<agent>_image_tarball`,
  `:<agent>_image_load`, `:<agent>_descriptor`, `:<agent>_config`.

## Status

The project is under active development (design v0.8). The Starlark rules, the Go runtime
(config, tools, ADK integration, HTTP API, SSE streaming, Fx lifecycle), examples
(`examples/hello-agent`, `examples/todo-agent`) and the OCI image target (distroless/static
pinned by digest, non-root user, tarball, build-time secret validation) are implemented;
metrics/telemetry are next.

See [`lazel-agents-design.md`](lazel-agents-design.md) for the full design and
[`AGENTS.md`](AGENTS.md) for the developer/AI-agent guide.

## Requirements

- Bazel + bzlmod
- Go (version pinned by the toolchain)
- `rules_go`, `rules_oci`, `rules_pkg`
- Google ADK v2 (`google.golang.org/adk/v2`)

## Repository layout

```text
lazel-agents/
├── docs/                     # design.md, getting-started.md, api.md, assets/
├── starlark/                 # public Starlark macros and internal rules
├── runtime/                  # Go runtime (lazeltool, config, agent, server, ...)
├── tools/                    # utilities (build-time validator — later)
├── examples/                 # hello-agent, todo-agent
└── tests/                    # starlark, runtime, integration
```

## Documentation

- [Design document](lazel-agents-design.md) — architecture, API, plan and open questions.

## License

TBD.
