# Типизированный контракт lazel-agents — Design

**Статус:** реализовано в рабочем дереве (этапы 1–3; релиз 0.3.0).
**Целевая версия:** 0.3.x (с поэтапным внедрением).
**Отправная точка:** `lazel-agents` 0.2.1 и опыт переноса Niff (`niff-lazel`).

## 1. Цель и контекст

После переноса Niff на `lazel-agents` выяснилось, что платформа уже снимает
большую часть инфраструктурной обвязки (ADK, HTTP/SSE, конфиг, lifecycle,
OCI), но публичный контракт между плагинами, инструментами и runtime остаётся
**строково-типизированным** (`stringly typed`):

- сервисы: `Provide(deps, "niff.graph", svc)` / `Resolve[*graph.Service](deps, "niff.graph")`;
- конфиг: `deps.LoadConfig("niff_core", &cfg)` + `mapstructure`;
- контекст хода: `Metadata map[string]string` и ручной `strconv.ParseInt`;
- артефакты: `SetArtifact(ctx, "proposals", value)` и `Artifacts map[string]any`
  с ручным JSON-декодированием у потребителя.

Ошибки в именах ключей, типах сервисов, формате metadata и форме артефактов
обнаруживаются только в runtime, часто уже после запуска. Цель — перенести эти
проверки на этап компиляции Go-кода и сделать публичный API платформы
типобезопасным, не превращая lazel в тяжёлый DI-фреймворк и не таща в runtime
доменные типы Niff.

## 2. Принципы

1. **Go-типы — источник истины для ключей и значений.** Starlark по-прежнему
   выбирает состав агента (tools/plugins), но не описывает Go-схемы.
2. **Типы в ядре — только универсальные.** `Key[T]`, `ServiceKey[T]`,
   `ArtifactKey[T]`; доменные типы (`graph.Service`, `int64 chat_id`) живут в
   коде приложения и передаются как параметры generic-типов.
3. **JSON-граница остаётся JSON-границей.** HTTP API и SSE по-прежнему
   принимают/отдают JSON; typed API кодирует/декодирует значения на границе,
   сохраняя совместимый wire-формат.
4. **Обратная совместимость где возможно, но без вечной поддержки двух API.**
   До 1.0 допускается breaking change в 0.3.0 с переходным периодом и
   deprecated-хелперами.
5. **Fail fast.** Ошибка конфигурации/отсутствующего сервиса должна возникать
   при старте до поднятия HTTP-сервера; ошибка типа — при компиляции.
6. **Никакой магии reflection в горячем пути инструментов.** Reflection
   допустим при загрузке конфига и приведении JSON; в вызовах tool — обычный
   type assertion.

## 3. Типизированный контекст хода (`runcontext.Key[T]`)

### 3.1. Проблема

Сейчас транспорт (Telegram-плагин) заполняет
`agentapi.Request.Metadata map[string]string`, а инструменты читают:

```go
raw := rc.Metadata["chat_id"]
chatID, _ := strconv.ParseInt(raw, 10, 64)
```

Опечатка в ключе или неверный формат обнаруживаются только в вызове
инструмента. Описание ключей размазано по плагину и инструментам.

### 3.2. Решение

В `runtime/runcontext` вводятся типизированные ключи:

```go
package runcontext

// Key — типизированный ключ метаданных хода.
// Имя ключа должно быть глобально уникальным (namespace-префикс, напр. "niff.chat_id").
type Key[T any] struct {
    name   string
    codec  Codec[T]
}

func StringKey(name string) *Key[string]
func Int64Key(name string) *Key[int64]
func BoolKey(name string) *Key[bool]
func JSONKey[T any](name string) *Key[T] // JSON-кодирование в строку metadata
```

Ключи создаются один раз на уровне приложения/плагина:

```go
// internal/niffctx/keys.go
var (
    ChatID       = runcontext.Int64Key("niff.chat_id")
    MessageID    = runcontext.Int64Key("niff.message_id")
    PersonID     = runcontext.StringKey("niff.person_id")
    ChatType     = runcontext.StringKey("niff.chat_type")
    DisableMemory = runcontext.BoolKey("niff.disable_memory_suggest")
)
```

