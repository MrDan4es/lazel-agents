# A2A как опциональный плагин — Design

Черновик дизайна A2A-плагина для `lazel-agents`.
Статус: draft, не реализовано.

## 1. Цель и контекст

Любой `lazel_agent()` должен иметь возможность **опционально** стать
A2A-сервером: публиковать Agent Card, принимать задачи по A2A 1.0 и выполнять
их силами уже существующего агента (ADK + инструменты). Подключение — на
уровне сборки (Starlark) и конфигурации; ядро рантайма и агенты без плагина
не должны усложняться и не должны тянуть зависимости A2A.

Ключевые требования:

- **A2A — плагин, а не часть ядра.** Ядро (`runtime`) предоставляет небольшой
  SPI плагинов и не знает про A2A. Пакет A2A-плагина собирается и линкуется
  только в агентов, которые его подключили.
- **Vendor-neutral.** Никаких упоминаний конкретных компаний, внутренних
  оркестраторов и приватных модулей. Плагин работает с любым
  A2A-совместимым клиентом/оркестратором.
- **Свой контракт с переопределением.** Расширения (инициатор, параметры
  задачи, формат итога/прогресса/отказов) — собственные, с нейтральными URI
  по умолчанию. URI, ключи metadata, имена артефактов и коды причин можно
  переопределить конфигом; для нестандартных оркестраторов — Go-адаптер.
- **Работает и без расширений.** Базовый A2A (текстовое сообщение → задача →
  артефакт) доступен любому клиенту; расширения декларируются в карточке как
  опциональные.
- **Безопасность и предсказуемость.** Аутентификация по Bearer, владелец
  задач/контекстов, TTL и лимиты, fail-closed.
- **Простое состояние в MVP.** Задачи и сессии — in-memory, как у текущих
  сессий `/v1/*`; персистентность — отдельный этап.

Вне рамок этого дизайна: A2A-клиент внутри lazel-агента, центральный реестр
агентов, выдача/ротация ключей, push-notifications, конкретные интеграции с
внешними системами.

## 2. Архитектура плагинов в core runtime

### 2.1. SPI плагинов

Новый публичный пакет `runtime/lazelplugin` (по аналогии с `runtime/lazeltool`):

```go
// Пакет плагина экспортирует фабрику:
//
//     func LazelPlugin(deps lazplugin.Deps) (lazplugin.Plugin, error)

type Deps interface {
    // LoadConfig загружает типизированную конфигурацию плагина из
    // namespace plugins.<name> (build-time config -> файл -> env -> флаги).
    LoadConfig(out any) error
    // Config возвращает build-time конфиг плагина из lazel_plugin(config = ...).
    Config() json.RawMessage
    // Runner даёт доступ к выполнению хода агента.
    Runner() Runner
    // Metadata — имя/описание/модель агента.
    Metadata() Metadata
    // Logger — логгер из контекста запроса.
    Logger(ctx context.Context) *zlog.Logger
    AgentName() string
}

type Route struct {
    Method  string // "GET", "POST", ...
    Pattern string // например, "/a2a"
    Handler http.Handler
    // Public = true: маршрут доступен без аутентификации
    // (например, Agent Card). Аутентификация остаётся у ядра.
    Public bool
}

type Plugin interface {
    Name() string
    Routes() []Route
}

// Опциональные интерфейсы, обнаруживаемые ядром:
//   OnStart(ctx context.Context) error
//   OnStop(ctx context.Context) error
//   io.Closer
```

Ядро:

- вызывает фабрики плагинов при старте, собирает `Routes()`;
- добавляет маршруты в общий `http.Server` (mux), применяет общую
  auth-middleware к непубличным маршрутам; публичные маршруты пропускает без
  аутентификации;
- прокидывает `auth.Principal` в контекст запроса (уже есть в
  `runtime/auth`), поэтому плагин может проверять владельца задач;
