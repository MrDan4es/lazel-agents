# lazel-agents --- Design Document

**Статус:** Draft\
**Версия:** 0.9\
**Дата:** 2026-12-29\
**Рабочее название:** lazel-agents (Bazel Lazy Agents)

Изменения относительно версии 0.1 перечислены в разделе 21.

## 1. Краткое описание

`lazel-agents` --- набор Bazel rules и Go runtime для декларативного
описания, сборки и упаковки ИИ-агентов.

Пользователь описывает агента в `BUILD.bazel`: задаёт имя и описание,
модель, системный промпт, список инструментов и параметры поведения.
Инструменты реализуются на Go как обычные типизированные функции внутри
пользовательского `go_library`. `lazel-agents` связывает пользовательский
код с Google ADK v2, генерирует bootstrap-код и конфигурацию по умолчанию,
собирает исполняемый бинарник и OCI-образ.

Основная цель --- убрать необходимость самостоятельно реализовывать
инфраструктурную обвязку агента: инициализацию ADK, HTTP API, streaming,
конфигурацию, логирование, health checks, graceful shutdown и упаковку
контейнера.

### 1.1. Позиционирование

> Describe agents. Build agents. Ship agents.

`lazel-agents` --- это **Agent Build System**, а не ещё один
самостоятельный agent framework.

-   **Bazel** отвечает за граф сборки, воспроизводимость и артефакты.
-   **Go** используется для реализации пользовательской логики и
    runtime.
-   **Google ADK** предоставляет базовые механизмы построения и
    исполнения агентов.
-   **lazel-agents** связывает эти части через декларативный API и
    готовые production-oriented defaults.

### 1.2. Целевая аудитория

Основная аудитория --- разработчики, которые хотят создавать и запускать
ИИ-агентов, но не хотят каждый раз собирать инфраструктурную обвязку
самостоятельно.

Проект особенно подходит командам, уже использующим Bazel и Go.
Starlark + Go следует позиционировать как low-code-инструментарий для
технически подготовленных пользователей, а не как no-code-платформу.

## 2. Цели и нецели

### 2.1. Цели

1.  Дать компактный декларативный API для описания агента в Starlark.
2.  Позволить подключать пользовательские инструменты, реализованные на
    Go, не заставляя пользователя зависеть от API Google ADK.
3.  Автоматизировать интеграцию инструментов с Google ADK и генерацию
    JSON Schema для аргументов.
4.  Автоматически собирать self-contained Go binary для каждого агента.
5.  Автоматически собирать OCI image на минимальном базовом образе.
6.  Предоставить стандартный HTTP API и streaming без необходимости
    писать серверный код.
7.  Обеспечить слоистую runtime-конфигурацию через файл конфигурации и
    environment variables.
8.  Включить структурированные логи, health endpoints и graceful
    shutdown.
9.  Максимально рано проверять ошибки и несовместимости --- на этапе
    анализа/сборки Bazel, где это возможно.
10. Использовать существующие Bazel rules и внутренние Go-библиотеки
    вместо реализации собственной системы сборки, конфигурации и
    логирования.

### 2.2. Нецели MVP

В первую версию не входят:

-   визуальный редактор агентов;
-   собственная платформа управления и хостинга агентов;
-   автоматическое развёртывание в Kubernetes;
-   собственная база памяти или knowledge graph;
-   полноценная multi-agent orchestration;
-   собственный MCP server/client;
-   универсальная система секретов;
-   собственный LLM framework;
-   долговременное хранение истории диалогов и сессий;
-   встроенные аутентификация и TLS;
-   гарантированная поддержка всех моделей и провайдеров Google ADK;
-   динамическая загрузка Go-плагинов во время работы.

## 3. Основные принципы проектирования

### 3.1. Declarative by default

Пользователь описывает желаемый результат, а не последовательность
действий для его создания.

### 3.2. Go for behavior, Starlark for composition

Starlark описывает агента и связывает компоненты. Go содержит
бизнес-логику инструментов и, при необходимости, пользовательские
расширения runtime.

### 3.3. No mandatory MCP

Внутренние инструменты агента --- Go-функции, вызываемые внутри
процесса. Для этого не требуется запускать отдельный MCP server или
реализовывать сетевой протокол.

MCP может быть добавлен позднее как отдельный тип внешней интеграции.

### 3.4. Build-time / runtime separation

В build artifacts попадают только несекретные декларативные данные и
код. Секреты и параметры окружения передаются при запуске.

### 3.5. Reuse Bazel ecosystem and proven libraries

Проект должен опираться на `rules_go`, `rules_oci` и другие зрелые
правила, а не создавать параллельную инфраструктуру.

Для конфигурации и логирования runtime поставляет собственные пакеты:

-   `runtime/config` --- viper + mapstructure + pflag, слоистая
    конфигурация;
-   `runtime/zlog` --- лёгкая обёртка над `zerolog`.

### 3.6. Escape hatches

Высокоуровневый API должен покрывать типичный сценарий, но не
блокировать продвинутых пользователей. Должна быть предусмотрена
возможность подключить собственный Go-код или напрямую использовать API
ADK.

### 3.7. One agent per binary

В MVP один агент --- один бинарник --- один OCI-образ. Это упрощает
модель конфигурации, HTTP-контракт, логирование, масштабирование и
отладку. Композиция агентов и мультиагентные серверы --- отдельный
этап после MVP.

## 4. Пользовательский опыт

### 4.1. Структура проекта

Пример проекта пользователя:

``` text
my-agents/
├── MODULE.bazel
├── go.mod
├── BUILD.bazel
├── agents/
│   └── researcher/
│       ├── BUILD.bazel
│       ├── prompt.md          # опционально: можно задать instruction inline
│       ├── config.yml
│       └── tools/
│           └── search/
│               ├── BUILD.bazel
│               ├── defaults.yml
│               └── tools.go
```

Инструменты живут в обычных Go-пакетах с собственными `go_library` и
могут переиспользоваться несколькими агентами и тестироваться
стандартными Go-тестами.

### 4.2. Определение агента

Предполагаемый публичный API:

``` python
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

Пользовательский Go-пакет инструмента остаётся обычным `go_library`:

``` python
load("@rules_go//go:def.bzl", "go_library")

go_library(
    name = "search_lib",
    srcs = ["tools.go"],
    importpath = "example.com/my-agents/agents/researcher/tools/search",
    deps = [
        # зависимости инструмента и публичный lazeltool
    ],
)
```

Это эскиз API. Точная форма Go-контракта и способ получения
`importpath` из `rules_go` подтверждаются прототипом.

### 4.3. Команды

``` bash
# Собрать бинарник агента
bazel build //agents/researcher:researcher

# Запустить локально (сигналы, env и -c передаются обычным для Go flag образом)
bazel run //agents/researcher:researcher -- -c ./config.yml

# Собрать OCI image
bazel build //agents/researcher:researcher_image
```

Семантика целей фиксирована:

-   `:researcher` --- исполняемый Go-бинарник, пригодный для
    `bazel run`;
-   `:researcher_image` --- OCI image на минимальном базовом образе
    (distroless/static), не является runnable-целью;
-   `:researcher_descriptor` и `:researcher_config` --- дополнительные
    артефакты (декларативное описание и встроенная конфигурация по
    умолчанию), доступные для инспекции и тестов;
-   цели загрузки/публикации образа в реестр (`*_load`, `*_push`) могут
    быть добавлены позднее.

`bazel run` не читает `.env`-файлы и не хранит секреты: переменные
окружения наследуются от вызывающего shell. Путь до конфигурационного
файла передаётся аргументом `-c`.

## 5. Публичный Starlark API

API должен быть небольшим и стабильным. Не следует открывать
пользователю внутренние runtime-детали. Публичные макросы именуются с
префиксом `lazel_`, чтобы не конфликтовать с общими именами в
`BUILD.bazel`.

### 5.1. `lazel_agent()`

Предлагаемые атрибуты:

| Атрибут           | Тип           | Обязательный | Назначение                                                                 |
|-------------------|---------------|--------------|----------------------------------------------------------------------------|
| `name`            | string        | да           | Имя агента и базовое имя целей                                             |
| `description`     | string        | нет          | Человекочитаемое описание агента                                           |
| `model`           | string        | да           | Модель по умолчанию в формате `<provider>/<model>`; MVP: `openai/<model>`  |
| `instruction`     | string        | одно из двух | Текст системного промпта (inline)                                         |
| `instruction_src` | label         | одно из двух | Файл системного промпта                                                    |
| `tools`           | list[label]   | нет          | Список `lazel_tool` targets                                                |
| `config_defaults` | label         | нет          | YAML с несекретными runtime-defaults агента                                |
| `env_prefix`      | string        | нет          | Префикс environment variables агента (по умолчанию `LAZEL`)                |
| `visibility`      | list[string]  | нет          | Видимость основных целей агента                                           |

Для промпта задаётся ровно один из `instruction` (inline-строка в
`BUILD.bazel`) или `instruction_src` (файл); макрос валидирует это на
этапе загрузки и падает с понятной ошибкой при отсутствии обоих или при
указании обоих сразу. Inline-текст попадает в descriptor и в
сгенерированный `main.go`, файл --- встраивается через `//go:embed`.

`env_prefix` нормализуется макросом в UPPER_SNAKE_CASE (`"todo_agent"` →
`"TODO_AGENT"`) и валидируется (`[A-Za-z][A-Za-z0-9_]*`); значением по
умолчанию остаётся `LAZEL`. Нормализованный префикс попадает в
descriptor (`env_prefix`) и в сгенерированный bootstrap
(`runtime.Options.EnvPrefix`), который передаёт его в
`config.LoadWithOptions`.

Атрибут `protocol` в публичный API MVP не входит: единственный
поддерживаемый интерфейс --- HTTP + JSON + SSE. Атрибут `config` в виде
свободного `dict` также не входит: несекретные значения по умолчанию
задаются типизированным YAML-файлом (`config_defaults`), который
валидируется runtime при загрузке. Секреты в `config_defaults`
запрещены.

