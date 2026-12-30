# Weather agent

A **lazel-agents** example with a real API integration: a weather assistant whose `get_weather` tool
calls the public [Open-Meteo](https://open-meteo.com/) API (geocoding + current weather). No API key
is required for the tool itself; only an OpenAI-compatible LLM endpoint is needed for the agent
loop.

## What is here

- `MODULE.bazel`, `go.mod` — the example is its own Bazel (bzlmod) and Go module. It consumes
  `lazel_agents` through `local_path_override` to `../..` (replace with the `git_override` from the
  main README if you copy the example into another repository) and `lazel-agents/runtime` through
  a `replace` to `../../runtime`.
- `BUILD.bazel` — `lazel_agent(name = "weather_agent")` and `lazel_tool(name = "weather")`.
- `tools/weather/tools.go` — the `//lazel:tool` method; `tools/weather/client.go` — the Open-Meteo
  HTTP client.
- `config.yml` — runtime configuration defaults (HTTP, model, limits, logger).
- `tools/weather/defaults.yml` — Open-Meteo URLs and timeout for `tools.weather.*`.

## Run

From this directory run the agent with an OpenAI-compatible model endpoint:

```bash
LAZEL_MODEL_BASE_URL=https://api.openai.com/v1 \
LAZEL_MODEL_NAME=openai/<your-model> \
LAZEL_MODEL_API_KEY=... \
bazel run //:weather_agent
```

The tool calls Open-Meteo over the network; ask it via the HTTP API:

```bash
curl -sS -X POST http://127.0.0.1:8080/v1/run \
  -H 'Content-Type: application/json' \
  -d '{"input":"What is the weather in Berlin?"}'
```

This example does not enable the browser UI by default — add `web_ui = True` to `lazel_agent()` in
`BUILD.bazel` to also serve the chat UI on `GET /`.

## Build and test

```bash
bazel build //:weather_agent
bazel build //:weather_agent_image
bazel test //...
go test ./...   # tool unit tests outside Bazel (uses a local httptest server)
```

The OCI image is `linux/amd64`, `distroless/static`, runs as non-root `65532` and uses `/agent` as
the entrypoint.