- вызывает `OnStart`/`OnStop`/`Close` через Fx lifecycle;
- конфигурация плагина лежит в общей секции `plugins.<name>` (см. 2.3) и
  мержится со слоями `config_defaults → файл → env → флаги`;
- описание подключённых плагинов попадает в descriptor/bootstrap (имя,
  importpath, build-time config).

### 2.2. Starlark API

Новый макрос `lazel_plugin()` (по аналогии с `lazel_tool()`):

```python
load("@lazel_agents//:defs.bzl", "lazel_agent", "lazel_plugin")

# Плагин — обёртка над go_library с контрактом LazelPlugin.
lazel_plugin(
    name = "a2a",
    library = "@lazel_agents//plugins/a2a:a2a_lib",
    config = {
        "version": "1.2.0",
        "skills": [
            {
                "id": "forecast",
                "name": "Прогноз погоды",
                "description": "Прогноз на сегодня и ближайшие дни по городу.",
                "tags": ["погода", "прогноз"],
                "examples": ["Какая погода в Москве завтра?"],
            },
        ],
    },
)

lazel_agent(
    name = "weather_agent",
    description = "Отвечает на вопросы о погоде и прогнозе.",
    model = "openai/<model>",
    instruction_src = "prompt.md",
    tools = [":weather"],
    plugins = [":a2a"],
)
```

Правила:

- `lazel_plugin()` принимает `library` (`go_library` с `func LazelPlugin`) и
  опциональный `config` — JSON-сериализуемый словарь, встраиваемый в
  bootstrap и передаваемый плагину как build-time конфиг.
- `lazel_agent(..., plugins = [...])` — список целей `lazel_plugin()` (или
  встроенных шорткатов, см. ниже). Без `plugins` ядро и бинарник вообще не
  содержат A2A-кода и зависимостей A2A.
- Descriptor/bootstrap расширяются полем `plugins`: имя, importpath,
  build-time config (без секретов).
- Для удобства A2A-плагин поставляет тонкий макрос-обёртку (сахар), например
  `lazel_a2a_plugin(name, version, skills, ...)`, который валидирует поля и
  вызывает `lazel_plugin` с `library = "@lazel_agents//plugins/a2a:a2a_lib"`.
  Он живёт в `@lazel_agents//plugins/a2a:defs.bzl`, а не в ядре.
- Ядро не знает про `skills`/`version`/A2A: это конфиг конкретного плагина.

### 2.3. Конфигурация плагинов

В `AgentConfig` добавляется раздел `plugins` (`map[string]any`), по аналогии с
`tools`:

```yaml
plugins:
  a2a:
    enabled: true
    path: "/a2a"
    interface_url: ""
    task_ttl: "24h"
    max_tasks: 1000
    require_initiator: false
    contract:
      initiator_uri: "urn:lazel:a2a:ext:initiator:v1"
      task_uri: "urn:lazel:a2a:ext:task:v1"
      routing_uri: "urn:lazel:a2a:ext:routing:v1"
      result_artifact: "result"
      reason_key: "reason"
      progress_key: "progress"
      link_kind_key: "kind"
```

- Env-переменные: `<PREFIX>_PLUGINS_A2A_*` (например
  `LAZEL_PLUGINS_A2A_INTERFACE_URL`).
- `LoadConfig(&cfg)` плагина собирает слои: build-time `config` из
  `lazel_plugin()` (base/defaults) → `plugins.a2a` из файла конфигурации →
  env → флаги.
- Секреты (Bearer-ключи) в `plugins.a2a` не хранятся: используется общая
  секция `auth` (см. 4.2).

### 2.4. Состав плагина A2A

