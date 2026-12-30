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
    web_ui = False,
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

`web_ui = True` embeds the browser chat UI (assistant-ui, see [`../webui/README.md`](../webui/README.md))
into the binary and serves it on `GET /`. The flag is recorded in `:<name>_descriptor` and defaults
to `False`.

## `lazel_tool()`

```python
lazel_tool(
    name = "todo",
    library = "//examples/todo-agent/tools/todo",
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

Load typed tool config once in the constructor and keep tool methods as `(ctx, In)` — this keeps
defaults/validation out of the handler body (methods with a `*Config` parameter are still supported
via `FuncWithConfig`):

```go
func NewWeather(deps lazeltool.Deps) (*Weather, error) {
    cfg, err := lazeltool.LoadConfig[Config](deps)
    if err != nil {
        return nil, err
    }
    return &Weather{client: NewClient(cfg.GeocodingURL, cfg.ForecastURL, cfg.Timeout)}, nil
}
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

The generator also emits `LazelCleanup(ctx context.Context) error`, which the runtime registers
on shutdown (Fx `OnStop`). If the receiver type implements `OnStop(context.Context) error`
and/or `io.Closer`, those methods are invoked in reverse creation order on the same instance the
tools use. Function-only packages get a no-op `LazelCleanup`.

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

- `POST /v1/run` — `{"input":"...","session_id":"...","metadata":{"k":"v"}}` →
  `{"session_id":"...","output":"...","artifacts":{...}}`
- `POST /v1/stream` — same request, SSE events:
  - `delta` — `{"delta":"...","session_id":"..."}` incremental text;
  - `tool_call` — `{"tool_call_id":"...","name":"...","args":{...},"session_id":"..."}` model-requested tool call;
  - `tool_result` — `{"tool_call_id":"...","name":"...","result":{...},"is_error":false,"session_id":"..."}` tool outcome;
  - `done` — `{"session_id":"..."}` (may include `artifacts`);
  - `error` — `{"error":"..."}`
- `GET /healthz` — liveness
- `GET /readyz` — readiness
- `GET /metadata` — agent name, description and model
- `GET /` — embedded browser chat UI when `lazel_agent(web_ui = True)` (otherwise `404`); static
  assets are served from `/assets/` and unknown non-asset paths fall back to `index.html`

### Sessions API

Backed by the ADK `session.Service` used by the agent: in-memory by default, or the persistent
service provided by a plugin (`lazeltool.ProvideSession` / `lazelservice.Session.Provide`).
Sessions are exposed under the runtime user id; `archived` is stored in the session state so it
survives reloads with a persistent service.

- `GET /v1/sessions` — `{"sessions":[{"id","title","status","updated_at"}, ...]}` (newest first)
- `POST /v1/sessions` — optional `{"id":"..."}` body; creates an empty session and returns
  `201 {"id","title","status","updated_at"}`
- `GET /v1/sessions/{id}` — session with derived title and messages:
  `{"id","title","status","updated_at","messages":[{"id","role","parts":[...],"created_at"}]}`;
  assistant parts are `text` and `tool-call` (`tool_call_id`, `tool_name`, `args`, `result`,
  `is_error`), paired from the stored ADK events
- `PATCH /v1/sessions/{id}` — `{"title":"..."}` and/or `{"archived":true|false}` → `204`
- `DELETE /v1/sessions/{id}` — removes the session → `204`

The default title is derived from the first user message when no explicit title was set.

The web UI sends turns to `POST /v1/stream` and reuses the `session_id` returned in the `done` event
until "New chat" is clicked. With API authentication enabled, UI assets stay public while
`/v1/*` and `/metadata` require a bearer token; the UI prompts for a token on `401`.

`metadata` is caller-supplied data. Trusted identity comes from authentication
(`auth.Principal`); plugins calling the runner in-process construct `agentapi.Request`
with their own trusted `Principal` and metadata.

### Run context and artifacts in tools

The runtime attaches a per-run context before invoking ADK/tools:

```go
rc, ok := lazeltool.RequestFromContext(ctx)
if !ok {
    return Out{}, errors.New("missing run context")
}
// rc.Principal, rc.SessionID, rc.RunID, rc.Metadata
if err := lazeltool.AppendArtifact(ctx, "proposals", map[string]any{"id": "p1"}); err != nil {
    return Out{}, err
}
```

Artifacts are JSON-serializable values returned by `Runner.Run` (`agentapi.Result.Artifacts`)
and included in `/v1/run` and the SSE `done` event.

### Typed run context and artifacts

Declare keys once in a shared application package:

```go
var (
    ChatID    = runcontext.Int64Key("niff.chat_id")
    ChatType  = runcontext.StringKey("niff.chat_type")
    Proposals = runcontext.NewArtifactKey[[]ProposalRef]("proposals")
)
```

`agentapi.Request.Metadata` is `runcontext.Metadata` (a wire-compatible
`map[string]string`):

```go
meta := runcontext.NewMetadata()
_ = ChatID.Set(&meta, 42)
_ = ChatType.Set(&meta, "private")
req := agentapi.Request{Input: "hi", Metadata: meta}
```

Tools read typed values and artifacts:

```go
chatID, ok := ChatID.FromContext(ctx)              // int64, bool
if v, err := ChatID.LookupContext(ctx); err == nil { ... }

if err := Proposals.Set(ctx, refs); err != nil { ... }
if typed, ok, err := Proposals.FromContext(ctx); err == nil && ok { ... }
```