Запись из плагина и чтение в инструменте:

```go
// Telegram plugin adapter: Metadata is a named map[string]string, so the
// wire/JSON format stays unchanged.
meta := runcontext.NewMetadata()
if err := niffctx.ChatID.Set(&meta, req.ChatID); err != nil { ... }
if err := niffctx.MessageID.Set(&meta, req.MessageID); err != nil { ... }

// Tool
chatID, ok := niffctx.ChatID.FromContext(ctx)
messageID, ok := niffctx.MessageID.FromContext(ctx)
```

`Codec[T]` скрывает `strconv`/JSON детали; для неизвестных ключей остаётся
`rc.Metadata` как escape hatch. Старые строковые ключи продолжают работать:
программист может читать их через `rc.MetadataValue("...")`, но новый код
должен использовать `Key[T]`.

### 3.3. Семантика и коллизии

- Ключ идентифицируется по имени; при регистрации двух `Key` с одинаковым
  именем но разными `T` рекомендуется паниковать в `init()` приложения
  (или возвращать ошибку при первом использовании) — ключи должны
  объявляться в одном пакете.
- `Set` валидирует кодек и пишет строку в `Metadata`; `FromContext` читает
  `Metadata`/типизированный кэш и возвращает `(T, bool)`.
- Ошибки декодирования не проглатываются молча: добавить
  `Lookup(ctx) (T, error)` для случаев, когда важно отличить отсутствие ключа
  от невалидного значения.
- `context.Context`-хелперы `With/From` сохраняются; `Key.FromContext` — тонкая
  обёртка над `runcontext.Context`.

### 3.4. Совместимость с HTTP

`agentapi.Request.Metadata map[string]string` не исчезает: HTTP-клиенты
продолжают передавать `{"metadata":{"chat_id":"42"}}`. `Int64Key.Set` пишет
`"42"` в тот же map, поэтому wire-формат не меняется. Полностью типизированный
JSON-контракт для HTTP-клиентов — отдельный вопрос (см. раздел 9).

## 4. Типизированные артефакты хода (`ArtifactKey[T]`)

### 4.1. Проблема

Сейчас:

```go
lazeltool.SetArtifact(ctx, "proposals", refs)
proposals, _ := result.Artifacts["proposals"]
data, _ := json.Marshal(proposals)
json.Unmarshal(data, &typedProposals)
```

Нет проверки, что инструмент и транспорт одинаково понимают форму артефакта.

### 4.2. Решение (реализовано)

```go
package runcontext

type ArtifactKey[T any] struct {
    name string
}

func NewArtifactKey[T any](name string) *ArtifactKey[T]

func (k *ArtifactKey[T]) Set(ctx context.Context, value T) error
func (k *ArtifactKey[T]) FromContext(ctx context.Context) (T, bool, error)
func (k *ArtifactKey[T]) FromArtifacts(artifacts map[string]any) (T, bool, error)
func AppendArtifact[T any](ctx context.Context, key *ArtifactKey[[]T], value T) error
```

- `Set` валидирует JSON-сериализуемость сразу при записи.
- `FromContext` / `FromArtifacts` приводят значение к `T` через JSON roundtrip
  (или прямым type assertion для in-process типизированных значений).
- `agentapi.Result.Artifacts` сохраняет `map[string]any` — wire-формат
  `/v1/run` и SSE `done` не меняется, старый код остаётся совместимым.

### 4.3. Пример для Niff

```go
// internal/niffctx/artifacts.go
type ProposalRef struct {
    ID      string `json:"id"`
    Summary string `json:"summary"`
}
var Proposals = runcontext.NewArtifactKey[[]ProposalRef]("proposals")

// memory_suggest tool
refs := req.Collector().List()
if err := niffctx.Proposals.Set(ctx, toProposalRefs(refs)); err != nil { ... }

// Telegram plugin adapter
if proposals, ok, err := niffctx.Proposals.FromArtifacts(res.Artifacts); err == nil && ok {
    result.Proposals = proposals
}
```