```
plugins/a2a/
├── BUILD.bazel
├── defs.bzl                  # опциональный сахар lazel_a2a_plugin()
├── plugin.go                 # LazelPlugin: сборка выполнения + маршруты
├── config.go                 # typed-конфиг plugins.a2a
├── card.go                   # сборка Agent Card
├── server.go                 # JSON-RPC handler a2a-go + карточка
├── executor.go               # a2asrv.AgentExecutor поверх Runner
├── taskstore.go              # in-memory TaskStore: владелец, TTL, лимиты
├── sessions.go               # contextId -> сессия ADK, блокировки
├── contract/                 # собственный контракт расширений
│   ├── contract.go           # типы, ключи, значения по умолчанию
│   ├── config.go             # переопределение URI/ключей/имён
│   └── adapter.go            # интерфейсы для кастомной логики
└── metadata.go               # initiator/task/metadata разбор по адаптеру
```

Зависимость `github.com/a2aproject/a2a-go/v2` (открытая, Apache-2.0) есть
только у `plugins/a2a`, не у `runtime`. Версия фиксируется в `go.mod`/
`MODULE.bazel`; A2A 1.0 (`a2a.Version == "1.0"`).

## 3. Собственный контракт расширений

### 3.1. Принцип

Базовый A2A-протокол самодостаточен: сообщение с текстом, задача, статусы,
артефакт, отмена, поток. Расширения плагина — **необязательные**
надстройки для оркестраторов, которым нужны:

- представление инициатора запроса (кто пользователь, откуда запрос);
- параметры задачи (режим, скилл, заголовок, цель);
- структурированный прогресс и причины отказа;
- подсказки маршрутизации (теги/группы) — опционально.

Всё это определено в `plugins/a2a/contract` как собственный контракт с
нейтральными идентификаторами по умолчанию. Никаких чужих URI, доменов и
приватных пакетов.

### 3.2. Значения по умолчанию

URI расширений (URN, не привязаны к домену):

- `urn:lazel:a2a:ext:initiator:v1`
- `urn:lazel:a2a:ext:task:v1`
- `urn:lazel:a2a:ext:routing:v1`

Типы (`contract.go`):

```go
// Initiator — metadata[initiator_uri]: от чьего имени запрос.
type Initiator struct {
    Provider       string `json:"provider"`             // напр. "ldap", "oauth", "custom"
    UserID         string `json:"userId"`               // строковый id (не привязан к типу)
    DisplayName    string `json:"displayName,omitempty"`
    Via            string `json:"via,omitempty"`        // канал/интерфейс клиента
    ConversationID string `json:"conversationId,omitempty"`
}

// Task — metadata[task_uri] первого сообщения задачи.
type Task struct {
    Mode     string         `json:"mode,omitempty"`      // пусто = "answer"
    Skill    string         `json:"skill,omitempty"`
    Title    string         `json:"title,omitempty"`
    Target   *Target        `json:"target,omitempty"`
    Attrs    map[string]any `json:"attrs,omitempty"`     // произвольные атрибуты оркестратора
}

type Target struct {
    Type string `json:"type"` // "issue", "pull_request", ... — набор задаёт оркестратор
    ID   string `json:"id"`
}
```

Значения по умолчанию для метаданных ответа/итога:

- артефакт результата: `name = "result"`, часть `text/markdown` (и
  опционально data/raw-части);
- причина отказа: `message.metadata["reason"]` со строковым кодом;
  встроенный набор: `mode_not_allowed`, `skill_not_published`,
  `invalid_target`, `initiator_required`, `initiator_blocked`, `not_found`;
- прогресс: `working`-событие с `message.metadata["progress"] = true` и
  data-частью `{"progress": "..."}`;
- вид ссылки в итоге: `part.metadata["kind"]` (строки задаёт оркестратор;
  плагин их не интерпретирует).

### 3.3. Переопределение

Три уровня гибкости:

1. **Конфиг плагина** (`plugins.a2a.contract`): URI расширений, ключи
   metadata (`reason_key`, `progress_key`, `link_kind_key`), имя артефакта
   результата, включение/выключение отдельных расширений (`initiator`,
   `task`, `routing`), список поддерживаемых modes/targets, значения
   `required` у расширений в карточке. Этого достаточно, чтобы подключить
   оркестратор, который использует другие URI/ключи, но совместимую
   структуру.
