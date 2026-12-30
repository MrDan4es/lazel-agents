# AGENTS.md

Руководство для AI-агентов и разработчиков, работающих с репозиторием `lazel-agents`.

## Что это за проект

`lazel-agents` (Bazel Lazy Agents) — **Agent Build System**: набор Bazel rules и Go runtime для
декларативного описания, сборки и упаковки ИИ-агентов.

- **Bazel** — граф сборки, воспроизводимость, артефакты (`rules_go`, `rules_oci`).
- **Starlark** — декларативное описание агента и связывание компонентов (`lazel_agent()`, `lazel_tool()`).
- **Go** — бизнес-логика инструментов и сам runtime (HTTP API, config, lifecycle).
- **Google ADK v2** (`google.golang.org/adk/v2`) — исполнение агентов; пользовательский код
  напрямую с ADK не работает.

Основная идея: пользователь описывает агента в `BUILD.bazel` (имя, модель, системный промпт,
список инструментов, `config_defaults`), а `lazel-agents` генерирует bootstrap, собирает Go-бинарник
и OCI-образ (distroless/static) с готовым HTTP API, streaming (SSE), конфигурацией, логами,
health-эндпоинтами и graceful shutdown.

> Describe agents. Build agents. Ship agents.

Полное описание — в `lazel-agents-design.md` (v0.9). Это источник истины по архитектуре и решениям;
при расхождении с кодом — сначала сверяться с ним.

## Ключевые архитектурные решения (MVP)

- **Один агент — один бинарник — один OCI-образ.**
- **`lazel_tool()`** — тонкая обёртка над пользовательским `go_library`, экспортирующим
  `func LazelTools(deps lazeltool.Deps) ([]lazeltool.Tool, error)`. Starlark не парсит Go AST;
  контракт и JSON Schema проверяются компилятором Go и ADK `functiontool` в runtime.
- **Пользовательский API инструментов** не протекает типами ADK: `lazeltool.Tool`,
  `lazeltool.Func(name, desc, func(ctx, In) (Out, error))`, `lazeltool.Deps`.
- **Starlark API** минимальный и с префиксом `lazel_`: `lazel_agent()`, `lazel_tool()`.
  `protocol` и свободный `config = dict` в MVP не входят.
- **Цели агента**: `:<agent>` — бинарник для `bazel run`; `:<agent>_image` — OCI-образ;
  `:<agent>_image_tarball` / `:<agent>_image_load` — tarball и runnable-загрузчик образа;
  `:<agent>_descriptor` и `:<agent>_config` — декларативное описание и встроенная конфигурация.
  Промпт задаётся ровно одним из `instruction` (inline-текст в `BUILD.bazel`) или
  `instruction_src` (файл); макрос падает, если не задан ни один или заданы оба.
  `env_prefix` (опционально) задаёт префикс env-переменных агента (по умолчанию `LAZEL`).
- **OCI image (глава 12 реализована)**: `rules_oci` `oci.pull` для
  `gcr.io/distroless/static-debian12:nonroot` (pinned by digest, `linux/amd64`) в
  `MODULE.bazel`; `starlark/private/image.bzl` создаёт `oci_image` с `entrypoint = ["/agent"]`,
  `user = "65532"`, OCI labels и слоем `/agent` (`pkg_tar`). Build-time валидатор
  `//tools/validator` проверяет `config_defaults` и descriptor на секреты до сборки образа.
- **Build-time / runtime разделение**: в артефакты попадают только несекретные декларативные данные;
  секреты и параметры окружения передаются при запуске (`-c` флаг, env, файл конфигурации).
- **Конфигурация** — собственный пакет `runtime/config` (viper + mapstructure + pflag),
  слоистая: defaults (runtime + descriptor + `config_defaults`) → файл (`-c`) → env (`<PREFIX>_*`) → флаги.
  Префикс по умолчанию `LAZEL`, переопределяется `lazel_agent(env_prefix = ...)` (UPPER_SNAKE);
  `config.LoadWithOptions(..., Options{EnvPrefix})` и `AgentConfig.SetEnvPrefix`; секретные поля помечаются `json:"-"`.
- **Логирование** — собственный пакет `runtime/zlog` (лёгкая обёртка над zerolog), через контекст запроса.
  Секреты и промпты не логируются по умолчанию.
- **Инструменты** получают конфигурацию через `deps.LoadConfig("<name>", &cfg)` из namespace
  `tools.<name>`; могут быть отключены `tools.<name>.enabled: false`; `io.Closer` закрывается
  при завершении процесса.
- **Жизненный цикл runtime и фоновых горутин** — Uber Fx внутри runtime
  (`Lifecycle`/`Hook`/`Shutdowner`, FX-стартеры, `fxevent.Logger`→zlog, `ValidateApp`).
  Пользовательский `main.go` не пишется. Публичный контракт инструмента на MVP:
  методы `OnStart(context.Context) error` / `OnStop(context.Context) error` (и `io.Closer`);
  `deps.Lifecycle()`/`deps.Go()` в MVP нет.
- **Операционные ограничения** (runtime): лимиты вызовов модели/инструментов, таймауты инструментов,
  `max_result_bytes`, обработка ошибок/паник инструментов как model-visible ошибок, отмена по `context`.