## 5. Типизированный реестр сервисов (`ServiceKey[T]`)

### 5.1. Проблема

Сейчас:

```go
lazeltool.Provide(deps, "niff.graph", graphSvc)
graphSvc, err := lazeltool.Resolve[*graph.Service](deps, "niff.graph")
```

Строковый ключ можно опечатать; тип в `Resolve` не связан с типом при
`Provide`; ошибки — только runtime string.

### 5.2. Решение

```go
package lazelservice

type Key[T any] struct {
    name string
}

func NewKey[T any](name string) *Key[T]

func (k *Key[T]) Provide(deps lazeltool.Deps, svc T) error
func (k *Key[T]) Resolve(deps lazeltool.Deps) (T, error)
func (k *Key[T]) MustResolve(deps lazeltool.Deps) T // только для тестов/инициализации
```

Ключи объявляются в общем Go-пакете приложения:

```go
// internal/niffservices/keys.go
var (
    Postgres = lazelservice.NewKey[*pgxpool.Pool]("niff.postgres")
    Graph    = lazelservice.NewKey[*graph.Service]("niff.graph")
    Memory   = lazelservice.NewKey[*memory.Service]("niff.memory")
    Identity = lazelservice.NewKey[niffauth.TelegramEnsurer]("niff.identity")
)
```

Использование:

```go
// niff_core plugin
if err := niffservices.Graph.Provide(deps, graphSvc); err != nil { return nil, err }

// niff_telegram plugin
graphSvc, err := niffservices.Graph.Resolve(deps)

// tool
memorySvc, err := niffservices.Memory.Resolve(deps)
```

Преимущества:

- тип сервиса проверяется компилятором при `Provide` и `Resolve`;
- имя ключа — часть константы, а не разбросанная строка;
- `Resolve` возвращает типизированный `T`, ошибка содержит имя ключа и
  ожидаемый тип (`service "niff.graph" is not provided or has type X`);
- встроенные ключи runtime (`Session`, `Runner` при необходимости) можно
  экспортировать из платформы, избавившись от magic string `"lazel.session"`.

### 5.3. Валидация зависимостей до старта

Проверка типов происходит в Go, но наличие всех сервисов всё равно зависит от
Starlark-композиции (`plugins = [...]`, `tools = [...]`). Чтобы не ловить
ошибку в первом запросе:

- runtime при старте собирает список зарегистрированных сервисов;
- каждый plugin/tool, вызывающий `Key.Resolve`, получает понятную ошибку уже
  на этапе `buildPlugins/buildTools` (до `server.New` и `OnStart`);
- опционально плагин может реализовать `Provides() []lazelservice.Ref` /
  `Requires() []lazelservice.Ref` (или runtime сам записывает пары key/type
  через низкоуровневый registry API) для диагностики полного графа
  зависимостей в логе старта.

Гарантировать наличие провайдера на этапе компиляции Go нельзя без отдельного
генератора/DI-контейнера; поэтому цель — compile-time проверка типов +
fail-fast проверка наличия на старте.

### 5.4. Обратная совместимость

Строковые `lazeltool.Provide`/`Resolve` можно оставить как deprecated-обёртки
над тем же реестром; удалить в 0.4/1.0. Внутри runtime хранит
`map[string]serviceEntry{value any, typ reflect.Type}`.

## 6. Типизированный конфиг

### 6.1. Проблема

- `deps.LoadConfig("niff_core", &cfg)` требует повторять строку namespace;
- `config_defaults` у `lazel_tool()` фактически не участвует в загрузке
  (у `ToolFactory.ConfigDefaults` есть поле, но runtime его не использует);
  у `lazel_plugin()` такого поля нет;
- env-переменные работают только для ключей, присутствующих в defaults
  (Viper `AutomaticEnv` + nested map);
- валидация конфига не автоматическая;
- tool/plugin defaults не попадают в build-time secret validation OCI-образа.

### 6.2. Целевой API