2. **Go-адаптер** (`contract.Adapter`): интерфейс, который плагин позволяет
   подменить/дополнить в коде (escape hatch):
   - декодирование входящих metadata (в `Initiator`/`Task`);
   - построение `AgentExtension` в карточке;
   - маппинг результата/прогресса/отказа в A2A-события и metadata;
   - нормализация скиллов/режимов.
   По умолчанию используется `contract.DefaultAdapter` с настройками из
   конфига. Кастомный адаптер подключается пользователем через
   `lazel_plugin(library = ...)` или отдельный Go-пакет/плагин.
3. **Свой плагин на SPI ядра.** Если нужен совсем другой сервер A2A или
   интеграция с нестандартным протоколом, пользователь пишет собственный
   плагин через `runtime/lazelplugin` — ядро это поддерживает.

### 3.4. Поведение без расширений

- Сообщение без `task/v1` и `initiator/v1`:
  - `mode = "answer"`, скилл — дефолтный (см. 5.2);
  - если `require_initiator = false`, запрос принимается;
  - результат — артефакт `result` (или имя из конфига) с markdown-текстом,
    статус `completed`.
- Неизвестные metadata-ключи игнорируются (не ломают запрос).
- В карточке расширения объявляются как необязательные по умолчанию:
  `required = false` у `initiator/v1`; `task/v1` без `required`;
  `routing/v1` — по желанию. При `plugins.a2a.require_initiator = true`
  `initiator/v1` в карточке становится `required = true`, а запрос без него
  отклоняется (`InvalidParams` или `rejected` с `initiator_required` — см.
  открытые вопросы).
- `A2A-Extensions` заголовок не является обязательным условием: если
  клиент его прислал, просто продолжаем работать; строгая проверка — опция
  конфига.

## 4. A2A-сервер плагина

### 4.1. HTTP и протокол

- Библиотека: `github.com/a2aproject/a2a-go/v2` (`a2asrv`, `a2a`).
- Маршруты на общем HTTP-сервере агента (через `Route` плагина):
  - `GET /.well-known/agent-card.json` → Agent Card, `Public: true`;
  - `POST <plugins.a2a.path>` (по умолчанию `/a2a`) → JSON-RPC
    `a2asrv.NewJSONRPCHandler(a2asrv.NewHandler(executor, ...))`.
- `a2asrv.NewHandler`:
  - `WithTaskStore(inMemoryTaskStore)`;
  - `WithCapabilityChecks(&a2a.AgentCapabilities{Streaming: true})`;
  - `WithCallInterceptors(...)` для переноса `auth.Principal` в
    `ExecutorContext`/TaskStore.
- Поддерживаемые операции — `message/send`, `message/stream` (стриминг
  событий задачи), `tasks/get`, `tasks/list`, `tasks/cancel`,
  `tasks/resubscribe`/`SubscribeToTask` (в объёме `a2a-go/v2`).
- Существующие `/v1/run`, `/v1/stream`, `/healthz`, `/readyz`, `/metadata`
  не меняются. Плагин не обязан ничего добавлять в `/metadata`; при желании
  может отдавать свою информацию отдельным публичным/приватным маршрутом.

### 4.2. Аутентификация и владелец задачи

- Используется общий механизм `runtime/auth` (`auth.enabled`, `auth.tokens`,
  `auth.tokens_file`, `auth.public_paths`).
- Непубличные маршруты плагина проходят через ту же auth-middleware, что и
  `/v1/*`; fail-closed при `auth.enabled = true` и пустых ключах.
- Карточка (`Public: true`) всегда доступна без ключа; `healthz`/`readyz` —
  как сейчас. В карточке объявляется `HTTPAuthSecurityScheme{Bearer}` и
  `SecurityRequirements`, даже если локально auth выключен (клиент может
  слать ключ, сервер его проигнорирует).
