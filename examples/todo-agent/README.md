# Todo agent

A minimal **lazel-agents** example: a todo-list assistant with four stateful in-memory tools
(`todo_add`, `todo_list`, `todo_done`, `todo_delete`) and the embedded browser chat UI enabled.

No database or API key for tools is required; only an OpenAI-compatible LLM endpoint is needed for
the agent loop.

## What is here

- `MODULE.bazel`, `go.mod` — the example is its own Bazel (bzlmod) and Go module. It consumes
  `lazel_agents` through `local_path_override` to `../..` (replace with the `git_override` from the
  main README if you copy the example into another repository) and `lazel-agents/runtime` through
  a `replace` to `../../runtime`.
- `BUILD.bazel` — `lazel_agent(name = "todo_agent", ..., web_ui = True)` and `lazel_tool(name = "todo")`.
- `tools/todo/tools.go` — tool methods marked with `//lazel:tool`; `tools/todo/store.go` — the
  in-memory store.
- `config.yml` — runtime configuration defaults (HTTP, model, limits, logger).
- `tools/todo/defaults.yml` — default values for `tools.todo.*` (`max_items`).

## Run with the local mock LLM

From the repository root, start the mock LLM:

```bash
python3 tests/e2e/mock_llm.py 18081
```

Then from this directory run the agent:

```bash
LAZEL_MODEL_BASE_URL=http://127.0.0.1:18081/v1 \
LAZEL_MODEL_NAME=openai/mock \
bazel run //:todo_agent
```

Open the browser chat UI at <http://127.0.0.1:8080/> (the URL is printed on startup) and type
`Add buy milk`. The response includes a collapsible `Used tool: todo_add` row with arguments and
result.

Without the UI you can call the HTTP API directly:

```bash
curl -sS -X POST http://127.0.0.1:8080/v1/run \
  -H 'Content-Type: application/json' \
  -d '{"input":"Add buy milk"}'

curl -N -sS -X POST http://127.0.0.1:8080/v1/stream \
  -H 'Content-Type: application/json' \
  -d '{"input":"List tasks"}'
```

## Run with a real model

```bash
LAZEL_MODEL_BASE_URL=https://api.openai.com/v1 \
LAZEL_MODEL_NAME=openai/<your-model> \
LAZEL_MODEL_API_KEY=... \
bazel run //:todo_agent
```

## Build and test

```bash
bazel build //:todo_agent
bazel build //:todo_agent_image
bazel test //...
go test ./...   # tool unit tests outside Bazel
```

The OCI image is `linux/amd64`, `distroless/static`, runs as non-root `65532` and uses `/agent` as
the entrypoint.