`lazel_agent()` --- публичный макрос, который создаёт внутренние targets
для descriptor, bootstrap-кода, конфигурации, Go binary и OCI image.

### 5.2. `lazel_tool()`

`lazel_tool()` --- тонкая обёртка-провайдер над пользовательским
`go_library`, а не компилятор исходников и не генератор адаптеров.

| Атрибут           | Тип     | Обязательный | Назначение                                                     |
|-------------------|---------|--------------|----------------------------------------------------------------|
| `name`            | string  | да           | Имя в Bazel; также namespace конфигурации `tools.<name>`       |
| `library`         | label   | да           | Пользовательский `go_library`, экспортирующий `LazelTools`     |
| `config_defaults` | label   | нет          | YAML с ключами и значениями по умолчанию для `tools.<name>`    |
| `visibility`      | list[string] | нет     | Стандартная видимость Bazel                                    |

Имя `name` должно соответствовать `[a-z][a-z0-9_]*`, потому что
используется как ключ конфигурации и префикс environment variables.

Обёртка нужна для:

-   проверки, что `library` действительно является `go_library`;
-   получения `importpath` из провайдера `rules_go` (точное поле
    проверяется в spike; запасной вариант --- явный атрибут);
-   привязки namespace конфигурации и файла `config_defaults`;
-   единой точки расширения для будущих фильтров инструментов.

Starlark не парсит Go AST и не проверяет сигнатуры методов. Контракт
`LazelTools` проверяется компилятором Go при сборке сгенерированного
bootstrap-кода.

### 5.3. Будущие примитивы

Не включать в обязательный MVP, но учитывать при проектировании:

-   `lazel_model()` --- декларативное описание модели и её параметров;
-   `lazel_image()` --- низкоуровневая кастомизация OCI image;
-   `lazel_bundle()` --- группировка нескольких агентов;
-   `lazel_test()` --- декларативные тестовые сценарии;
-   `lazel_external_tool()` --- подключение внешних инструментов, в том
    числе MCP и удалённых агентов;
-   `lazel_middleware()` --- пользовательские middleware.

## 6. Go-контракт инструментов

### 6.1. Контракт пакета инструмента

Пользовательский `go_library` экспортирует ровно один известный символ:

``` go
func LazelTools(deps lazeltool.Deps) ([]lazeltool.Tool, error)
```

Один пакет может экспортировать один или несколько инструментов. Имена и
описания инструментов живут в Go-коде рядом с реализацией.

Минимальный `Deps`:

``` go
type Deps interface {
    LoadConfig(key string, out any) error
    Logger(ctx context.Context) *zlog.Logger
    AgentName() string
}
```

-   `LoadConfig` загружает типизированную конфигурацию из namespace
    `tools.<key>` (ключ совпадает с именем `lazel_tool`), применяя
    defaults, файл конфигурации и env-переопределения.
-   `Logger` возвращает структурированный логгер из контекста запроса.
-   `AgentName` даёт имя агента для логов и метаданных.

Инструмент --- обычная типизированная функция:

``` go
func(ctx context.Context, input Input) (Output, error)
```

Вход и выход --- Go-структуры с тегами `json` и `jsonschema`:

``` go
type SearchInput struct {
    Query string `json:"query" jsonschema:"Поисковый запрос"`
}

type SearchOutput struct {
    Results []string `json:"results"`
}
```

Полный пример пакета инструмента:

``` go
package search

import (
    "context"
    "time"

    "example.com/lazel-agents/runtime/lazeltool"
)

type Config struct {
    Endpoint string        `mapstructure:"endpoint"`
    APIKey   string        `mapstructure:"api_key" json:"-"`
    Timeout  time.Duration `mapstructure:"timeout"`
}

func LazelTools(deps lazeltool.Deps) ([]lazeltool.Tool, error) {
    var cfg Config
    if err := deps.LoadConfig("search", &cfg); err != nil {
        return nil, err
    }
    client := newClient(cfg)

    return []lazeltool.Tool{
        lazeltool.Func("search_docs", "Ищет документы по запросу",
            func(ctx context.Context, in SearchInput) (SearchOutput, error) {
                return client.Search(ctx, in.Query)
            }),
    }, nil
}
```

### 6.2. Создание экземпляров и зависимости инструментов

Для MVP используется явная фабрика `LazelTools(deps)`, а не глобальный
DI-контейнер. HTTP-клиенты, подключения к БД и прочие зависимости
создаются внутри фабрики из типизированной конфигурации.

Требования и правила:

-   Все изменяемые поля конфигурации инструмента должны быть объявлены в
    его `config_defaults` YAML (ключи и значения по умолчанию). Это
    одновременно документирует схему ключей и позволяет
    `runtime/config` корректно применять env-переопределения
    `LAZEL_TOOLS_<NAME>_<FIELD>`.
-   Поля-секреты должны иметь тег `json:"-"`, чтобы не попадать в
    логирование эффективной конфигурации.
-   Если инструмент реализует `io.Closer`, runtime закрывает его при
    завершении процесса (см. 6.2.1).
-   Инструмент может участвовать в жизненном цикле процесса: реализовать
    методы `OnStart(context.Context) error` и/или
    `OnStop(context.Context) error` (см. 6.2.1). Отдельный
    `deps.Lifecycle()`/`deps.Go()` в MVP не вводится: пользователю
    достаточно пары `OnStart`/`OnStop` у инструмента.
-   Инструмент можно отключить конфигурацией
    (`tools.<name>.enabled: false`): runtime не вызывает фабрику и не
    требует для него секретов. При включённом инструменте ошибка
    конфигурации или фабрики останавливает запуск с понятной ошибкой
    (fail fast).
-   Ленивая инициализация тяжёлых инструментов не входит в MVP; при
    необходимости её можно добавить как опцию фабрики/конфигурации
    позднее.

#### 6.2.1. Жизненный цикл инструмента (`OnStart`/`OnStop`)

Пользователь не пишет `main.go` и не управляет жизненным циклом
процесса: его держит runtime (подробнее --- раздел 9.5). Инструменту,
которому нужны фоновые горутины, коннекшены к БД или периодические
задачи, достаточно реализовать на возвращаемом значении (или на типе,
который возвращает `LazelTools`) методы:

``` go
type OnStart interface {
    OnStart(ctx context.Context) error
}

type OnStop interface {
    OnStop(ctx context.Context) error
}
```

Правила:

-   `OnStart` вызывается до того, как runtime начнёт принимать
    HTTP-запросы. Внутри него инструмент открывает соединения, запускает
    фоновые горутины и т.п.; `ctx` --- контекст всего процесса, он
    отменяется при остановке. Долгие операции старта должны учитывать
    переданный контекст и таймаут старта.
-   Если внутри `OnStart` запускаются горутины, их остановка и ожидание
    завершения --- ответственность инструмента в `OnStop` (по
    отменённому/собственному контексту). Для простых случаев блокирующая
    работа с контекстом может выполняться напрямую в `OnStart`, если она
    не должна блокировать доступность агента, --- иначе её нужно
    вынести в горутину.
-   `OnStop` вызывается при graceful shutdown с ограниченным по времени
    контекстом. Ошибка `OnStop` логируется, но не прерывает остановку
    остальных компонентов (агрегируются все ошибки).
-   `io.Closer` остаётся поддерживаемым как более простой эквивалент
    `OnStop`: runtime закрывает `Closer` в той же фазе остановки
    (порядок: сначала `OnStop`, затем `Close`).
-   Если инструмент реализует оба интерфейса, `OnStart` вызывается в
    порядке регистрации инструментов, `OnStop` --- в обратном (как в
    `fx.Hook`). Ошибка `OnStart` приводит к rollback: для уже
    запущенных инструментов вызывается `OnStop`, запуск процесса
    завершается с понятной ошибкой.
-   Отключённый инструмент (`tools.<name>.enabled: false`) не
    фабрикуется, его `OnStart`/`OnStop` не вызываются.
-   Фоновые горутины не должны ронять процесс самостоятельно; runtime
    гарантирует отмену контекста и вызов `OnStop`, но ответственность за
    отсутствие утечек и порядок остановки своих горутин лежит на
    инструменте. Для продвинутых сценариев (сообщение об ошибке фоновой
    задачи, регистрация хуков вне инструмента) в будущем может
    появиться `deps.Lifecycle()`, но в MVP его нет.

### 6.3. Генерация схем

ADK v2 `tool/functiontool` уже генерирует JSON Schema из типизированных
Go-структур и тегов `jsonschema` (этот механизм используется в
референсных агентах). Поэтому собственный JSON Schema generator не
разрабатывается:

1.  Runtime-адаптер `lazeltool.Func` оборачивает пользовательскую
    функцию в `functiontool.New(functiontool.Config{Name, Description}, ...)`.
2.  Ошибка построения схемы/инструмента (неподдерживаемый тип,
    некорректный тег и т.п.) возвращается фабрикой/регистрацией и
    останавливает запуск агента.
3.  Поддерживаемое подмножество типов, теги и ограничения ADK
    документируются и покрываются тестами.
4.  Build-time валидация схем (отдельным Go-генератором) возможна
    позднее, если runtime-ошибок окажется недостаточно.

### 6.4. Граница с Google ADK

Пользовательский API не должен напрямую протекать типами ADK. Адаптеры
`lazeltool` преобразуют `func(context.Context, In) (Out, error)` в
обработчик `functiontool`, включая преобразование контекста и маппинг
ошибок.

При этом для продвинутых сценариев можно предусмотреть отдельный escape
hatch, позволяющий подключить инструмент, уже реализующий API ADK
(например, `lazeltool.ADK(...)`). Форма этого API определяется после
стабилизации основного контракта.

### 6.5. Операционные ограничения инструментов

Для агентов с LLM-циклом критично ограничивать «разгон» и побочные
эффекты. Runtime обеспечивает (значения настраиваются в конфигурации):

-   лимит числа вызовов модели и инструментов на один запрос
    (`limits.max_model_calls` → ADK `RunConfig.MaxLLMCalls`;
    `limits.max_tool_calls` → per-run бюджет `lazeltool.WithToolCallBudget`);