- `auth.Principal` из контекста — владелец задач и контекстов
  (`Principal.Subject`). `GetTask`/`ListTasks`/`CancelTask`/`SubscribeToTask`/
  `SendMessage` с `taskId` видят только задачи своего владельца; чужая задача
  неотличима от несуществующей (`a2a.ErrTaskNotFound`).
- Контекст (`contextId`) привязан к владельцу: одинаковый `contextId` от
  разных вызывающих не должен давать доступ к чужой истории. Сессия агента
  ключуется парой `(владелец, contextId)` (например, хэш владельца +
  `contextId`), а не голым `contextId` клиента.
- `initiator/v1` — данные о конечном пользователе от доверенного вызывающего,
  не средство аутентификации в MVP. Валидируется форма (если поле есть),
  используется при `require_initiator`, может логироваться без секретов.
  Проброс в инструменты — расширение после MVP (см. раздел 12).

### 4.3. Жизненный цикл задачи

1. **Новое сообщение** (`message/send` / `message/stream` без `taskId`):
   - валидируем сообщение (текст непустой, части поддерживаемого типа,
     лимит размера);
   - создаём задачу (id/contextId генерируются `a2a-go`/store при
     отсутствии);
   - отдаём `submitted` (для новой задачи) и `working` — это сигнал
     «задача принята» для клиента;
   - запускаем ход агента через `Runner().Run`/`RunStream` в отдельной
     горутине (`a2a-go` сам запускает `Execute` в выделенной горутине);
   - по завершении: артефакт `result` (markdown-часть) → `completed`;
     ошибка → `failed` с кратким текстом без стектрейсов/секретов; отмена →
     `canceled`; уточнение (если поддержано) → `input_required`.
2. **`tasks/cancel`**: отменяем `context` выполнения задачи; если задача уже
   терминальная — `a2a.ErrTaskNotCancelable`. Затем событие `canceled`.
3. **`message/send` с `taskId`** (ответ на уточнение): только для задачи
   своего владельца в состоянии `input_required`; продолжает ту же сессию и
   задачу. Ответ в терминальную задачу — ошибка
   (`a2a.ErrInvalidParams` / `ErrUnsupportedOperation`, уточнить по
   семантике `a2a-go`).
4. **`tasks/get`, `tasks/list`, `tasks/resubscribe`** — из task store
   `a2a-go` (event queue воспроизводит события, пока задача жива в памяти).

Контекст и сессии:

- `contextId` — долгоживущая беседа с агентом; маппится на сессию
  существующего агента (`Runner`/ADK in-memory session).
- Новая задача с тем же `contextId` продолжает ту же сессию (клиент может
  вести многошаговый диалог).
- Параллельные ходы в одном контексте сериализуем: вторая задача в том же
  контексте получает понятную ошибку (а не портит историю). Разные контексты
  выполняются параллельно.
- Разрыв клиентского потока (`message/stream`/`SubscribeToTask`) **не
  отменяет** выполнение задачи: клиент может переподключиться через
  `GetTask`/`SubscribeToTask`. Отмена — только `tasks/cancel`, таймаут или
  shutdown. Обязательный тест.

### 4.4. In-memory TaskStore

- Хранит `a2a.Task`, владельца, версию (OCC), состояние, время
  создания/обновления, активный `context.CancelFunc`.
- TTL `plugins.a2a.task_ttl` (терминальные задачи/неактивные контексты
  удаляются фоновым cleanup через `OnStart`/`OnStop` плагина).
- Лимит `plugins.a2a.max_tasks`: при переполнении новые задачи отклоняются
  понятной ошибкой, без неограниченного роста памяти.
- Store за интерфейсом — позже можно подключить персистентный.
- При рестарте сервиса in-memory задачи исчезают; клиент получает «задача не
  найдена» и обрабатывает это по правилам A2A.

### 4.5. Стриминг и прогресс

- `Capabilities.Streaming = true` — достаточно потока событий
  статуса/артефакта.
- В MVP не транслируем каждый текстовый дельта-чанк в `working`-сообщения:
  один `working` при старте, итог — артефактом. Это не шумит в UI
  оркестратора.