Available key constructors: `StringKey`, `Int64Key`, `BoolKey`, `JSONKey[T]`,
`NewKey[T](name, Codec[T])`. `runcontext.AppendArtifact(ctx, key, value)` appends
to a slice artifact key. The old string-key helpers (`lazeltool.SetArtifact`,
`RequestFromContext(ctx).Metadata["..."]`) remain compatible.

## Plugins: services, lifecycle and routes

```python
lazel_plugin(
    name = "core",
    library = "//plugins/core:core_lib",
)

lazel_agent(
    name = "assistant",
    model = "openai/<model>",
    instruction = "...",
    tools = [":tools"],
    plugins = [":core"],
)
```

A plugin `go_library` exports:

```go
func LazelPlugin(deps lazeltoolplugin.Deps) (lazeltoolplugin.Plugin, error)
```

Plugin config lives under `plugins.<name>.*`; plugins are constructed before tool
factories, so they can provide shared services.

Typed config loading (namespace is taken from the current plugin/tool target and
`Validate()` is called automatically):

```go
type Config struct {
    Postgres PostgresConfig `mapstructure:"postgres"`
}

func (c *Config) Validate() error { ... }

func LazelPlugin(deps lazelplugin.Deps) (lazelplugin.Plugin, error) {
    cfg, err := lazeltool.LoadConfig[Config](deps)
    ...
}
```

`config_defaults` on `lazel_plugin()` / `lazeltool()` is embedded into the
bootstrap and merged as the lowest-priority defaults layer:
`tool/plugin defaults < agent defaults < file < env < flags`. Environment
variables are resolved for every mapstructure field, even when the field is not
present in YAML defaults.

Typed service registry keys (shared by plugins and tools via a common Go package):

```go
// internal/niffservices/keys.go
var (
    Graph    = lazelservice.NewKey[*graph.Service]("niff.graph")
    Identity = lazelservice.NewKey[auth.TelegramEnsurer]("niff.identity")
)

// plugin
if err := niffservices.Graph.Provide(deps, graphSvc); err != nil { ... }

// tool
graphSvc, err := niffservices.Graph.Resolve(deps)
```

Lifecycle helpers and session key:

```go
if err := lazeltool.OnStart(deps, func(ctx context.Context) error { ... }); err != nil { ... }
if err := lazeltool.OnStop(deps, func(ctx context.Context) error { ... }); err != nil { ... }
if err := lazeltool.ProvideSession(deps, sessions); err != nil { ... }
// or lazelservice.Session.Provide(deps, sessions) / lazelservice.Session.Resolve(deps)
```

String-keyed `lazeltool.Provide`/`Resolve` and `Deps.LoadConfig(key, out)` remain
available as deprecated compatibility APIs.

Optional plugin interfaces: `OnStart(context.Context) error`,
`OnStop(context.Context) error`, `Close() error`. Hooks run before the HTTP server starts
and in reverse order after it stops.

Routes are mounted on the same HTTP server and covered by the same auth middleware:

```go
type Plugin interface {
    Name() string
    Routes(runner agentapi.Runner) []lazelplugin.Route
}
```

`Route{Method, Pattern, Handler, Public}` uses Go 1.22+ ServeMux patterns; `Public: true`
bypasses auth and receives an anonymous principal.

A plugin may provide a custom ADK `session.Service` via `lazeltool.ProvideSession`; if none
is provided, the runtime uses in-memory sessions. Agent runs for the same session ID are
serialized, and plugins can reset a session via `agentapi.SessionManager`.

## Authentication

HTTP API authentication is pluggable. The default implementation is stateless Bearer tokens:

```yaml
auth:
  enabled: true          # false by default
  mode: bearer           # only built-in mode
  tokens: []             # secrets; prefer env or tokens_file
  tokens_file: ""        # one token per line, # comments ignored
  public_paths: ["/healthz", "/readyz"]
  reject_anonymous: true
  audit_principal: true
```

- `Authorization: Bearer <token>` is required for `/v1/run`, `/v1/stream`, `/metadata` unless
  the path is listed in `auth.public_paths`.
- `auth.enabled: true` with no configured tokens is fail-closed: every protected request gets
  `401`.
- `401` responses include `WWW-Authenticate: Bearer` and `{"error":"unauthorized"}`.
- Tokens are compared in constant time and never logged; audit logs contain only the principal
  subject/source and path.

Tokens can be supplied via env:

```bash
LAZEL_AUTH_ENABLED=true
LAZEL_AUTH_TOKENS="token-one,token-two"
```

### Custom authenticators

Implement `auth.Authenticator` and pass it via `server.Options`:

```go
type Authenticator interface {
    Authenticate(r *http.Request) (auth.Principal, error)
}
```

Return `auth.ErrUnauthorized` for missing/invalid credentials (HTTP 401) or `auth.ErrForbidden`
for a valid identity without access (HTTP 403). The authenticated `auth.Principal` is attached
to `r.Context()` and available to handlers and tools via `auth.PrincipalFromContext(ctx)`.

```go
h := server.NewHandler(cfg, runner, meta, server.Options{
    Authenticator: auth.AuthenticatorFunc(func(r *http.Request) (auth.Principal, error) {
        // validate e.g. JWT / OIDC token here
        return auth.Principal{Subject: "user-42", Source: "oidc"}, nil
    }),
})
```

Passing a custom authenticator overrides the built-in Bearer authenticator. When
`cfg.Auth.Enabled` is false and no authenticator is provided, requests pass through with an
anonymous principal.

## Configuration

Layered: embedded defaults → file (`-c`/`--config`) → env (`<PREFIX>_*`, default prefix `LAZEL`,
configurable via `env_prefix`) → flags. Secret fields (`model.api_key`, `auth.tokens`) are excluded
from logs (`json:"-"`).