-   таймаут на один вызов инструмента
    (`tools.defaults.timeout` / `tools.<name>.timeout`);
-   лимит размера результата инструмента, передаваемого в контекст
    модели (`max_result_bytes`), с ошибкой при превышении;
-   политика ошибок: ошибка инструмента и паника не роняют процесс, а
    преобразуются в model-visible ошибку; ADK `functiontool` уже ловит
    паники, дополнительный recover --- в `lazeltool.Limit`;
-   отмена работы по `context.Context` при отмене запроса/остановке
    процесса.

Ограничения применяются обёрткой `lazeltool.Limit(adkTool, lazeltool.Limits)`
в `runtime/app.go` (таймаут, `MaxResultBytes`, `MaxToolCalls`); она
сохраняет `Declaration`/`ProcessRequest` внутреннего инструмента.

## 7. Архитектура

### 7.1. Логические компоненты

``` text
User BUILD.bazel / Go library / prompt / config defaults
                    |
                    v
          Starlark public API
                    |
                    v
        Bazel analysis and rules
          |         |          |
          |         |          +--> tool metadata (go_library importpath)
          |         +-------------> prompt + default config inputs
          +-----------------------> agent descriptor
                    |
                    v
          Generated Go bootstrap + embedded defaults
                    |
                    v
              rules_go
                    |
                    v
              Go binary
                    |
                    v
              rules_oci
                    |
                    v
         OCI image (distroless/static)
```

### 7.2. Предлагаемая структура репозитория

``` text
lazel-agents/
├── MODULE.bazel
├── BUILD.bazel
├── README.md
├── LICENSE
├── docs/
│   ├── design.md
│   ├── getting-started.md
│   └── api.md
├── starlark/
│   ├── defs.bzl
│   ├── agent.bzl
│   ├── tool.bzl
│   └── private/
│       ├── providers.bzl
│       ├── descriptor.bzl
│       ├── runtime.bzl
│       └── image.bzl
├── runtime/
│   ├── go.mod
│   ├── lazeltool/          # публичный Go API для пользовательских инструментов
│   ├── config/             # конфигурация на runtime/config + embedded YAML
│   ├── agent/              # ADK v2: llmagent, runner, sessions, limits
│   ├── server/             # HTTP/SSE, health, metadata
│   ├── telemetry/          # метрики и OTel hooks
│   └── lifecycle/          # fx-интеграция, сигналы, graceful shutdown
├── tools/
│   └── validator/          # опциональный build-time валидатор (позже)
├── examples/
│   └── weather-agent/
└── tests/
    ├── starlark/
    ├── runtime/
    └── integration/
```

Это логическое разбиение. Фактическое расположение Go-модулей и Bazel
packages следует согласовать с выбранной моделью публикации и `bzlmod`.

### 7.3. Поставка runtime в пользовательский репозиторий

Go-runtime и Starlark-правила нужно поставлять так, чтобы:

-   Starlark-макросы и сгенерированный bootstrap собирались герметично
    через Bazel;
-   пользовательские `tools.go` могли импортировать `lazeltool` и
    работать в IDE, `go test` и gopls вне Bazel.

Предлагаемая модель (подтверждается в spike):

1.  **Bazel/bzlmod-модуль `lazel_agents`** --- `defs.bzl`, providers,
    rules и Go-runtime как Bazel targets. Сгенерированный bootstrap
    зависит от runtime по Bazel-лейблу.
2.  **Go-модуль того же репозитория** --- публичный путь для импорта
    `lazeltool` и runtime-пакетов. В пользовательском репозитории он
    подключается через `go.mod` + `go_deps.from_file(go_mod = "//:go.mod")`
    (репозитории `go_deps` доступны как `@<module>//...`). На время
    разработки допускаются `archive_override` / `git_override` в
    `MODULE.bazel` и соответствующий `replace`/локальный модуль в
    `go.mod`.

Версии Bazel-модуля, Go-модуля и версия схемы descriptor-а должны быть
согласованы между собой; несовместимость проверяется при старте
агента.

Runtime использует только открытые зависимости (viper, mapstructure,
pflag, zerolog, Uber Fx, Google ADK v2), без приватных Go-модулей, поэтому
публикация репозитория не требует адаптеров для закрытых библиотек.

## 8. Bazel implementation

### 8.1. Публичный макрос и внутренние rules

`lazel_agent()` должен быть Starlark-макросом, а не одной огромной
custom rule.

Макрос создаёт набор целей:

``` text
:researcher              # исполняемый Go-бинарник
:researcher_image        # OCI image
:researcher_descriptor   # декларативное описание агента
:researcher_config       # встроенная конфигурация по умолчанию
```

Ожидаемая ответственность:

-   `agent_descriptor` --- собирает и валидирует декларативное описание;
-   `agent_bootstrap` --- генерирует Go entrypoint, registry фабрик
    инструментов и переменные с embed-ассетами;
-   `go_library` / `go_binary` --- компилирует пользовательский код
    инструментов и бинарник агента;
-   `oci_image` --- упаковывает бинарник в distroless/static-образ;
-   дополнительные filegroups/output groups --- предоставляют
    descriptor и конфигурацию.

Названия внутренних rules условные.

### 8.2. Providers

Для передачи структурированных данных между rules используются
собственные Starlark providers.

`AgentInfo` содержит:

-   имя и описание;
-   label промпта;
-   provider и имя модели по умолчанию;
-   список `AgentToolInfo`;
-   label `config_defaults` агента;
-   доп. настройки генерации bootstrap.

`AgentToolInfo` содержит:

-   label `go_library`;
-   `importpath` (полученный из провайдера `rules_go` или явного
    атрибута --- уточняется в spike);
-   label `config_defaults`;
-   namespace/имя для конфигурации и реестра инструментов.

Providers должны содержать labels и typed metadata, а не сериализованные
произвольные объекты, если это не требуется.

### 8.3. Генерация файлов

Генерация должна выполняться Bazel actions:

-   объявлять outputs через `ctx.actions.declare_file`;
-   запускать генератор через `ctx.actions.run`;
-   явно объявлять inputs и tools;
-   не читать произвольные файлы из workspace во время выполнения;
-   не полагаться на текущую рабочую директорию;
-   не обращаться к сети;
-   быть детерминированной.

Для MVP bootstrap-код, descriptor и эффективную конфигурацию по
умолчанию достаточно генерировать силами Starlark
(`ctx.actions.write` / `expand_template`), без отдельного Go-генератора.
Промпт, `config_defaults` агента и инструментов передаются в бинарник
через `embedsrcs` в `go_library` и директивы `//go:embed` в
сгенерированном коде. Go-генератор (`tools/validator`) нужен только
если/когда потребуется build-time проверка Go-контракта или схем.

Для descriptor используется JSON с версионируемой схемой
(`schema_version`); переход на protobuf допускается при появлении
веской причины.

### 8.4. Воспроизводимость

Все build-time inputs должны быть явно объявлены. Нельзя скачивать
модель, prompt или runtime-конфигурацию во время сборки.

Версии runtime, ADK, генераторов, toolchain и базовых OCI layers должны
быть закреплены через Bazel dependency management (для базового образа
--- по digest).

### 8.5. Ограничения Bazel/Starlark

Не следует пытаться выполнять сложную рефлексию Go на этапе Starlark
analysis. Starlark не должен самостоятельно парсить Go AST.

Проверка сигнатуры `LazelTools` и генерация JSON Schema выполняются не в
Starlark:

-   контракт `func LazelTools(lazeltool.Deps) ([]lazeltool.Tool, error)`
    проверяется компилятором Go при сборке bootstrap;
-   схема аргументов строится ADK `functiontool` в runtime при
    регистрации инструментов;
-   возможная build-time проверка схем --- задача отдельного Go tool,
    запускаемого как Bazel action, с declared outputs.

`lazel_tool()` обязан корректно работать с `rules_go` и Go import graph:
инструмент подключается как полноценный `go_library`, а не произвольный
`.go`-файл. Способ получения `importpath` из `GoInfo`/провайдеров
`rules_go` необходимо проверить на версии `rules_go`, закреплённой в
проекте; если провайдер не даёт нужного поля --- предусмотреть явный
атрибут.

## 9. Agent Runtime

Runtime --- обычная Go-библиотека, которая используется сгенерированным
entrypoint.

### 9.1. Ответственность

-   загрузка runtime-конфигурации через `runtime/config`;
-   инициализация логгера через `zlog`;
-   инициализация LLM provider (ADK v2 `openaimodel`);
-   создание ADK agent (`llmagent`), runner и session service;
-   регистрация инструментов через ADK `functiontool` и адаптер
    `lazeltool`;
-   применение лимитов, таймаутов и политики ошибок инструментов;
-   запуск HTTP server и SSE streaming;
-   health/readiness и `/metadata`;
-   graceful shutdown по SIGTERM/SIGINT;
-   базовые метрики и tracing hooks;
-   управление жизненным циклом и фоновыми горутинами через Uber Fx
    (см. 9.5).

### 9.2. Предлагаемая структура

``` text
runtime/
├── lazeltool/              # публичный API: Tool, Func, Deps, адаптер к ADK
├── config/                 # AgentConfig, embedded defaults, env override
├── agent/                  # factory, registry, runner, sessions, limits
├── server/                 # http.go, handlers.go, health.go, sse.go
├── telemetry/              # metrics.go, tracing.go
└── lifecycle/              # fx.go (fx app + providers), hooks.go (OnStart/OnStop), shutdown.go
```

Логирование не выделяется в отдельный пакет: runtime и пользовательские
инструменты используют `zlog` напрямую через контекст.

### 9.3. Не смешивать runtime с generated code

Сгенерированный код должен быть минимальным: объявить descriptor,
встроить промпт и defaults, перечислить фабрики инструментов и вызвать
runtime entrypoint.

Сложная логика HTTP, ADK, конфигурации и lifecycle должна оставаться в
runtime package, чтобы исправления runtime не требовали менять
генератор.