- Опционально позже: throttled progress-события (`working` с
  `metadata[progress_key] = true`, текстом и data-частью
  `{"progress": "..."}`), с настройкой включения в конфиге контракта.

## 5. Agent Card

Карточка собирается в рантайме из build-time конфига плагина (`version`,
`skills`) и runtime-конфига (`plugins.a2a`), а также `Metadata` агента:

```json
{
  "name": "weather_agent",
  "description": "Отвечает на вопросы о погоде и прогнозе.",
  "version": "1.2.0",
  "supportedInterfaces": [
    {
      "url": "http://weather-agent.ns.svc:8080/a2a",
      "protocolBinding": "JSONRPC",
      "protocolVersion": "1.0"
    }
  ],
  "capabilities": {
    "streaming": true,
    "extensions": [
      {
        "uri": "urn:lazel:a2a:ext:initiator:v1",
        "required": false,
        "params": {"providers": []}
      },
      {
        "uri": "urn:lazel:a2a:ext:task:v1",
        "params": {"modes": ["answer"], "default": "answer", "targets": []}
      }
    ]
  },
  "securitySchemes": {
    "bearer": {"type": "http", "scheme": "Bearer"}
  },
  "securityRequirements": [{"bearer": []}],
  "defaultInputModes": ["text/plain"],
  "defaultOutputModes": ["text/markdown"],
  "skills": [
    {
      "id": "forecast",
      "name": "Прогноз погоды",
      "description": "Прогноз на сегодня и ближайшие дни по городу.",
      "tags": ["погода", "прогноз"],
      "examples": ["Какая погода в Москве завтра?"]
    }
  ]
}
```

Решения:

- **URL интерфейса**: `plugins.a2a.interface_url` имеет приоритет; если пуст —
  вычисляется из входящего запроса карточки (`http`/`https` + `Host` +
  `plugins.a2a.path`, с опциональным доверием `Forwarded`/`X-Forwarded-Proto`
  по конфигу). Так карточка корректна и при обращении по внутреннему имени, и
  через внешний ingress без отдельной настройки.
- **Версия**: из build-time конфига (`lazel_a2a_plugin(version = ...)` /
  `lazel_plugin(config = {"version": ...})`), может быть переопределена
  `plugins.a2a.version`. При изменении состава скиллов/описания команда
  меняет версию сама.
- **Провайдер**: `plugins.a2a.provider.org` / `provider.url` (опционально,
  по умолчанию пусто).
- **Расширения**: URI и `required` берутся из контракта (раздел 3) и его
  конфига; `routing/v1` объявляется только если включён в конфиге контракта
  (например, с `tags`/`groupId`), по умолчанию выключен.
- **Скиллы**:
  - из build-time конфига `skills`; каждый скилл: `id` (обязателен,
    уникален, `[a-z0-9][a-z0-9_-]*`), `name`, `description`, опциональные
    `tags`, `examples`;
  - если `skills` не заданы — генерируется один дефолтный скилл
    `id = "answer"`, `name = name`, `description = description`.
- **Режимы**: в MVP `modes = ["answer"]`. `change`/`targets` в базовом
  контракте не объявляются; при необходимости оркестратор может включить
  дополнительные режимы/цели в конфиге контракта или через адаптер (5.3).
- **Вход/выход**: `text/plain` → `text/markdown`. Поддержка файлов
  (`application/octet-stream`) — отдельный этап; если контракт объявляет
  input mode файлов, плагин обязан уметь их обработать, иначе их не
  объявляем.
- **Публичность**: карточка не содержит секретов; build-time валидатор
  продолжает проверять descriptor/config на секреты (включая build-time
  конфиг плагинов).

## 6. Изменения в ядре (минимальные)

1. `runtime/lazelplugin` — SPI (Deps, Plugin, Route, опциональные lifecycle
   интерфейсы), реализация загрузки плагинов и регистрации маршрутов.
