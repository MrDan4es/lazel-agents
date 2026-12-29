# Getting started

## Adding to an existing project

Add the module to your `MODULE.bazel`:

```python
bazel_dep(name = "lazel_agents", version = "0.2.0")
git_override(
    module_name = "lazel_agents",
    remote = "https://github.com/MrDan4es/lazel-agents.git",
    commit = "<commit-sha>",
)
```

Then in a `BUILD.bazel`:

```python
load("@lazel_agents//:defs.bzl", "lazel_agent", "lazel_tool")
```

No additional Bazel repositories or toolchain setup is required. For Go-only consumers, the runtime
is a separate Go module (`github.com/mrdan4es/lazel-agents/runtime`, `go.mod` lives in `runtime/`), so
the corresponding Go tag is `runtime/v0.2.0`.

## Requirements

- Bazel 9 with bzlmod
- Go toolchain pinned by `MODULE.bazel`
- `rules_go`, `rules_oci`, `rules_pkg` (resolved automatically by Bazel)
- An OpenAI-compatible LLM endpoint, or the local mock LLM for development

## Environment

The runtime reads model settings from `<PREFIX>_MODEL_*` (default prefix `LAZEL`). If your
`.env` uses `MODEL_API_KEY`, `MODEL_BASE_URL`, `MODEL_NAME`, map them:

```bash
set -a
source ./.env
set +a

export LAZEL_MODEL_API_KEY="$MODEL_API_KEY"
export LAZEL_MODEL_BASE_URL="$MODEL_BASE_URL"
export LAZEL_MODEL_NAME="$MODEL_NAME"
```

`LAZEL_MODEL_BASE_URL` must point to an OpenAI-compatible API root (for example
`http://127.0.0.1:18081/v1` for the mock).

## Local mock LLM (no API key)

Terminal 1:

```bash
python3 tests/e2e/mock_llm.py 18081
```

Terminal 2:

```bash
LAZEL_HTTP_LISTEN_ADDR=:18080 \
LAZEL_MODEL_BASE_URL=http://127.0.0.1:18081/v1 \
LAZEL_MODEL_NAME=openai/mock \
bazel run //examples/todo-agent:todo_agent
```

## Call the agent

```bash
curl -sS http://127.0.0.1:18080/healthz
curl -sS http://127.0.0.1:18080/readyz
curl -sS http://127.0.0.1:18080/metadata

curl -sS -X POST http://127.0.0.1:18080/v1/run \
  -H 'Content-Type: application/json' \
  -d '{"input":"Add buy milk","session_id":"demo"}'

curl -N -sS -X POST http://127.0.0.1:18080/v1/stream \
  -H 'Content-Type: application/json' \
  -d '{"input":"Add buy milk","session_id":"demo2"}'
```

Reuse the same `session_id` for a multi-turn conversation. `/v1/stream` emits `delta` events and a
final `done` event with the session id (and `artifacts` when tools produced them). Plugins can add
shared services, lifecycle hooks and extra HTTP routes; see [api.md](api.md).

## Weather example (real API)

`examples/weather-agent` calls Open-Meteo (geocoding + current weather, no API key required for the
tool itself) and needs a model endpoint for the agent loop:

```bash
LAZEL_MODEL_BASE_URL=... \
LAZEL_MODEL_NAME=openai/<your-model> \
LAZEL_MODEL_API_KEY=... \
bazel run //examples/weather-agent:weather_agent
```

## OCI image

```bash
bazel build //examples/todo-agent:todo_agent_image
bazel build //examples/todo-agent:todo_agent_image_tarball
```

Load and run:

```bash
docker load -i bazel-bin/examples/todo-agent/todo_agent_image_load/tarball.tar
docker run --rm --network host \
  -e LAZEL_MODEL_BASE_URL=http://127.0.0.1:18081/v1 \
  -e LAZEL_MODEL_NAME=openai/mock \
  todo_agent:latest
```

The image is `linux/amd64`, `distroless/static`, runs as user `65532`, and uses `/agent` as the
entrypoint. The same targets are generated for every `lazel_agent()` (`:<name>_image`,
`:<name>_image_tarball`, `:<name>_image_load`).

## Tests

```bash
bazel test //runtime/... //examples/... //tools/...
```