Эскиз сгенерированного `main.go`:

``` go
package main

import (
    "embed"

    "example.com/lazel-agents/runtime"
    search "example.com/my-agents/agents/researcher/tools/search"
)

//go:embed prompt.md config.yml
var assets embed.FS

func main() {
    runtime.Run(runtime.Options{
        Name:        "researcher",
        Description: "Research assistant",
        Model:       "openai/Qwen4-35B-A3B",
        Assets:      assets,
        Tools: []runtime.ToolFactory{
            {Name: "search", Factory: search.LazelTools},
        },
    })
}
```

Точные имена типов и сигнатура `runtime.Run` уточняются прототипом.

### 9.4. Интеграция с ADK v2

Ориентир --- API и паттерны Google ADK for Go v2:

-   `google.golang.org/adk/v2`: `agent/llmagent` для агента,
    `tool/functiontool` для инструментов, `runner` и `session` для
    исполнения;
-   OpenAI-совместимый шлюз через `model/openaimodel` с
    `APIChatCompletions`, `BaseURL`, `APIKey`, `Name`; параметры модели
    передаются JSON-объектом с валидацией allowlist: неизвестные ключи
    отклоняются, явный ноль отличается от отсутствия параметра,
    `max_completion_tokens` ограничивается отдельным wrapper-ом;
-   лимиты вызовов модели/инструментов через callbacks/обёртки (callback
    перед вызовом модели);
-   cancellation через `context.Context`, graceful shutdown HTTP-сервера
    с таймаутом меньше grace period пода Kubernetes (ориентир --- 10
    секунд).

### 9.5. Жизненный цикл runtime и фоновые горутины (Uber Fx)

Так как `main.go` генерирует runtime, а не пользователь, весь жизненный
цикл процесса --- запуск, регистрация фоновых процессов, остановка ---
находится на runtime. Для этого внутри runtime используется **Uber Fx**
(`go.uber.org/fx`): FX --- деталь реализации runtime, пользователь с ним
не сталкивается.

#### 9.5.1. Почему FX

-   Единый упорядоченный lifecycle: `OnStart` в порядке регистрации,
    `OnStop` в обратном, автоматический rollback при ошибке старта.
-   Готовый DI-граф для компонентов runtime (config, логгер, инструменты,
    ADK runner/session, HTTP-сервер, метрики/OTel): не нужно вручную
    собирать `main`-подобный граф в каждом агенте.
-   Проверка графа в тестах без запуска (`fx.ValidateApp`).
-   `fxevent.Logger` поверх `zerolog`/zlog: события старта/остановки
    логируются в общий формат.

Ограничения, которые учитываем:

-   `go.uber.org/fx` попадает в бинарник каждого агента. Это приемлемо
    для MVP; при необходимости lifecycle можно будет закрыть
    собственным `lifecycle.Manager` в `runtime/lifecycle` без смены
    публичного API (см. 9.5.4).
-   FX должен быть герметично доступен в `rules_go`/bzlmod
    (`go_deps`/`go_repository`); это проверяется на этапе 0.

#### 9.5.2. Что провайдится в FX-граф

Сгенерированный `main.go` по-прежнему только передаёт
`runtime.Options` в `runtime.Run`; создание `fx.New`, `Provide`/`Invoke`
и провайдеры живут в `runtime/lifecycle` и `runtime/`. Примерный граф:

-   `runtime.Options` (descriptor, assets, `ToolFactory`) → конфиг,
    логгер, лайфсайкл;
-   `lifecycle.Lifecycle`/`lifecycle.Shutdowner` (реэкспорт fx) для
    внутренних компонентов runtime;
-   инструменты: `lazeltool`-фабрики → `[]lazeltool.Tool` → ADK
    `functiontool` → callbacks лимитов/таймаутов;
-   ADK: `openaimodel` → `llmagent` → `runner` → session service;
-   HTTP-сервер, metrics listener, OTel hooks;
-   lifecycle-хуки `Fx`-компонентов, зарегистрированные через
    `lc.Append(fx.Hook{...})` (например, пул БД с
    `OnStop: pool.Close`, OTel с `OnStop: stop`).

Провайдеры runtime используют стандартные FX-паттерны:

-   обёртки-стартеры для блокирующихся `Start(ctx)` компонентов и
    фоновых горутин: запуск через `fx.Invoke` в `OnStart`, отмена через
    `OnStop`;
-   `Shutdowner` для инициирования graceful shutdown из фоновой задачи:
    критичная ошибка фоновой горутины логируется и переводит приложение
    в штатную остановку, а не `os.Exit`.

#### 9.5.3. Жизненный цикл инструментов в графе

Пользователь по-прежнему не видит FX. Публичный контракт --- методы
`OnStart(context.Context) error` / `OnStop(context.Context) error` на
инструменте (раздел 6.2.1) и `io.Closer`. Runtime связывает их с FX:

-   при конструировании инструмента (в провайдере FX) для каждого
    инструмента, реализующего `OnStart`/`OnStop`/`io.Closer`,
    регистрируется `fx.Hook`:
    -   `OnStart`: `tool.OnStart(ctx)`; при ошибке --- rollback всего
        приложения (FX откатывает уже запущенные хуки);
    -   `OnStop`: `tool.OnStop(ctx)` затем `Close()`, с graceful-таймаутом;
        ошибки агрегируются, но не мешают остановке остальных.
-   порядок инструментов сохраняется порядком регистрации в
    `runtime.Options.Tools`; FX сам гарантирует обратный порядок
    `OnStop`;
-   отключённые инструменты (`enabled: false`) в граф не попадают ---
    ни фабрика, ни хуки не вызываются;
-   инструмент не может зарегистрировать произвольные fx-компоненты в
    MVP: для фоновых процессов он запускает горутины внутри `OnStart` и
    останавливает их в `OnStop`. Возможное расширение --- `deps.Lifecycle()`
    (доступ к хукам из `LazelTools`), но не в MVP.

#### 9.5.4. Порядок остановки и таймауты

Graceful shutdown инициируется SIGTERM/SIGINT (или критичной фоновой
ошибкой через `Shutdowner`). FX останавливает хуки в обратном порядке
регистрации; для управляемого порядка runtime регистрирует внутренние
компоненты так, чтобы остановка шла сверху вниз:

1.  readiness → not ready; HTTP-сервер перестаёт принимать новые запросы
    и дренирует in-flight запросы (`http.read_timeout`/grace period).
2.  Отмена контекста «приёма»: новые вызовы модели/инструментов не
    начинаются, активные запросы завершаются по контексту.
3.  Остановка фоновых процессов инструментов и других runtime-компонентов
    (`OnStop`/`Close`, OTel flush).
4.  Закрытие ADK runner/session service и освобождение остальных
    ресурсов.
5.  Финальный лог о завершении.

Таймауты:

-   общий grace period процесса (`lifecycle.shutdown_timeout`, по
    умолчанию меньше k8s `terminationGracePeriodSeconds`, ориентир ---
    10–15s);
-   каждый `OnStop`/`Close` получает контекст с ограничением по
    времени (остаток grace period);
-   ошибки остановки не отменяют попытку остановить остальные
    компоненты; итоговая ошибка логируется.

#### 9.5.5. Тестирование

-   `fx.ValidateApp` с fake-провайдерами для проверки графа;
-   unit-тесты `runtime/lifecycle`: порядок `OnStart`/`OnStop`, rollback
    при ошибке старта, агрегация ошибок `OnStop`, `Closer` после
    `OnStop`;
-   тест на отсутствие утечек горутин после остановки процесса.

## 10. Конфигурация

### 10.1. Build-time configuration

В build artifacts включаются:

-   имя и описание;
-   provider и имя модели по умолчанию;
-   содержание системного промпта;
-   список инструментов и их namespace;
-   несекретные defaults из `config_defaults` агента и инструментов;
-   версия схемы descriptor-а;
-   безопасные defaults runtime (порты, таймауты, лимиты).

Секреты, API-ключи и пароли в build artifacts не включаются.

### 10.2. Runtime configuration

Конфигурация строится на собственном пакете `runtime/config` (viper +
mapstructure + pflag):

-   структура `AgentConfig` реализует интерфейс `config.Config`
    (`EnvPrefix()`, `DefaultConfig()`, `LoggerLevel()`,
    `LoggerOutputStyle()`) и встраивает `zlog.Config` через
    `mapstructure:",squash"`;
-   defaults --- YAML, собранный из runtime defaults, descriptor-а и
    `config_defaults` агента/инструментов; встраивается в бинарник через
    `//go:embed` (`embedsrcs` в `go_library`);
-   путь к пользовательскому конфигурационному файлу задаётся флагом
    `-c/--config` (pflag);
-   префикс environment variables --- `LAZEL` по умолчанию, переопределяется
    атрибутом `lazel_agent(env_prefix = ...)` (нормализуется в
    UPPER_SNAKE_CASE и передаётся в `config.LoadWithOptions` через
    `Options.EnvPrefix`); имена формируются из секций и полей:
    `<PREFIX>_<SECTION>_<FIELD>` (точки и дефисы в именах ключей
    заменяются на `_`); для собственных секций используются
    snake_case-ключи;
-   встроенные decode hooks `runtime/config`: уровень `zlog`,
    `url.URL`, `time.Duration`, `[]string` через запятую,
    `encoding.TextUnmarshaler`; при необходимости добавляются
    tool-specific хуки.

Пример эффективной конфигурации по умолчанию:

``` yaml
logger:
  level: "info"
  outputStyle: "json"   # ключи секции logger - из runtime/zlog

http:
  listen_addr: ":8080"
  max_body_bytes: 1048576
  read_header_timeout: "5s"
  read_timeout: "30s"
  write_timeout: "0s"
  idle_timeout: "60s"

metrics:
  listen_addr: ":9090"

model:
  base_url: ""
  api_key: ""            # только runtime, json:"-"
  name: ""               # пусто -> значение из descriptor
  parameters: ""         # JSON с параметрами Chat Completions

tools:
  search:
    enabled: true
    timeout: "10s"
    max_result_bytes: 65536
    # поля конкретного инструмента из его config_defaults
    endpoint: ""
    api_key: ""          # только runtime, json:"-"

limits:
  max_model_calls: 16
  max_tool_calls: 32
  request_timeout: "2m"
```