2. `runtime.Options` — поле `Plugins []PluginFactory` (имя, фабрика,
   build-time config).
3. `runtime/config` — секция `plugins map[string]any` в `AgentConfig`,
   доступность env/флагов; `LoadConfig` для плагина.
4. `runtime/server` — вместо жёсткого mux: сборка маршрутов ядра + маршрутов
   плагинов; публичные маршруты без auth, остальные через
   `authMiddleware`; логирование с учётом плагинов.
5. Starlark: `lazel_plugin()` (provider `AgentPluginInfo`, генерация
   descriptor/bootstrap), атрибут `plugins` у `lazel_agent()`.
6. Descriptor: аддитивное поле `plugins` (имя, importpath, config) — схема
   `v1` расширяется обратносовместимо (или поднимается версия, см.
   открытые вопросы).
7. `//tools/validator` — проверка build-time конфига плагинов на секреты.
8. Ядро **не** импортирует `a2a-go` и не содержит A2A-специфичных понятий.

## 7. Аутентификация, безопасность, наблюдаемость

- A2A JSON-RPC закрыт общей auth-middleware; fail-closed при
  `auth.enabled = true` без ключей. Публичная карточка секретов не
  раскрывает.
- Владелец задач/контекстов проверяется на каждом запросе; чужие —
  `TaskNotFound`.
- Лимиты: `http.max_body_bytes` (или отдельный `plugins.a2a.max_message_bytes`),
  `max_tasks`, TTL, таймаут выполнения задачи (см. открытые вопросы).
- Логи: `task_id`, `context_id`, `principal`, `skill`; тексты сообщений,
  промпты и ответы не логируются по умолчанию.
- `initiator/v1` доверен настолько, насколько доверен вызывающий (Bearer).
  Для агентов, которым нужны права пользователя, включается
  `require_initiator = true`; авторизация по initiator — ответственность
  инструментов/адаптера пользователя.

## 8. Тестирование

- Unit: конфиг плагина и слоистость; контракт (значения по умолчанию,
  переопределение URI/ключей, кастомный адаптер); сборка карточки (дефолтный
  скилл, явные скиллы, URL из запроса/конфига, required-расширения);
  Starlark-валидация `lazel_plugin`, `plugins`, descriptor/bootstrap.
- Integration (`httptest` + `a2aclient` из `a2a-go/v2` + mock LLM):
  - `SendMessage`/`SendStreamingMessage` → `submitted`/`working` → артефакт
    `result` + `completed`;
  - повторная задача с тем же `contextId` продолжает сессию;
  - `GetTask`/`ListTasks`/`SubscribeToTask`; повторная подписка после
    разрыва потока не отменяет задачу;
  - `CancelTask` → `canceled`, повторная отмена — ошибка;
  - чужая задача/контекст → `TaskNotFound`;
  - auth: без Bearer — 401, неверный — 401, карточка без ключа доступна;
  - `task/v1`: неизвестный скилл → `rejected` + `reason`; переопределённые
    URI/ключи работают;
  - `initiator/v1`: required/optional, невалидная форма;
  - TTL/лимит задач; конфиг без расширений (чистый A2A-клиент).
- Bazel: `bazel build/test //...`; агент без плагина не линкует A2A;
  OCI-образ и валидатор не ломаются.
- Ручная/e2e-проверка с произвольным A2A-клиентом (например, CLI/эмулятор
  оркестратора): карточка, задача, поток, отмена.

## 9. Возможные расширения после MVP

- `input_required` из инструментов/агента: helper в `lazeltool` («задать
  уточняющий вопрос»), чтобы задача переходила в `input_required`, а ответ
  продолжал ту же задачу.
- Файлы: `application/octet-stream` на входе/выходе (передача частей
  сообщения в инструменты, сохранение артефактов).