`Deps` получает понятие текущего namespace (имя `lazel_tool()`/`lazel_plugin()`
target'а) и generic-хелпер:

```go
package lazeltool

type Deps interface {
    // ... существующие Logger/AgentName
    Namespace() string
    LoadConfig(key string, out any) error // остаётся для legacy/advanced
}

func LoadConfig[T any](deps Deps) (*T, error) {
    var cfg T
    if err := deps.LoadConfig(deps.Namespace(), &cfg); err != nil {
        return nil, err
    }
    if v, ok := any(&cfg).(interface{ Validate() error }); ok {
        if err := v.Validate(); err != nil {
            return nil, fmt.Errorf("%s: %w", deps.Namespace(), err)
        }
    }
    return &cfg, nil
}
```

Использование:

```go
type Config struct {
    Postgres PostgresConfig `mapstructure:"postgres"`
}

func (c *Config) Validate() error {
    if strings.TrimSpace(c.Postgres.DSN) == "" {
        return errors.New("postgres.dsn is required")
    }
    return nil
}

func LazelPlugin(deps lazelplugin.Deps) (lazelplugin.Plugin, error) {
    cfg, err := lazeltool.LoadConfig[Config](deps)
    if err != nil { return nil, err }
    ...
}
```

Generic-хелпер убирает передачу ключа namespace и вызывает `Validate()`, если
конфиг его реализует. `LoadConfig(key, out)` остаётся для случаев, когда
нужно прочитать чужую секцию (например, общий shared config).

### 6.3. Per-namespace config_defaults

Нужно довести до рабочего состояния обещание Starlark-API:

- `lazel_tool(config_defaults = ...)` и
  `lazel_plugin(config_defaults = ...)` передают YAML в bootstrap как
  embedded-файл с уникальным именем (`lazel_tool_<name>.defaults.yml`,
  `lazel_plugin_<name>.defaults.yml`);
- bootstrap передаёт байты в `ToolFactory.ConfigDefaults` /
  `PluginFactory.ConfigDefaults`;
- `runApp` до `config.LoadWithOptions` собирает все defaults и мержит их в
  секции `tools.<name>` / `plugins.<name>`.

Порядок слоёв:

```text
встроенные дефолты runtime/агента
  < config_defaults плагинов/инструментов
  < config_defaults агента
  < файл (-c)
  < env (<PREFIX>_TOOLS_<NAME>_* / <PREFIX>_PLUGINS_<NAME>_*)
  < флаги
```

### 6.4. Env-переменные по схеме типа

`LoadConfig[T]` знает `T`, поэтому может зарегистрировать в Viper все
mapstructure-поля (рекурсивно по структуре) с их env-ключами до `Unmarshal`.
Это исправляет ситуацию, когда `LAZEL_PLUGINS_NIFF_TELEGRAM_BOT_TOKEN`
игнорируется, если ключ не перечислен в YAML defaults. Секретные поля
(`json:"-"`) не логируются и не попадают в descriptor; validator должен
сканировать также tool/plugin `config_defaults` (добавить их в sources
`lazel_image`).

### 6.5. Ограничения

- Схема конфига остаётся Go-структурой; Starlark не генерирует типы.
- Нет compile-time проверки, что YAML в `config_defaults` соответствует
  структуре; это ловится `Validate`/decode при старте (можно позже добавить
  `lazel_config_check` build action, но это отдельная задача).
- `mapstructure` остаётся для совместимости с тегами и env; можно рассмотреть
  `yaml.v3` + явные теги в 1.0.

## 7. Что не входит в этот диздок

- Типизированные HTTP-маршруты/JSON-схемы запросов (можно добавить
  `lazelhttp.Handler[Req,Resp]` позже, но это не блокирует typed core).
- Typed model parameters / structured output (отдельная тема).
- Замена Fx на собственный DI-контейнер. Реестр сервисов остаётся
  прагматичным вариантом; Fx скрыт внутри runtime.
- Генерация Go-типов из Starlark — противоречит принципу «Starlark только
  композиция».
- Изменение доменных пакетов Niff: `access`, `memory`, `graph` остаются
  типизированными сами по себе; typed-обёртки нужны только на границе
  lazel.

## 8. План внедрения

### Этап 1 — typed runcontext и artifacts (0.3.0)

1. `runtime/runcontext`: `Key[T]`, `Int64Key/StringKey/BoolKey/JSONKey`,
   `ArtifactKey[T]`, `Artifacts` с JSON-сериализацией.
2. `lazeltool`: `RequestFromContext` сохраняет совместимость; добавить
   typed-хелперы/реэкспорт; `agentapi.Result.Artifacts` переводится на
   `*runcontext.Artifacts` (или обёртку с `Map()` для старого кода).
3. `runtime/agent`, `runtime/server`, `runtime/lazelplugin`: обновить
   ownership/сериализацию artifacts; SSE `done` сохраняет JSON-форму.
4. Тесты: кодеки ключей, коллизии, JSON roundtrip, артефакты из tool → plugin.

### Этап 2 — typed services (0.3.0/0.3.1)

1. `runtime/lazelservice`: `Key[T]`, registry entry с `reflect.Type`,
   `Provide/Resolve` методами ключа.
2. `runtime/deps.go`: низкоуровневый registry + `ServiceProvider/Resolver`
   для typed-ключей; строковые `Provide/Resolve` — deprecated shim.
3. Встроенный `lazelservice.Session` (замена строке `"lazel.session"`).
4. Тесты: несовпадение типов, duplicate provide, отсутствующий сервис,
   fail-fast при сборке plugins/tools.

### Этап 3 — typed config (0.3.0/0.3.1)

1. `lazeltool.Deps.Namespace()` + `lazeltool.LoadConfig[T]` с `Validate()`.
2. Per-namespace `config_defaults` в `lazel_tool`/`lazel_plugin`, embedding в
   bootstrap, merge в `runApp`.
3. Reflection-регистрация env-ключей для всех полей `T`.
4. Обновить `tools/lazelgen` (генератор `FuncWithConfig` использует
   namespace deps, а не строку) и `tools/validator` (сканировать defaults
   tools/plugins).
5. Тесты: precedence defaults → file → env, env для отсутствующего в YAML
   поля, `Validate` ошибки, секреты не логируются.

### Этап 4 — миграция потребителей (0.3.x)

1. `lazel-agents` examples: перевести на typed keys/config.
2. `niff-lazel`: заменить `internal/niffservices/keys.go` на typed keys,
   `internal/runcontext` удалить/заменить на `niffctx` с `runcontext.Key`,
   `decodeProposals` заменить на `ArtifactKey`.
3. Удалить deprecated строковые API или оставить до 1.0 с предупреждением
   в docs.

## 9. Открытые вопросы

1. **Кодеки metadata:** достаточно ли `String/Int64/Bool/JSON` или нужен
   произвольный `Codec[T]` с `Encode/Decode` для time.Time, UUID, enum?
   (Предлагаю базовые + возможность передать свой `Codec[T]`.)
2. **Коллизии ключей:** паника в `init()` vs ошибка при первом `Set/Get`.
   Паника в `init()` раньше ловит баг, но неудобна для тестов/плагинов;
   можно регистрировать имена в global registry с ошибкой.
3. **`Artifacts` wire-формат:** оставлять `map[string]any` в JSON или
   переходить на `map[string]json.RawMessage` (визуально одинаково, но
   строже для внутреннего API).
4. **Defaults precedence:** должны ли `config_defaults` инструмента
   перекрывать `config_defaults` агента или наоборот? Предложение:
   tool/plugin < agent < file < env < flags.
5. **Строковые API:** удалить в 0.3.0 (breaking) или держать deprecated
   до 1.0? Компромисс — оставить обёртки на один minor-релиз.
6. **HTTP typed metadata:** стоит ли добавить JSON-схему/typed endpoint
   (`{"metadata":{"chat_id":100}}`) при сохранении строкового legacy?
   Не блокирует core; можно отложить.
7. **Ошибки декодирования ключей:** возвращать `(T, bool)` или
   `(T, error)`? Предложение: `Lookup(ctx) (T, error)` для строгого пути,
   `FromContext(ctx) (T, bool)` для необязательных полей.