Примеры environment variables:

``` text
LAZEL_HTTP_LISTEN_ADDR
LAZEL_LOGGER_LEVEL
LAZEL_MODEL_BASE_URL
LAZEL_MODEL_API_KEY
LAZEL_MODEL_NAME
LAZEL_TOOLS_SEARCH_API_KEY
LAZEL_TOOLS_SEARCH_TIMEOUT
LAZEL_LIMITS_MAX_TOOL_CALLS
```

Валидация конфигурации (`Config.Validate()`) собирает все ошибки сразу и
завершает запуск до открытия порта с понятным сообщением.
`config.Log(ctx, cfg)` логирует эффективную конфигурацию; секретные поля
обязаны иметь тег `json:"-"`, а runtime тестирует отсутствие секретов в
логах.

Инструменты получают конфигурацию через `deps.LoadConfig("<name>", &cfg)`:
namespace совпадает с именем `lazel_tool`. Ключи и defaults инструмента
объявляются в его `config_defaults` YAML, что одновременно служит
схемой для валидации/переопределений. Runtime автоматически добавляет в
defaults для каждого `tools.<name>` служебные поля `enabled`, `timeout`
и `max_result_bytes`. Инструмент может быть отключён через
`tools.<name>.enabled: false`.

Прямой поддержки `*_FILE` в `runtime/config` нет. Для секретов
поддерживаются env/файл конфигурации и, при необходимости, точечный
helper для явных file-полей (например, `model.api_key_file`). Это
относится к этапу 2 и не является универсальной системой секретов.

### 10.3. Приоритеты конфигурации

Используется стандартный порядок `runtime/config` (последующий источник
перекрывает предыдущий):

1.  встроенные defaults (runtime + descriptor + `config_defaults`);
2.  файл конфигурации, переданный через `-c/--config`;
3.  environment variables с префиксом агента (`LAZEL` или `env_prefix`);
4.  флаги командной строки (pflag).

Секреты никогда не должны попадать в generated descriptor, build logs
или OCI labels.

## 11. HTTP API

Для MVP предлагается HTTP + JSON с SSE для streaming. Так как в MVP
один агент на процесс, неймспейс `/agents/{name}` в пути не
используется.

Предварительный API:

| Метод | Путь          | Назначение                       |
|-------|---------------|----------------------------------|
| `POST` | `/v1/run`    | Выполнить запрос и вернуть ответ |
| `POST` | `/v1/stream` | Выполнить запрос с SSE           |
| `GET`  | `/healthz`   | Liveness                         |
| `GET`  | `/readyz`    | Readiness                        |
| `GET`  | `/metadata`  | Метаданные агента (descriptor)   |

Ориентировочный контракт:

``` json
POST /v1/run
{
  "input": "Найди документацию по X",
  "session_id": "optional-session-id"
}
```

``` json
{
  "session_id": "optional-session-id",
  "output": "Ответ агента"
}
```

Для `/v1/stream` используется `text/event-stream`; события `delta`
(`{"delta":"...","session_id":"..."}`), `done` (`{"session_id":"..."}`),
`error` (`{"error":"..."}`); при streaming за прокси/nginx выставляется
`X-Accel-Buffering: no`. Сервер реализован на `runtime/server`
(`NewHandler`/`New`), лимит тела --- `http.max_body_bytes`, таймаут
запроса --- `limits.request_timeout`, graceful shutdown ---
`shutdown.timeout`.

### 11.1. Сессии и состояние

ADK требует session service и идентификаторы пользователя/сессии.
Для MVP:

-   контракт по умолчанию --- **stateless**: если `session_id` не
    передан, запрос выполняется в эфемерной in-memory сессии;
-   если `session_id` передан --- используется in-memory сессия с этим
    идентификатором (для многоходовых диалогов в пределах жизни
    процесса), с ограничением размера/TTL;
-   история диалогов не персистится и теряется при рестарте;
-   при нескольких репликах без sticky sessions многоходовые диалоги
    не гарантируются; подключаемый persistent/session store ---
    отдельный этап.

Это должно быть явно отражено в документации API, чтобы MVP не
обещал неявное долговременное хранение истории.

Контракт request/response, семантика session state, cancellation,
ошибки и формат SSE должны быть отдельной спецификацией до стабилизации
API.

### 11.2. Transport abstraction

Внутренний runtime не должен зависеть от конкретного HTTP handler. Это
позволит в будущем добавить gRPC, A2A или MCP transport без
переписывания агентной логики. В качестве ориентира: существующие
агенты используют A2A (`a2aproject/a2a-go/v2`, JSON-RPC, agent card
`/.well-known/agent-card.json`).

### 11.3. Авторизация и аутентификация (дизайн)

**Статус:** базовый срез реализован в v0.9: публичный пакет
`runtime/auth` (`Authenticator`, `Principal`, `PrincipalFromContext`),
встроенный `BearerAuthenticator` (constant-time сравнение, `auth.tokens`/
`auth.tokens_file`/`LAZEL_AUTH_TOKENS`), middleware в `runtime/server`,
конфиг `auth.*` (по умолчанию выключен), коды `401`/`403`, публичные
`/healthz` и `/readyz`. Пользовательская реализация передаётся через
`server.Options{Authenticator: ...}`. Авторизация инструментов (policy по
`Principal`) и режимы `jwt`/`trusted_header` остаются на следующие этапы.

#### Цели

-   защитить HTTP API агента (`/v1/run`, `/v1/stream`, `/metadata`) от
    неавторизованных вызовов, не ломая локальный запуск и тесты;
-   передать аутентифицированного принципала (`subject`, роли/scopes,
    claims) в контекст запроса --- задел для авторизации инструментов,
    аудита и политик;
-   поддержать проверку JWT/OIDC и/или статического API-ключа без
    внешних зависимостей в базовом срезе;
-   обеспечить корректные коды ответов (`401`/`403`), отсутствие утечек
    секретов в логи/ответы и предсказуемое поведение с CORS/streaming.

Не цели этого этапа: полноценный OAuth2 authorization server, RBAC-движок
инструментов, mTLS-терминация в приложении, управление пользователями и
сессиями, «универсальная система секретов» (раздел 2.2).

#### Термины и модель

-   **Аутентификация** --- проверка подлинности вызывающего (кто он).
-   **Авторизация** --- проверка прав принципала на действие/инструмент.
-   **Принципал (Principal)** --- результат аутентификации:
    `Subject` (стабильный id, например `oid`/`sub`), `Source` (`api_key`,
    `jwt`, `trusted_header`, `none`), `Scopes/Roles`, `Claims`,
    `Anonymous bool`.
-   **Policy** --- правило, связывающее principal и операцию
    (endpoint, tool name) с решением allow/deny.

Принципал хранится в `context.Context` запроса и доступен через
`auth.PrincipalFromContext(ctx)` (пакет `runtime/auth`). Если
аутентификация выключена, принципал помечается как `anonymous` с
`Source="none"`; это позволяет единообразно логировать и в будущем
применять deny-by-default policy.

#### Конфигурация

``` yaml
auth:
  enabled: false                 # по умолчанию выключено (совместимость с MVP)
  mode: api_key                  # api_key | jwt | trusted_header | none
  api_keys: []                   # список ключей (секреты, json:"-"), либо env
  header: "Authorization"        # где искать креды: Authorization / X-API-Key
  jwt:
    issuer: ""                   # iss, опционально
    audience: ""                 # aud, опционально
    jwks_url: ""                 # или локальный статический ключ ниже
    hmac_secret: ""              # json:"-"
    algorithms: ["RS256"]        # whitelist
  trusted_proxies: []            # CIDR источников, от которых принимаем trusted_header
  public_paths: ["/healthz", "/readyz"]  # по умолчанию health-check без auth
  reject_anonymous: true
  audit_principal: true          # логировать subject/source, не токены
```

Приоритеты и секреты подчиняются разделу 10: секретные поля имеют тег
`json:"-"`, могут приходить из env (`<PREFIX>_AUTH_API_KEYS`,
`<PREFIX>_AUTH_JWT_HMAC_SECRET`), не попадают в логи и OCI labels.
Валидация `Config.Validate()`: при `auth.enabled: true` должен быть
задан хотя бы один механизм, whitelist алгоритмов JWT не должен
содержать `none`/HS* с публичным ключом, `trusted_proxies` обязателен при
`trusted_header`.

#### Механизмы аутентификации

| Режим | Проверка | Плюсы/минусы |
|-------|----------|--------------|
| `api_key` | Сравнение `Authorization: Bearer <key>` или `X-API-Key` с набором ключей через constant-time | Просто, без сети; ключи ротируются через env/секрет-хранилище |
| `jwt` | Подпись (JWKS/статический ключ/HMAC), `exp`/`nbf`, `iss`/`aud`, whitelist alg | Интеграция с OIDC; нужен кэш/обновление JWKS и обработка недоступности провайдера |
| `trusted_header` | Доверие `X-Auth-Request-*`/`X-Forwarded-*` только с `trusted_proxies` CIDR | Работа с ingress/oauth2-proxy; небезопасно без строгой проверки источника |
| `none` | Без проверки (только при `auth.enabled: false`) | Локальная разработка/тесты; в production запрещён явной валидацией |

Общие правила:

-   Заголовок `Authorization` и сырые токены никогда не логируются;
    допускается только `source`, `subject` и (опционально) хэш/префикс
    ключа.
-   `401 Unauthorized` --- нет кредов или невалидные/просроченные;
    `403 Forbidden` --- принципал идентифицирован, но не допущен.
    Формат ошибки совместим с `/v1/run` (`{"error":"..."}`).
-   `/healthz` и `/readyz` по умолчанию `public_paths`; `/metadata` по
    умолчанию защищён, но может быть добавлен в `public_paths`.