- Персистентный TaskStore/сессии.
- Отдельный A2A-порт для сетевой изоляции (`plugins.a2a.listen_addr`).
- Throttled progress-события из дельт агента.
- Проброс `initiator/v1` и `Principal` в инструменты (публичный helper).
- `routing/v1` и режим `change`/цели для агентов, работающих с внешними
  системами.
- Метрики/трейсинг A2A-задач.
- A2A-клиент внутри lazel-агента (делегирование другим A2A-агентам).
- Внешний реестр/обнаружение агентов (вне ядра и плагина).

## 10. Открытые вопросы и развилки

1. **Формат build-time конфига плагина**: оставляем свободный `config = dict`
   у `lazel_plugin()` (валидация в сахарном макросе/в самом плагине) или
   вводим типизированные поля через плагин-специфичные макросы? (Сейчас
   предлагается `dict` + сахар `lazel_a2a_plugin`.)
2. **Контракт по умолчанию**: достаточны ли поля `Initiator`/`Task` из 3.2
   (строковый `UserID`, `Target{Type, ID}`, `Attrs`), или нужны более
   строгие/расширенные типы? Как версионировать контракт (`v1` → `v2`)?
3. **`input_required`**: нужен ли в MVP механизм уточняющих вопросов от
   агента, или достаточно завершать задачу ответом-вопросом и продолжать
   новым `contextId`?
4. **Файлы**: нужны ли вложения/исходящие файлы в первой версии (карточка
   сейчас объявляет только текст)?
5. **Таймаут A2A-задачи**: вводить свой `plugins.a2a.task_timeout` или
   полагаться на отмену клиентом/`limits.request_timeout`? Поведение при
   таймауте: `failed` или `canceled`?
6. **Аутентификация по умолчанию**: оставляем `auth.enabled=false` по
   умолчанию (локальная разработка) с рекомендацией включать в проде, или
   для включённого A2A-плагина требовать auth при старте (кроме явного
   dev-режима)?
7. **Схема дескриптора**: аддитивно расширяем `v1` полем `plugins` или
   поднимаем до `v2`?
8. **Кастомный адаптер**: достаточно ли Go-интерфейса `contract.Adapter`
   (подключается через свой `lazel_plugin`) или нужен отдельный механизм
   регистрации адаптеров в конфиге/Starlark?
9. **Именованные Bearer-ключи**: нужны ли несколько вызывающих с разными
   `Principal.Subject` для разделения задач, или достаточно списка токенов
   как сейчас?
10. **Дефолтный URI-неймспейс**: URN `urn:lazel:a2a:ext:*` или
    `https://...`-неймспейс проекта? (URN не требует владения доменом.)

## 11. Этапы реализации

1. **SPI плагинов в ядре**: `runtime/lazelplugin`, `Options.Plugins`,
   секция `plugins` в конфиге, регистрация маршрутов в `server` с
   public/auth, Starlark `lazel_plugin` + `plugins` у `lazel_agent`,
   descriptor/bootstrap, тесты ядра.
2. **A2A-плагин: карточка и конфиг**: `plugins/a2a` (конфиг, карточка,
   контракт со значениями по умолчанию и override, `GET
   /.well-known/agent-card.json`), сахар `lazel_a2a_plugin`, тесты.
3. **A2A JSON-RPC MVP**: executor поверх `Runner`, in-memory TaskStore,
   auth/ownership, сессии/contextId, cancel, streaming, артефакт
   `result`/`failed`/`rejected`, интеграционные тесты с `a2aclient` и mock
   LLM.
4. **Расширения и адаптер**: разбор `initiator/v1`/`task/v1`/`routing/v1`,
   progress/reasons/links, `contract.Adapter` (кастомная логика), тесты
   переопределений.
5. **Документация и примеры**: A2A API/плагин/конфиг в `docs/api.md`,
   README, пример агента с подключённым A2A-плагином, инструкция по
   подключению к произвольному оркестратору (URL, auth, расширения).
6. **Follow-up**: `input_required`, файлы, персистентность, отдельный порт,
   progress, реестр/обнаружение, A2A-клиент.