- **HTTP API MVP**: `POST /v1/run`, `POST /v1/stream` (SSE `delta`/`done`/`error`), `GET /healthz`,
  `GET /readyz`, `GET /metadata`; без `/agents/{name}`. Сессии по умолчанию stateless/in-memory.
  Реализация — `runtime/server` (`NewHandler`/`New`), `runtime.Run` собирает Fx-граф.
- **Веб-чат (opt-in)**: `lazel_agent(web_ui = True)` встраивает статику `runtime/webui/dist`
  (исходники — `webui/`, assistant-ui prestyled-компоненты + Tailwind v4, MIT) и отдаёт её на `GET /`.
  UI построен на `useRemoteThreadListRuntime`: сайдбар сессий через `/v1/sessions`, история и
  тул-коллы восстанавливаются с бэка (`/v1/stream` отдаёт `tool_call`/`tool_result`). Сессии живут
  в ADK `session.Service` (in-memory по умолчанию, персистентность — через плагин). При включённой
  auth статика публична, а API остаётся защищённым.
- **LLM provider MVP**: OpenAI-совместимый Chat Completions через ADK `model/openaimodel`;
  формат модели `<provider>/<model>`, в MVP `openai/<model>`.
- **Зависимости runtime** — только открытые Go-модули (viper, mapstructure, pflag, zerolog,
  Uber Fx, Google ADK v2); приватных модулей нет.

## Структура репозитория

```
lazel-agents/
├── MODULE.bazel                 # Bazel/bzlmod модуль
├── BUILD.bazel
├── README.md
├── LICENSE                      # MIT
├── docs/                        # design.md, getting-started.md, api.md
├── starlark/
│   ├── defs.bzl                 # публичные re-export'ы
│   ├── agent.bzl                # lazel_agent() макрос
│   ├── tool.bzl                 # lazel_tool() макрос
│   └── private/
│       ├── providers.bzl        # AgentInfo, AgentToolInfo
│       ├── descriptor.bzl
│       ├── runtime.bzl          # bootstrap generation
│       └── image.bzl
├── runtime/                     # Go runtime (отдельный Go-модуль)
│   ├── go.mod
│   ├── lazeltool/               # публичный Go API инструментов
│   ├── config/                  # AgentConfig, embedded defaults, env override
│   ├── agent/                   # ADK v2: llmagent, runner, sessions, limits
│   ├── server/                  # HTTP/SSE, health, metadata, sessions API
│   ├── webui/                   # встроенный веб-чат (go:embed dist)
│   ├── telemetry/               # метрики и OTel hooks
│   └── lifecycle/               # fx-интеграция, signals, graceful shutdown
├── webui/                       # исходники веб-чата (assistant-ui, Tailwind, Vite); dist коммитится в runtime/webui
├── tools/
│   └── validator/               # build-time проверка секретов и генерация labels
├── examples/                    # самостоятельные bzlmod/Go-модули (свой MODULE.bazel и go.mod)
│   ├── todo-agent/
│   └── weather-agent/
└── tests/
    ├── starlark/
    ├── runtime/
    └── integration/
```

## Принципы работы с кодом

- **Declarative by default**: пользователь описывает желаемое, а не последовательность действий.
- **Go for behavior, Starlark for composition**: логика в Go, связывание в Starlark.
- **Build actions герметичны**: объявлять outputs через `ctx.actions.declare_file`, явно указывать
  inputs/tools, не читать workspace-файлы произвольно, не ходить в сеть, быть детерминированными.
- **Generated code минимален**: сгенерированный `main.go` объявляет descriptor, встраивает ассеты
  (`//go:embed`), перечисляет фабрики инструментов и вызывает runtime entrypoint. Сложная логика
  (HTTP, ADK, config, lifecycle) остаётся в `runtime/`.
- **No mandatory MCP**: внутренние инструменты — Go-функции в процессе.
- **Escape hatches** для продвинутых пользователей (например, будущий `lazeltool.ADK(...)`), но не
  в ущерб простому основному API.

## Ограничения MVP (не делать)

Не входят в первую версию: визуальный редактор, платформа управления/хостинга, деплой в Kubernetes,
своя память/knowledge graph, полноценная multi-agent orchestration, собственные MCP server/client,
универсальная система секретов, свой LLM framework, долговременное хранение истории сессий,
встроенные auth/TLS, все модели/провайдеры ADK, динамическая загрузка Go-плагинов.

## Статус

Реализованы Starlark-макросы (`lazel_agent`, `lazel_tool`), Go runtime (config, tools, ADK v2,
HTTP/SSE, Fx lifecycle, zlog), примеры `examples/weather-agent` и `examples/todo-agent`, встроенный
opt-in веб-чат (`web_ui = True`, assistant-ui), а также OCI image (глава 12 дизайна:
`:<agent>_image`, tarball и secret validation). Следующие шаги —
metrics/telemetry и расширение документации. Перед началом работ по этапам проверяйте открытые
вопросы в разделе 18 дизайна (importpath из `rules_go`, модель поставки runtime, формат model API,
сессии, base image, секреты из файлов, escape hatch, версионирование, build-time validation).

## Git

- Никогда не делайте `git commit` самостоятельно — изменения оставляйте на усмотрение пользователя.
- Никогда не отвечайте и не резолвьте треды обсуждений в MR/PR от имени пользователя.