-   `/v1/stream`: аутентификация выполняется до начала SSE; при ошибке
    возвращается JSON `401/403`, а не `event: error`. Истёкший токен в
    процессе потока не должен обрывать уже начатый ответ (проверка ---
    на входе; при необходимости --- повторная проверка на каждом
    событии не делается).
-   CORS/preflight: `OPTIONS` не требует auth, если будет включён CORS
    middleware; сам CORS в этот дизайн не входит.

#### Передача принципала в инструменты

Минимальный контракт без ломки публичного API:

-   `auth.Principal` кладётся middleware-слоем `runtime/server` в
    `context.Context` запроса до вызова `runner.Run/RunStream`.
-   `lazeltool.Deps` получает опциональный доступ через
    `auth.PrincipalFromContext(ctx)` в обработчике тула; дополнительные
    методы `Deps` не вводятся в MVP (раздел 6.2.1).
-   В будущем --- опциональный `lazeltool.Authorizer`/policy-hook:
    интерфейс `Authorize(ctx, principal, toolName, args) error`,
    который вызывается перед инструментом (`lazeltool.Limit`-обёрткой)
    и возвращает model-visible `403`-ошибку без утечки деталей.
-   В контекст же пробрасываются `request_id`/`trace_id` для аудита.

Авторизация на уровне тулов --- отдельный шаг (v0.10); в этом резе
фиксируется только принципал в контексте и middleware для HTTP API.

#### Архитектура

``` text
HTTP request
   │
   ▼
auth middleware (runtime/server)
   ├── bypass public_paths
   ├── extract credentials (Authorization / X-API-Key / trusted headers)
   ├── authenticate → Principal
   ├── on failure → 401/403 JSON, audit log
   └── attach Principal to context
        │
        ▼
server handlers (/v1/run, /v1/stream, /metadata)
   │
   ▼
runner → ADK agent → tools (PrincipalFromContext)
```

Пакет `runtime/auth` не зависит от HTTP: интерфейс
`Authenticator{Authenticate(ctx, r *Request) (Principal, error)}` и
реализации `APIKeyAuthenticator`, `JWTAuthenticator`,
`TrustedHeaderAuthenticator`; HTTP-декоратор middleware отвечает за
разбор заголовков и `401/403`. Это сохраняет transport abstraction
(11.2) и позволит переиспользовать аутентификацию для будущих
gRPC/A2A транспортов.

#### Ошибки и наблюдаемость

-   Логи: `auth result`, `principal.source`, `principal.subject` (без
    токенов), `reason` для deny (`missing_credentials`, `invalid_token`,
    `expired`, `forbidden`, `untrusted_proxy`).
-   Метрики (когда появятся): `auth_requests_total{result,mode}`,
    `auth_failures_total{reason}`.
-   Ответы 401 --- с заголовком `WWW-Authenticate: Bearer` (для bearer
    схем), тело --- `{"error":"unauthorized"}` без деталей проверки.

#### Тестирование

-   unit: constant-time сравнение ключей, парсинг/валидация JWT
    (alg whitelist, exp/nbf/iss/aud, некорректные подписи), trusted
    proxy CIDR, обход `public_paths`, `401` vs `403`.
-   integration: middleware + `runtime/server` с mock LLM; проверка, что
    `/v1/run`/`/v1/stream` без токена дают 401, с токеном --- 200,
    SSE-поток авторизуется до первого события, `/healthz` публичен.
-   проверка redaction: токены/ключи не появляются в логах и
    `config.Log`.
-   локальная разработка/тесты: `auth.enabled: false` по умолчанию;
    пример конфигурации в `docs/api.md` после реализации.

#### Открытые вопросы (продолжение раздела 18)

-   Достаточно ли `api_key`/`jwt`/`trusted_header` в базовом срезе или
    нужен только `jwt`?
-   Нужна ли мгновенная ротация ключей (hot reload) или достаточно
    рестарта/периодической перечитки env/файла?
-   Должен ли `/metadata` быть защищён по умолчанию?
-   Где хранить JWKS-кэш и как вести себя при недоступности провайдера
    (fail-closed --- по умолчанию)?

## 12. OCI image

**Статус:** реализовано в MVP (`starlark/private/image.bzl`,
`lazel_image()`).

Использовать `rules_oci` (при необходимости --- тонкая обёртка над ним).

Реализация MVP:

-   базовый образ --- `gcr.io/distroless/static-debian12:nonroot`,
    закреплён по digest multi-arch index
    `sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab`
    в `MODULE.bazel` через `oci.pull()`; для сборки закреплена
    платформа `linux/amd64` (`@distroless_static_linux_amd64`);
-   `lazel_image()` создаёт:
    -   `:<name>_image` --- `oci_image` c `entrypoint = ["/agent"]`,
        `user = "65532"` и OCI labels;
    -   `:<name>_image_layer` --- `pkg_tar`-слой с бинарником агента в
        `/agent` (mode `0555`, owner `0:0`);
    -   `:<name>_image_labels` --- генерация labels с build-time
        валидацией секретов;
    -   `:<name>_image_load` --- `oci_load` и `:<name>_image_tarball`
        --- filegroup с `output_group = "tarball"` для docker/podman;
-   labels: `org.opencontainers.image.{title,description,version,base.name,base.digest}`
    и `io.lazel.agents.{name,model,env_prefix}`; `version` закреплена
    константой `0.1.0`, `revision`/`created` в MVP не задаются, чтобы
    сохранить воспроизводимость; multi-arch --- вне MVP;
-   build-time валидатор `//tools/validator` сканирует `config_defaults`
    и descriptor на non-empty secret-like поля и высокоуверенные
    паттерны токенов; при находке сборка образа падает, а значения
    секретов не печатаются и не попадают в labels; runtime-секреты
    по-прежнему передаются через env/файл конфигурации.

Рекомендуемые свойства образа:

-   минимальный runtime base image: distroless/static, закреплённый по
    digest (при необходимости --- зеркало);
-   запуск от non-root пользователя;
-   отсутствие shell и package manager;
-   фиксированный entrypoint (бинарник агента);
-   корректная обработка SIGTERM (graceful shutdown с таймаутом меньше
    grace period Kubernetes);
-   health checks как метаданные/настройки deployment, если применимо;
-   OCI labels с версией, revision и metadata проекта;
-   отсутствие секретов и конфигурационных файлов с секретами;
-   цель `:researcher_image` собирается из `:researcher`.

Образ должен быть воспроизводимым при одинаковых inputs и закреплённых
зависимостях. Необходимость multi-arch сборки проверяется в spike.

## 13. Observability

### 13.1. Logging

Логирование --- через `runtime/zlog` (лёгкая обёртка над
`github.com/rs/zerolog`):

-   `zlog.New(serviceName, level, outputStyle)` с фиксированным полем
    `service_name`;
-   форматы вывода `json` (по умолчанию для production) и `console`
    (локальная разработка);
-   логгер кладётся в контекст запроса (`log.WithContext(ctx)`), внизу
    стека доступен через `zlog.FromContext(ctx)`.

Runtime должен логировать:

-   startup/shutdown и версию/имя агента;
-   входящие request metadata без утечки чувствительных данных;
-   длительность запросов;
-   ошибки провайдера и инструментов;
-   вызовы инструментов и их длительность; поля `tool`, `duration_ms`,
    `result_count`, `reason`.

Содержимое промптов, пользовательских запросов и результатов
инструментов не должно логироваться по умолчанию. Для debug logging
нужна явная настройка и предупреждение о возможной утечке данных.
Логирование эффективной конфигурации --- через `config.Log` с
исключением секретных полей (`json:"-"`) и тестом на redaction.

### 13.2. Metrics

Минимальный набор (ориентир --- `prometheus/client_golang`):

-   количество запросов;
-   длительность запросов;
-   количество ошибок;
-   количество и длительность вызовов инструментов;
-   количество токенов, если провайдер/ADK предоставляет достоверные
    данные;
-   ошибки и latency LLM provider.

Отдельный listener для `/metrics` (`metrics.listen_addr`, по умолчанию
`:9090`) позволяет безопасно снимать метрики без публикации API. Не следует обещать token metrics для всех провайдеров,
если usage metadata отсутствует.

### 13.3. Tracing

Предусмотреть OpenTelemetry hooks для request lifecycle, model calls и
tool calls. Конкретный уровень автоматической инструментализации зависит
от возможностей ADK и провайдера; в MVP достаточно hooks/точки
расширения, полноценная интеграция --- этап 2.

## 14. Безопасность

1.  Секреты передаются только во время выполнения (env, файл
    конфигурации, точечный file-helper).
2.  Runtime не должен выводить секреты в логи; секретные поля имеют
    тег `json:"-"`, `config.Log` не должен их печатать.
3.  HTTP API по умолчанию не должен считаться защищённым внешним
    ingress. Аутентификация и TLS могут предоставляться инфраструктурой
    или подключаемым middleware; встроенный механизм проектируется в
    разделе 11.3 (дизайн v0.9, реализация --- этап 2).
4.  Нужны ограничения размера запросов (`http.max_body_bytes`),
    заголовков/таймаутов чтения и таймауты на запрос.
5.  Нужна отмена работы по `context.Context`.
6.  Пользовательские tools исполняются с правами процесса агента;
    изоляция tool-ов не гарантируется.
7.  OCI image запускается от non-root пользователя.
8.  Нельзя выполнять неявные сетевые операции на этапе Bazel build.
9.  Нужно определить политику логирования prompt/input/output и
    redaction.
10. Лимиты вызовов модели/инструментов и размеров результатов ---
    базовая защита от зацикливания и переполнения контекста/памяти.
11. Жизненный цикл процесса и фоновых горутин централизован в runtime
    (Uber Fx, раздел 9.5): пользовательский код не управляет `main`, а
    участвует в старте/остановке через `OnStart`/`OnStop` инструментов.

## 15. Тестирование

### 15.1. Unit tests

-   runtime config parsing: defaults, файл, env, флаги, приоритеты;
-   redaction секретов при логировании конфигурации;
-   HTTP handlers и SSE;
-   lifecycle и graceful shutdown: fx-граф (`fx.ValidateApp`), порядок
    `OnStart`/`OnStop` инструментов, rollback, агрегация ошибок,
    `Closer` после `OnStop`, отсутствие утечек горутин;
-   tool adapters, контракт `LazelTools`, `LoadConfig`;
-   schema generation через ADK `functiontool`;
-   лимиты, таймауты, политика ошибок инструментов;
-   error mapping.

### 15.2. Bazel integration tests

-   анализ корректного `lazel_agent()` target;
-   ошибки отсутствующего prompt/конфигурации;
-   ошибки неизвестного tool target;
-   отклонение `lazel_tool`, если `library` не `go_library`;
-   ошибка компиляции при отсутствии `LazelTools` в библиотеке;
-   проверка generated descriptor и эффективной конфигурации;
-   сборка binary и OCI image;
-   проверка воспроизводимости outputs;
-   сборка в отдельном пользовательском bzlmod-репозитории с
    подключением runtime.

### 15.3. Agent behavior tests

В будущем можно добавить `lazel_test()` и YAML-сценарии, проверяющие:

-   регистрацию ожидаемого инструмента;
-   передачу корректных аргументов;
-   обработку ошибок;
-   поведение при mock LLM (локальный OpenAI-совместимый сервер);
-   простые критерии ответа.

Для MVP достаточно тестов runtime и integration tests сборки, плюс
локальный mock OpenAI-совместимый сервер для детерминированных тестов
tool-calling цикла без внешних credentials.

## 16. Зависимости и технологии

| Область             | Технология                                                                 |
|---------------------|----------------------------------------------------------------------------|
| Язык runtime        | Go (версия фиксируется toolchain-ом)                                       |
| Agent framework     | Google ADK for Go v2: `google.golang.org/adk/v2` (`llmagent`, `functiontool`, `runner`, `session`) |
| LLM provider (MVP)  | OpenAI-совместимый Chat Completions через `model/openaimodel` + `github.com/openai/openai-go/v3`; типы `google.golang.org/genai` |
| Config              | `runtime/config` (viper, mapstructure, pflag) + embedded YAML               |
| Logging             | `runtime/zlog` (обёртка над `github.com/rs/zerolog`)                        |
| Metrics             | `github.com/prometheus/client_golang`                                       |
| Lifecycle / DI      | Uber Fx (`go.uber.org/fx`) внутри runtime; пользовательский API --- `OnStart`/`OnStop` у инструментов |
| Build system        | Bazel + bzlmod                                                             |
| Go rules            | `rules_go`                                                                 |
| OCI packaging       | `rules_oci`                                                                |
| Base image          | distroless/static (pinned by digest, зеркало при необходимости)            |
| API                 | HTTP + JSON                                                                |
| Streaming           | SSE                                                                        |
| Telemetry           | OpenTelemetry hooks (этап 2)                                               |
| Internal descriptor | JSON с версионируемой схемой                                               |
| Future transports   | A2A (`a2aproject/a2a-go/v2`), gRPC, MCP --- вне MVP                        |

Конкретные версии фиксируются в `MODULE.bazel`/`go.mod`.

### 16.1. Ориентиры

-   Конфигурация: embedded `config.yml` через `//go:embed`/`embedsrcs`,
    `EnvPrefix`, флаг `-c`, decode hooks, `Config.Validate()` с
    объединением ошибок, `config.Log`, секреты с `json:"-"`,
    логирование через контекст.
-   Инструменты: `functiontool.New` с типизированными аргументами и
    тегами `jsonschema`, лимиты вызовов, параметры модели через
    allowlist (отказ от неизвестных ключей, различие явного нуля и
    отсутствия параметра, ограничение `max_completion_tokens`).
-   Runtime: ADK-agent и `runner`, ограниченные in-memory сессии на
    задачу, логирование вызовов инструментов с `tool`, `duration_ms`,
    `result_count`, `reason`, graceful shutdown HTTP, A2A как ориентир
    для будущих транспортов.
-   OCI: `rules_oci` + `oci_image` с `srcs`, `entrypoint`,
    `exposed_ports`, labels.
-   Жизненный цикл: Uber Fx (`Lifecycle`, `Hook`, `Shutdowner`),
    провайдеры с `lc.Append(OnStop)`, `fxevent.Logger` поверх zerolog,
    `ValidateApp` --- ориентир для `runtime/lifecycle` (см. 9.5).

## 17. План реализации

### Этап 0. Технический spike

Цель --- подтвердить ключевые технические гипотезы до проектирования
стабильного API.

Уже известно из референсов (не проверено в lazel-контексте):

-   ADK v2 `functiontool.New` работает с типизированными структурами и
    тегами `jsonschema`;
-   `model/openaimodel` с Chat Completions работает с
    OpenAI-совместимым шлюзом;
-   `runtime/config` + `runtime/zlog` покрывают слоистую конфигурацию,
    логирование и redaction секретов;
-   `rules_oci` позволяет собрать образ с бинарником и entrypoint.

Проверить в рамках lazel-agents:

-   собрать минимальный Go ADK v2 agent и запустить через `runner` с
    in-memory session service, включая streaming и отмену запроса;
-   проверить поведение ADK при ошибке инструмента (как ошибка
    попадает к модели);
-   проверить `lazel_tool()` как обёртку над `go_library`: получение
    `importpath` из провайдера `rules_go` (или необходимость явного
    атрибута), подключение сгенерированного bootstrap к пользовательской
    библиотеке, ошибку компиляции при отсутствии `LazelTools`;
-   проверить генерацию bootstrap/descriptor/эффективной конфигурации
    силами Starlark и встраивание `prompt.md`/`config.yml` через
    `embedsrcs`/`//go:embed`;
-   проверить поставку runtime в отдельный пользовательский
    bzlmod-репозиторий (MODULE.bazel + go.mod/go_deps, override-ы,
    gopls/`go test`);
-   проверить слияние `config_defaults` агента и инструментов, env
    override `LAZEL_TOOLS_<NAME>_<FIELD>`, отключение инструмента;
-   собрать Go binary через `rules_go` и OCI image через `rules_oci` на
    distroless/static, pinned by digest, non-root, проверить
    воспроизводимость и (при необходимости) multi-arch;
-   поднять локальный mock OpenAI-совместимый сервер для запуска и
    тестов без API-ключа;
-   проверить `bazel run` с передачей `-c` и env.

**Результат:** минимальный end-to-end пример и список подтверждённых
ограничений.

### Этап 1. Минимальный вертикальный срез

-   публичные макросы `lazel_agent()` и `lazel_tool()`;
-   контракт `LazelTools(lazeltool.Deps)` с typed-инструментами и
    конфигурацией из namespace;
-   prompt file, `config_defaults` агента и инструментов;
-   generated descriptor, bootstrap и эффективная конфигурация;
-   runtime на `runtime/config` + `zlog` с OpenAI-compatible provider;
-   in-memory сессии и лимиты вызовов модели/инструментов;
-   HTTP `/v1/run`, `/healthz`, `/readyz`, `/metadata`;
-   цели `:agent` (binary) и `:agent_image` (OCI distroless);
-   слоистая конфигурация (defaults → файл → env → flags), отключение
    инструментов, таймауты/лимиты инструментов;
-   структурированные логи и graceful shutdown.

**Результат:** пользователь может собрать и запустить одного агента.

### Этап 2. Готовность к реальному использованию

-   SSE streaming;
-   graceful shutdown с тестами;
-   request timeouts и body limits;
-   tool error handling и panic recovery;
-   метрики Prometheus и OpenTelemetry hooks;
-   встроенная аутентификация HTTP API (раздел 11.3: api_key/JWT/trusted
    headers, принципал в контексте) и документация по секретам;
-   документация по секретам и deployment;
-   helper для file-based секретов (`*_file`);
-   примеры с внешним API и зависимостями инструмента.

### Этап 3. Developer experience

-   более точная build-time validation (при необходимости --- Go
    validator);
-   улучшенные сообщения об ошибках;
-   локальный режим разработки с mock LLM;
-   тесты инструментов и runtime;
-   agent behavior test API;
-   расширение списка LLM providers (включая нативный Gemini через ADK,
    если понадобится).

### Этап 4. Расширение экосистемы

-   multi-agent composition;
-   MCP external tools;
-   A2A/gRPC transports;
-   middleware extension points;
-   pluggable/persistent session service;
-   Kubernetes/Helm integration;
-   дополнительные model definitions.

## 18. Открытые вопросы

Принято в версии 0.4:

-   `lazel_tool()` --- обёртка над `go_library` с контрактом
    `LazelTools`; пользовательский API не зависит от ADK;
-   схема аргументов строится ADK `functiontool` из типизированных
    структур;
-   `:agent` --- бинарник, `:agent_image` --- OCI-образ на
    distroless/static;
-   `protocol` и свободный `config = dict` убраны из публичного API;
-   HTTP API без `/agents/{name}`: `/v1/run`, `/v1/stream`;
-   конфигурация --- `runtime/config` (viper + mapstructure + pflag) +
    embedded YAML + env/флаги;
-   логирование --- `runtime/zlog` (обёртка над zerolog); секреты не
    логируются;
-   runtime использует только открытые зависимости (viper, zerolog,
    Uber Fx, ADK v2), без приватных Go-модулей;
-   конфигурация инструментов --- namespace `tools.<name>`, defaults из
    `config_defaults`, env-переопределения, лимиты и отключение;
-   жизненный цикл runtime и фоновых горутин --- Uber Fx внутри runtime;
    публичный контракт для инструментов на MVP --- `OnStart`/`OnStop`
    (и `io.Closer`), без `deps.Lifecycle()`/`deps.Go()`.

Остаётся решить до стабилизации API:

1.  **Tool wrapper importpath:** какое поле провайдера `rules_go`
    использовать для получения `importpath`; нужен ли запасной явный
    атрибут `importpath` у `lazel_tool()`.
2.  **Поставка runtime:** подтвердить модель из 7.3 (bzlmod-модуль +
    Go-модуль, `go_deps`/override-ы).
3.  **Model API:** подтвердить формат `openai/<model>` и правило
    runtime-переопределения имени модели (`model.name` поверх
    descriptor-а).
4.  **Agent state:** подтвердить stateless/in-memory сессии как MVP и
    формат `session_id`; определить, когда нужен подключаемый session
    service.
5.  **Image base:** подтвердить distroless/static (pinned digest,
    при необходимости зеркало) и необходимость multi-arch.
6.  **Секреты из файлов:** нужен ли единый helper `*_file` для
    `model.api_key` и конфигурации инструментов в MVP или достаточно
    env/файла конфигурации.
7.  **Escape hatch для ADK:** нужна ли форма `lazeltool.ADK(...)` уже в
    MVP или достаточно отложить.
8.  **Public API stability:** схема версионирования Starlark API,
    Go-модуля и `schema_version` descriptor-а, правила совместимости.
9.  **Build-time validation:** достаточно ли runtime-проверки
    `functiontool.New` или нужен отдельный Go validator на этапе
    сборки.
10. **Fx в MVP:** подтвердить на spike доступность `go.uber.org/fx` в
    `rules_go`/bzlmod и приемлемость размера бинарника; оценить, когда
    (и нужно ли) добавлять `deps.Lifecycle()` для регистрации
    хуков/фоновых задач инструментом вне `OnStart`/`OnStop`.
11. **Аутентификация/авторизация HTTP API:** подтвердить минимальный
    набор режимов (`api_key`/`jwt`/`trusted_header`), поведение
    JWKS-кэша при недоступности провайдера (fail-closed) и политику
    защиты `/metadata`; детали --- в разделе 11.3.

## 19. Критерии готовности MVP

MVP можно считать готовым, если в отдельном пользовательском репозитории
можно:

1.  Подключить `lazel-agents` через `MODULE.bazel` и Go-модуль
    (`go.mod`/`go_deps`).
2.  Объявить агента через `lazel_agent()` в `BUILD.bazel`.
3.  Указать системный промпт отдельным файлом.
4.  Реализовать инструмент как `go_library` с `LazelTools` без прямой
    зависимости от ADK API.
5.  Задать конфигурацию инструмента через `config_defaults` и
    переопределить её env-переменной.
6.  Собрать бинарник командой `bazel build` (цель `:agent`).
7.  Получить OCI image на distroless/static (цель `:agent_image`).
8.  Запустить бинарник локально с env-переменными и `-c`.
9.  Отправить HTTP запрос `POST /v1/run` и получить ответ агента.
10. Проверить liveness/readiness и `/metadata`.
11. Получить структурированные логи без секретов.
12. Завершить процесс корректно по SIGTERM (включая `OnStop`/`Close`
    инструментов и остановку фоновых горутин).

## 20. Итог

`lazel-agents` должен предоставить разработчику короткий путь от
декларации до работающего сервиса:

``` text
BUILD.bazel + prompt.md + Go tools (go_library)
                  |
                  v
             bazel build
                  |
                  v
        Go binary + OCI image
                  |
                  v
          Deploy and run
```

Главная ценность проекта --- не в замене Google ADK или Bazel, а в
устранении повторяющейся интеграционной работы между ними.

Успех MVP определяется не количеством поддерживаемых возможностей, а
тем, насколько коротким и понятным будет путь от пустого Bazel package
до работающего агента.

## 21. История изменений

### 0.9 --- 2026-12-29

-   Реализован базовый срез аутентификации HTTP API (раздел 11.3):
    пакет `runtime/auth` (`Authenticator`, `Principal`,
    `PrincipalFromContext`), встроенный Bearer-authenticator (constant-time,
    `auth.tokens`/`tokens_file`/`LAZEL_AUTH_TOKENS`), middleware в
    `runtime/server`, конфиг `auth.*` (по умолчанию выключен), `401/403`,
    публичные `/healthz`/`/readyz`, перед `server.Options.Authenticator`
    для пользовательских реализаций и аудит без токенов.
-   Дизайн режимов `jwt`/`trusted_header` и авторизации инструментов по
    `Principal` остаётся на следующие этапы.
-   Обновлены раздел 14 (безопасность), план этапа 2, открытые вопросы
    и критерии тестирования.

### 0.8 --- 2026-12-29

-   Реализована глава 12 (OCI image): `oci.pull` для
    `distroless/static-debian12:nonroot` (pinned by digest,
    `linux/amd64`) и `use_repo` в `MODULE.bazel`.
-   `lazel_agent()` создаёт `:<name>_image` (`oci_image`,
    `entrypoint = ["/agent"]`, `user = "65532"`, OCI labels),
    `:<name>_image_tarball`/`:<name>_image_load` и слой
    `:<name>_image_layer` (`pkg_tar`, `/agent`).
-   Добавлен build-time валидатор `tools/validator`: проверка
    `config_defaults` и descriptor на секреты до генерации labels и
    сборки образа; значения секретов не выводятся в ошибках.

### 0.7 --- 2026-12-29

-   Реализован `runtime.Run` на Uber Fx: конфиг (`LoadWithOptions` +
    `EnvPrefix`), `zlog`, ADK v2 (`openaimodel`/`llmagent`/`runner`/
    in-memory session), инструменты через `lazeltool`/`functiontool`,
    HTTP-сервер, graceful shutdown, `-c/--config`.
-   HTTP API: `/healthz`, `/readyz`, `/metadata`, `/v1/run`,
    `/v1/stream` (SSE: `delta`/`done`/`error`, `X-Accel-Buffering: no`).
-   Операционные ограничения инструментов: `lazeltool.Limit`
    (таймаут, `MaxResultBytes`, `MaxToolCalls`), panic recovery,
    `limits.max_model_calls` → ADK `RunConfig.MaxLLMCalls`.
-   Добавлены `tests/e2e/mock_llm.py` (OpenAI-совместимый mock с
    tool-calling и stream) и unit-тесты `runtime/server`,
    `runtime/lazeltool`.

### 0.6 --- 2026-12-29

-   Добавлен атрибут `lazel_agent(env_prefix = ...)`: переопределяемый
    префикс environment variables агента. По умолчанию `LAZEL`;
    нормализуется в UPPER_SNAKE_CASE и валидируется макросом.
-   Нормализованный префикс попадает в descriptor и bootstrap
    (`runtime.Options.EnvPrefix`); `runtime/config` получил
    `LoadWithOptions(..., Options{EnvPrefix})` и
    `AgentConfig.SetEnvPrefix`.

### 0.5 --- 2026-12-29

-   В `lazel_agent()` промпт задаётся одним из двух атрибутов:
    `instruction` (inline-строка в `BUILD.bazel`) или `instruction_src`
    (файл). Макрос валидирует, что задан ровно один из них.
-   Inline-стратегия попадает в descriptor и сгенерированный `main.go`;
    файл встраивается через `//go:embed` (`embedsrcs`).

### 0.4 --- 2026-12-29

-   Убраны ссылки на приватные/внутренние библиотеки и репозитории;
    конфигурация и логирование --- собственные пакеты `runtime/config`
    (viper + mapstructure + pflag) и `runtime/zlog` (обёртка над
    zerolog). Runtime использует только открытые зависимости.
-   Убраны привязки к конкретным внутренним сервисам в ориентирах;
    раздел 16.1 переписан на общие ориентиры.

### 0.3 --- 2026-12-29

-   Добавлен раздел 9.5: жизненный цикл runtime и фоновых горутин
    строится на Uber Fx внутри runtime:
    `Lifecycle`/`Hook`/`Shutdowner`, `Starter`/`GoStarter`-паттерны,
    `fxevent.Logger` поверх zlog, `ValidateApp`; порядок остановки
    процесса и таймауты.
-   Добавлен раздел 6.2.1: публичный контракт инструмента для
    жизненного цикла в MVP --- методы `OnStart(context.Context) error` /
    `OnStop(context.Context) error` и `io.Closer` (закрывается после
    `OnStop`); `deps.Lifecycle()`/`deps.Go()` в MVP не вводятся.
-   Уточнены структура `runtime/lifecycle`, тестирование, ориентиры
    зависимостей, критерии готовности MVP и открытые вопросы (Fx в MVP).

### 0.2 --- 2026-12-29

-   `agent_tool(src, method)` заменён на `lazel_tool()` --- обёртку над
    `go_library` с контрактом `LazelTools(lazeltool.Deps)`. Убраны
    парсинг исходников, генерация адаптеров и `method`; описания и
    реализация инструментов живут в Go-коде.
-   Зафиксирована семантика целей: `:agent` --- исполняемый бинарник
    (для `bazel run`), `:agent_image` --- OCI-образ на
    distroless/static.
-   Из публичного API убраны атрибут `protocol` и свободный
    `config = dict`; добавлены `config_defaults` (YAML) и слоистая
    конфигурация `runtime/config` с порядком defaults → файл → env →
    flags.
-   HTTP API упрощён: `/v1/run`, `/v1/stream` без `/agents/{name}`;
    описаны stateless/in-memory сессии и ограничения MVP.
-   Добавлена гибкая конфигурация инструментов: namespace
    `tools.<name>`, defaults из `config_defaults`, env-переопределения
    `LAZEL_TOOLS_<NAME>_<FIELD>`, включение/отключение инструмента,
    таймауты, лимиты результатов и вызовов, политика ошибок.
-   Добавлен раздел о поставке runtime в пользовательский репозиторий
    (bzlmod-модуль + Go-модуль через `go_deps`/override).
-   Логирование переведено на `runtime/zlog` (zerolog), конфигурация ---
    на `runtime/config` (viper + mapstructure + pflag); секреты
    исключаются из логов тегом `json:"-"`.
-   Обновлены зависимости и spike-план с опорой на ADK v2,
    `functiontool`, `openaimodel`, graceful shutdown, лимиты вызовов,
    A2A как ориентир для будущих транспортов.
