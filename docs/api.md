# API ядра LLM Hub

Контракты между ядром (`llmhub serve`), GUI, CLI и сервисом интеграций. Решения, из которых они следуют, — в `docs/adr/` (особенно ADR 2, 9, 10, 11, 12, 13).

Всё описанное реализовано и описано по коду ядра. Раздел 7 — контракт сервиса интеграций: его пишет Артём, ядро вызывает его так, как там сказано.

## Содержание
1. [Общее](#1-общее)
2. [Шлюз `/v1`](#2-шлюз-v1)
3. [`/api` — провайдеры, пароли, модели, журнал, настройки](#3-api--провайдеры-пароли-модели-журнал-настройки)
4. [`/api` — MCP и локальные модели](#4-api--mcp-и-локальные-модели)
5. [`/api` — чаты, навыки, агентный цикл](#5-api--чаты-навыки-агентный-цикл)
6. [`/internal` — для сервиса интеграций](#6-internal--для-сервиса-интеграций)
7. [Сервис интеграций :4100](#7-сервис-интеграций-4100)
8. [Коды ошибок](#8-коды-ошибок)

---

## 1. Общее

### Адрес и `serve.json`
Ядро слушает `127.0.0.1:4000` (порт меняется флагом `llmhub serve --port`). Чтобы найти его, клиент читает файл `serve.json` в папке данных:

```json
{"pid": 12345, "port": 4000, "token": "…служебный пароль…"}
```

- Папка данных: `~/Library/Application Support/LLM Hub` на macOS, `~/.config/llmhub` на Linux, или та, что передана в `llmhub serve --data-dir`.
- Файла нет — `serve` не запущен. Файл есть, но порт не отвечает — `serve` был убит, файл остался.
- `token` новый при каждом запуске `serve`. **На ответ 401 клиент перечитывает `serve.json` и повторяет запрос один раз.**

### Авторизация
Заголовок `Authorization: Bearer <пароль>` на каждом запросе, включая неизвестные пути.

| Пароль | `/v1/*` | `/api/*` | `/internal/*` |
|---|---|---|---|
| Служебный (`token` из `serve.json`) | да | да | да |
| Пароль шлюза из `llmhub tokens add` | да | 403 `forbidden` | 403 `forbidden` |
| Нет или неверный | 401 `invalid_api_key` | 401 | 401 |

Запросы со служебным паролем пишутся в журнал с программой `llmhub`; с паролем шлюза — с его именем.

### Формат
- Тело и ответ — JSON, `Content-Type: application/json`.
- Тело `/api/*` и `/internal/*` — не больше 64 КБ (413 `request_too_large`); исключения (до 32 МБ) указаны у маршрутов. Неизвестное поле в теле `/api/*` и `/internal/*` — ошибка 400 `invalid_json`: опечатка в имени поля не проходит молча.
- Неверное значение поля тела или параметра запроса в `/api/*` и `/internal/*` — 400 `invalid_parameter`, в `param` — имя поля. У параметров страниц и периода (`limit`, `before`, `since`, `by`) `param` нет.
- `{id}` в пути, который не число, — та же 404, что и несуществующий id (`conversation_not_found` и т. п.).
- Маршрут с телом без полей всё равно ждёт JSON: пустое тело — 400 `invalid_json`, слать `{}`.
- Списки — `{"data": [...]}`; пустой список — `[]`, не `null`.
- Время — RFC 3339 в UTC, может быть с долями секунды: `"2026-12-04T10:15:30.123Z"`.
- Число, которое неизвестно, — `null` (цена, токены, длина контекста).
- Неизвестный путь или неверный метод на известном пути — 404 `unknown_url`. У `/v1/chat/completions` и `/v1/models` неверный метод — 405 `method_not_allowed` с заголовком `Allow`.

### Ошибки
Всегда в формате OpenAI:

```json
{"error": {"message": "unknown provider \"foo\"", "type": "invalid_request_error", "code": "provider_not_found", "param": "model"}}
```

- `code` — стабильный, по нему GUI показывает свой текст на выбранном языке (ADR 10). Полный список — в [разделе 8](#8-коды-ошибок).
- `message` — на английском, для людей и сторонних программ; GUI может показать его, если кода нет в словаре.
- `type`: `invalid_request_error` (ошибка запроса, 4xx), `api_error` (сбой ядра, провайдера или сервиса, 5xx), `rate_limit_error` (429).
- `param` — имя поля запроса, если ошибка в конкретном поле; иначе поля нет. `code` тоже может не быть, если провайдер вернул ошибку без кода.
- У 429 может быть заголовок `Retry-After`.

---

## 2. Шлюз `/v1`

Формат OpenAI Chat Completions (ADR 2). Сюда ходят сторонние программы; агентный цикл ядра (раздел 5) идёт через тот же маршрутизатор и адаптеры, но не через HTTP. Подробности перевода в форматы провайдеров — ADR 3 и 12.

### `POST /v1/chat/completions`
- `model` — `<провайдер>/<модель>`, деление по первой `/`: `openai/gpt-4o`, `groq/meta-llama/llama-4-scout`, `ollama/llama3.2`.
- Тело — до 32 МБ (картинки в base64).
- Поля, которых нет в OpenAI, передаются провайдеру как есть (`thinking`, `top_k`, `safetySettings`).
- Параметр OpenAI, которого у провайдера нет, — 400 `unsupported_parameter`, в `param` — его имя (ADR 12). Значения, которые ничего не меняют (`n: 1`, `logprobs: false`, `null`), — не ошибка.
- `stream: true` — SSE: `data: {chunk}` … `data: [DONE]`. Пока провайдер молчит, каждые 15 с идёт комментарий `: keep-alive`. Ошибка после начала потока — последнее событие `data: {"error": {...}}`, без `[DONE]`.
- `usage` в потоке — только если клиент прислал `stream_options.include_usage: true`.
- `model` в ответе — с префиксом провайдера: `openai/gpt-4o-2024-08-06`.

Что добавляют адаптеры Anthropic и Gemini к сообщению ассистента (в потоке — те же поля в `delta`):

| Поле | Смысл |
|---|---|
| `reasoning` | текст размышлений модели, для показа |
| `reasoning_details` | подписи размышлений (`{type: "reasoning.encrypted", format, data}` и т. п.). **Клиент возвращает их в истории как есть**, иначе модель теряет ход мысли или провайдер отказывает |
| `tool_calls[].extra_content.google.thought_signature` | подпись Gemini у вызова инструмента; вернуть как есть |
| `provider_content` | `{format: "anthropic-claude-v1", content: [...]}` — ход Anthropic с серверными инструментами целиком; вернуть как есть |

Все запросы пишутся в журнал (`/api/log`) без текста (ADR 6).

Ошибки: `invalid_json`, `invalid_model`, `model_not_found`, `provider_key_missing`, `secret_store_unavailable`, `request_too_large`, `unsupported_parameter`, `invalid_tool_arguments`, `invalid_value`, `provider_*`, `rate_limit_exceeded` (или код провайдера), 4xx провайдера с его кодом, `gateway_shutting_down`.

### `GET /v1/models`
Модели провайдеров, которыми можно пользоваться сейчас (есть ключ или провайдер локальный), из БД ядра, без похода к провайдерам.

```json
{"object": "list", "data": [{"id": "openai/gpt-4o", "object": "model", "owned_by": "openai"}]}
```

---

## 3. `/api` — провайдеры, пароли, модели, журнал, настройки

Для CLI и GUI. Только служебный пароль.

### `GET /api/status`
```json
{
  "pid": 12345,
  "data_dir": "/Users/me/Library/Application Support/LLM Hub",
  "providers": [ /* как в GET /api/providers */ ],
  "request_log": {"dropped": 0}
}
```
`request_log.dropped` — записи журнала, потерянные с запуска `serve` (очередь в БД переполнилась или БД отказала).

Состояния сервиса интеграций здесь нет: GUI узнаёт его по ответам маршрутов раздела 4 (503 `integrations_unavailable`).

### `GET /api/providers`
Ключ не отдаётся никогда — только его состояние.

```json
{"data": [
  {"code": "openai", "name": "OpenAI", "kind": "cloud", "base_url": "https://api.openai.com/v1",
   "builtin": true, "key": "set", "models": 42},
  {"code": "ollama", "name": "Ollama", "kind": "local", "base_url": "http://127.0.0.1:11434/v1",
   "builtin": true, "key": "not_needed", "models": 3}
]}
```
- `kind`: `cloud` | `local`.
- `key`: `set` | `missing` | `not_needed` (локальный) | `unavailable` (Keychain не отдал ключ).
- `models` — число доступных моделей в БД.
- Удалённые свои провайдеры не показываются.

### `POST /api/providers`
Добавить или заменить ключ провайдера. Перед сохранением ключ проверяется запросом списка моделей (до 10 с), этот же список сохраняется.

```json
{"code": "openai", "api_key": "sk-…", "base_url": "", "no_check": false}
```
- `base_url` — только для своего (не встроенного) провайдера; у нового своего — обязателен. Свой провайдер всегда облачный.
- `no_check: true` — сохранить без проверки; модели появятся после `models/sync`.

Ответ 200:
```json
{"code": "openai", "models": 42}
```
Ошибки: 400 `invalid_provider_code`, `api_key_required`, `base_url_not_allowed` (встроенный с `base_url`), `base_url_required`, `invalid_base_url`, `provider_key_not_needed` (ollama, lmstudio), `provider_key_rejected` (провайдер ответил 401/403); 503 `secret_store_unavailable`; ошибки связи с провайдером — `provider_*` (в тексте ключ заменён на `[key]`).

### `DELETE /api/providers/{code}`
Удаляет ключ. Модели провайдера помечаются недоступными, не удаляются (на них ссылаются журнал и чаты). Ответ 204.

Ошибки: 404 `provider_not_found`; 400 `provider_key_not_needed` (локальный встроенный); 503 `secret_store_unavailable`.

### `GET /api/tokens`
Пароли шлюза, по имени. Пароль целиком не хранится и не отдаётся.
```json
{"data": [{"name": "cursor", "prefix": "llmhub_Ab3dE", "created_at": "2026-12-01T09:00:00Z"}]}
```

### `POST /api/tokens`
```json
{"name": "cursor"}
```
Имя: латиница, цифры, `.`, `-`, `_`, до 64 символов, начинается с буквы или цифры.

Ответ 201 — **единственное место, где пароль виден целиком**:
```json
{"name": "cursor", "token": "llmhub_…"}
```
Ошибки: 400 `invalid_token_name`; 409 `token_name_taken`.

### `DELETE /api/tokens/{name}`
Действует сразу: следующий запрос с этим паролем получит 401. Ответ 204. Ошибка: 404 `token_not_found`.

### `GET /api/models?provider=<code>`
Доступные модели, по провайдеру и имени. Без `provider` — все. В отличие от `/v1/models`, показывает и модели провайдеров без ключа.

```json
{"data": [{
  "id": "openai/gpt-4o", "provider": "openai", "name": "gpt-4o", "display_name": "GPT-4o",
  "context_length": 128000, "max_output": 16384,
  "input_price": 2.5, "output_price": 10, "cache_read_price": 1.25,
  "tool_call": true, "reasoning": false, "attachment": true,
  "deprecated": false, "favorite": false
}]}
```
- Цены — USD за 1 млн токенов; `null` — неизвестно.
- `tool_call`, `reasoning`, `attachment` — из справочника, у Ollama — из `/api/show`; `null`, если неизвестно.
- `display_name` нет, если неизвестно.

### `POST /api/models/sync`
Обновляет справочник моделей (models.dev), затем списки моделей провайдеров. Провайдер с ошибкой сохраняет прежний список и не мешает остальным.

```json
{"provider": ""}
```
Пустой `provider` — все провайдеры, у которых есть ключ (и локальные). Тело обязательно, хотя бы `{}`.

Ответ 200:
```json
{
  "catalog": {"updated": true, "warning": "…только если не обновился…"},
  "providers": [{"code": "openai", "models": 42}, {"code": "groq", "models": 0, "error": "provider is unavailable: …"}]
}
```
Если `provider` задан, а ключа нет, — он в списке с `error`. Ошибка: 404 `provider_not_found`.

### `GET /api/log?since=24h&limit=100&before=<id>`
Журнал запросов к `/v1/chat/completions`, новые сверху. Текста запросов нет (ADR 6).
- `since` — период назад от «сейчас»: `90m`, `24h`, `7d`; без него — весь журнал.
- `limit` — 1…1000, по умолчанию 100.
- `before` — для следующей страницы: наименьший `id` текущей.

```json
{"data": [{
  "id": 981, "created_at": "2026-12-04T10:15:30Z", "provider": "openai", "model": "gpt-4o",
  "client": "cursor", "stream": true, "status": 200, "error_code": null,
  "prompt_tokens": 1200, "completion_tokens": 300, "usage_estimated": false, "cost_usd": 0.006,
  "first_token_ms": 420, "latency_ms": 3100
}]}
```
- `status` — HTTP-код ответа; 499 — клиент ушёл до ответа.
- `error_code` — `code` ошибки (или `type`, если кода нет); среди них `client_closed` — клиент ушёл посреди потока.
- `usage_estimated` — `true`, если стрим прервался до итогового `usage`: токены, а с ними и `cost_usd`, приблизительные (ADR 18).
- `cost_usd` — `null`, если неизвестна цена модели или нет токенов.

Ошибка: 400 `invalid_parameter`.

### `GET /api/log/summary?by=model&since=7d`
Сводка, самые дорогие сверху. `by`: `model` (по умолчанию) | `provider` | `client`.
```json
{"by": "model", "data": [{
  "key": "openai/gpt-4o", "requests": 120, "errors": 3,
  "prompt_tokens": 150000, "completion_tokens": 40000,
  "cost_usd": 0.775, "estimated_cost_usd": 0.012, "unpriced_requests": 0, "avg_latency_ms": 2800
}]}
```
`cost_usd` — сумма известных стоимостей; `estimated_cost_usd` — её приблизительная часть, от прерванных стримов (ADR 18); `unpriced_requests` — запросы, у которых цены нет и которые в сумму не вошли. Если `unpriced_requests == requests`, цена не известна ни у одного запроса: `cost_usd` тогда 0, но это «неизвестно», а не «бесплатно» (`llmhub log --by` показывает `-`).

Ошибка: 400 `invalid_parameter`.

### Настройки
Значения, которые пользователь поменял сам (ADR 11). Незаданная настройка — значение по умолчанию из кода. Ключи — только эти:

| Ключ | По умолчанию | Применяется |
|---|---|---|
| `integrations.command` | — (сервис не запускается) | после перезапуска `serve` |
| `serve.shutdown_timeout` | `5s` | после перезапуска `serve` |
| `cloud.first_byte_timeout`, `cloud.idle_timeout` | `5m0s`, `2m0s` | со следующего запроса |
| `local.first_byte_timeout`, `local.idle_timeout` | `10m0s`, `5m0s` | со следующего запроса |

Длительности — в форме Go (`90s`, `5m`, `1h30m`), только положительные. Таймауты провайдеров — общие для типа (облачный, локальный); свой таймаут провайдера важнее.

#### `GET /api/settings`
Все ключи по порядку таблицы:
```json
{"data": [
  {"key": "integrations.command", "value": "uv run llmhub-integrations", "default": null, "restart_required": true},
  {"key": "cloud.idle_timeout", "value": null, "default": "2m0s", "restart_required": false}
]}
```
`value: null` — не задана; `default: null` — значения по умолчанию нет (функция выключена); `restart_required` — настройку `serve` читает только при запуске.

#### `PUT /api/settings/{key}`
```json
{"value": "10m"}
```
Ответ 200 — настройка в том же виде, что в списке. Пробелы по краям обрезаются. Ошибка: 400 `invalid_parameter` — неизвестный ключ, пустое или отсутствующее `value`, длительность, которая не разбирается или не больше нуля.

#### `DELETE /api/settings/{key}`
Вернуть значение по умолчанию. Ответ 200 — настройка с `value: null`; незаданную удалять можно. Ошибка: 400 `invalid_parameter` — неизвестный ключ.

Сервис интеграций при смене `integrations.command` не перезапускается: новая команда действует со следующего запуска `serve`.

---

## 4. `/api` — MCP и локальные модели

GUI ходит только в ядро; к сервису интеграций обращается ядро (ADR 13). Ошибки вызовов сервиса одинаковы во всех маршрутах раздела:
- сервис не запущен или не отвечает (в том числе `integrations.command` не задана, см. «Настройки» в разделе 3) — 503 `integrations_unavailable`;
- не ответил вовремя (раздел 7) — 504 `integrations_timeout`;
- ответил ошибкой в формате OpenAI — она уходит клиенту как есть, с его статусом и `code`;
- ответил ошибкой в другом виде или сломанным JSON — 502 `integrations_error`, начало его ответа в `message`.

Ядро — источник правды о настройках MCP: серверы, команды, env, разрешения. Значения env (токены) лежат в Keychain, запись `mcp:<server>`, и через API не отдаются никогда.

### Каталог MCP

#### `GET /api/mcp/catalog?query=&recommended=`
Каталог из БД ядра (его присылает сервис интеграций), весь, без страниц.
- `query` — подстрока в `registry_name` или `description`, без учёта регистра (`%` и `_` — обычные символы).
- `recommended=true` — только рекомендованные; значение не `true`/`false` (и `1`/`0`) — 400 `invalid_parameter`.
- Сначала рекомендованные, затем по `registry_name`.

```json
{"data": [{
  "registry_name": "io.github.modelcontextprotocol/server-filesystem", "version": "1.2.0",
  "description": "Read and write local files", "package_type": "npm", "is_recommended": true
}]}
```
`package_type`: `npm` | `pypi` | `remote` | `""` (неизвестно). Пустые `version` и `description` — `""`, не `null`.

#### `POST /api/mcp/catalog/refresh`
Тело не нужно. Ядро просит сервис скачать реестр заново; ответ 202 без тела, как только сервис принял просьбу. Новый каталог появится в `GET /api/mcp/catalog`, когда сервис пришлёт его в `PUT /internal/mcp/catalog`.

### Серверы MCP

Имя сервера — `^[A-Za-z0-9][A-Za-z0-9-]{0,31}$`: латиница, цифры и `-`, без `_`, чтобы имя инструмента для модели `<server>__<tool>` однозначно делилось обратно.

Объект сервера:
```json
{
  "name": "github", "catalog_entry": "io.github.github/github-mcp-server",
  "transport": "stdio", "command_or_url": "npx -y @github/mcp-server",
  "enabled": true, "status": "running", "last_error": null, "tools": 12
}
```
- `catalog_entry` — `registry_name` из каталога или `null`, если добавлен вручную.
- `transport`: `stdio` | `http`. Для `stdio` `command_or_url` — командная строка, её запускает сервис; для `http` — URL `http(s)://…`.
- `status`: `running` | `stopped` | `error`; `last_error` — текст причины только при `error`, иначе `null`. Статус ставит ядро по ответу на `connect` и сервис через `PATCH /internal/mcp/servers/{name}`. При запуске `serve` все серверы становятся `stopped` (и `last_error` — `null`): статусы прошлого запуска относятся к процессам, которых уже нет.
- `tools` — число доступных инструментов; сами инструменты — в `GET /api/mcp/servers/{name}/tools`.
- Имён переменных env в объекте нет.

#### `GET /api/mcp/servers`
`{"data": [сервер, …]}`, по имени. Скрытые (удалённые, но с историей вызовов) не показываются.

#### `POST /api/mcp/servers`
Из каталога:
```json
{"name": "github", "catalog_entry": "io.github.github/github-mcp-server", "env": {"GITHUB_TOKEN": "ghp_…"}}
```
Вручную:
```json
{"name": "files", "transport": "stdio", "command_or_url": "npx -y @modelcontextprotocol/server-filesystem /Users/me/docs"}
```
- Либо `catalog_entry`, либо `transport` + `command_or_url`, не вместе. Из каталога `transport` и `command_or_url` берутся из `run_config` записи (раздел 6).
- `env` → Keychain (`mcp:<name>`), в БД не пишется.
- Ответ 201 — объект сервера со `status: "stopped"` (`tools` — 0 у нового сервера). Подключение идёт в фоне: ядро просит сервис подключиться (`connect`, до 2 минут), сохраняет инструменты (все с разрешением `ask`) и ставит `running`; не вышло — `error` и причина в `last_error` (в том числе «the integrations service is not running»). GUI опрашивает `GET /api/mcp/servers`.
- Имя скрытого сервера можно занять: строка оживает с новыми настройками, старые инструменты и их разрешения сохраняются и сопоставляются по имени.

Ошибки: 400 `invalid_parameter` (`param`: `name` — имя не по правилу; `catalog_entry` — заданы и запись, и команда, записи нет в каталоге, в её `run_config` нет `transport` или `command_or_url`; `transport` — не `stdio` и не `http`; `command_or_url` — пустая команда или не `http(s)`-URL; `env` — пустое имя переменной); 409 `mcp_server_name_taken`; 503 `secret_store_unavailable`.

#### `PATCH /api/mcp/servers/{name}`
```json
{"enabled": false, "env": {"GITHUB_TOKEN": "ghp_new…"}}
```
Оба поля необязательны. `env` заменяет весь набор (`{}` — очистить). Ответ 200 — объект сервера; работа с сервисом идёт в фоне:
- `enabled: false` у включённого — ядро просит сервис остановить сервер и ставит `status: "stopped"`; инструменты выключенного сервера модели не предлагаются.
- `enabled: true` у выключенного или новый `env` у включённого — переподключение, как при добавлении.

Ошибки: 404 `mcp_server_not_found`; 503 `secret_store_unavailable`.

#### `DELETE /api/mcp/servers/{name}`
Удаляет `env` из Keychain. Если на инструменты сервера ссылаются вызовы из чатов — сервер скрывается (выключен, `stopped`), иначе удаляется с инструментами. Ответ 204. Затем ядро в фоне просит сервис остановить сервер; если сервис не отвечает, удаление всё равно прошло.

Ошибки: 404 `mcp_server_not_found`; 503 `secret_store_unavailable`.

#### `POST /api/mcp/servers/{name}/sync`
Тело не нужно. Переподключиться сейчас и обновить список инструментов: ядро ждёт `connect` (до 2 минут). Ответ 200 — объект сервера после подключения. Если не вышло — ошибка сервиса (см. начало раздела), а в сервере `status: "error"` и `last_error`.

Ошибки: 404 `mcp_server_not_found`; 409 `mcp_server_disabled` (сервер выключен); 503 `secret_store_unavailable`; ошибки сервиса.

### Инструменты

#### `GET /api/mcp/servers/{name}/tools`
Доступные инструменты сервера, по имени.
```json
{"data": [{
  "name": "create_issue", "description": "Create a GitHub issue",
  "input_schema": {"type": "object", "properties": {"title": {"type": "string"}}},
  "permission": "ask"
}]}
```
`input_schema` — `null`, если сервер её не дал; `description` — `""`. `permission`: `ask` — спрашивать каждый раз; `allow` — вызывать без вопроса; `deny` — не предлагать модели.

При обновлении списка: у инструмента с тем же именем разрешение сохраняется, новый получает `ask`, пропавший становится недоступным (не удаляется: на него ссылается история).

Ошибка: 404 `mcp_server_not_found`.

#### `PATCH /api/mcp/servers/{name}/tools/{tool}`
```json
{"permission": "allow"}
```
Ответ 200 — объект инструмента. Ошибки: 404 `mcp_server_not_found`, `mcp_tool_not_found`; 400 `invalid_permission` (`param: "permission"`).

### Локальные модели

Модели с Hugging Face, которые сервис интеграций скачивает в Ollama. Имя в Ollama — `hf.co/<hf_repo>:<quantization>`, без `quantization` — `hf.co/<hf_repo>` (Ollama берёт квантизацию репозитория по умолчанию): так Ollama сама тянет модели с Hugging Face. Ядро знает имя заранее и сразу заводит модель `ollama/<имя>` в справочнике, недоступной до конца загрузки.

Объект:
```json
{
  "id": 7, "hf_repo": "bartowski/Llama-3.2-3B-Instruct-GGUF", "quantization": "Q4_K_M",
  "model": "ollama/hf.co/bartowski/Llama-3.2-3B-Instruct-GGUF:Q4_K_M",
  "status": "downloading", "progress": 0.42, "size_bytes": 2019373888, "error": null
}
```
- `quantization` — `null`, если не задана.
- `status`: `downloading` | `ready` | `error`; `error` — текст причины только при `error`.
- `progress` — 0…1 или `null`, пока сервис его не прислал; `size_bytes` — так же.
- `model` — id для `/v1/chat/completions` и чатов; пользоваться можно с `status: "ready"`.

#### `GET /api/local-models`
`{"data": [объект, …]}`, по `hf_repo`, затем по `quantization`. GUI опрашивает его, пока есть `downloading`.

#### `GET /api/local-models/search?query=`
Поиск на Hugging Face через сервис интеграций (до 30 с); `query` передаётся как есть, пустой тоже. Ответ сервиса уходит клиенту без изменений:
```json
{"data": [{"hf_repo": "bartowski/Llama-3.2-3B-Instruct-GGUF", "quantizations": ["Q4_K_M", "Q8_0"],
           "size_bytes": 2019373888, "downloads": 120000}]}
```
`size_bytes`, `downloads` — число или `null`. Ошибки: ошибки сервиса.

#### `POST /api/local-models`
```json
{"hf_repo": "bartowski/Llama-3.2-3B-Instruct-GGUF", "quantization": "Q4_K_M"}
```
`quantization` необязательно. Ядро сразу заводит модель `ollama/<имя>` (недоступной) и локальную модель со `status: "downloading"`, потом просит сервис скачать её (`POST /local/models/pull`). Прогресс приходит от сервиса в `/internal/local-models/status`.
- Ответ 202 — объект со `status: "downloading"`.
- Такая модель (`hf_repo` + `quantization`) уже есть и не в `error` — 200 с ней же, сервис не вызывается.
- Есть в `error` — загрузка начинается заново (`progress` и `error` сбрасываются), 202.
- Сервис не принял просьбу — ошибка сервиса (см. начало раздела), а модель остаётся в списке со `status: "error"` и текстом ошибки; следующий POST пробует снова.

Ошибки: 400 `invalid_parameter` (`param: "hf_repo"`: не в форме `org/name`); ошибки сервиса.

#### `DELETE /api/local-models/{id}`
Ядро просит сервис удалить модель из Ollama, затем удаляет строку; модель `ollama/…` становится недоступной (не удаляется: на неё ссылаются журнал и чаты). Если сервис ответил 404 (в формате OpenAI) — модели в Ollama уже нет, строка удаляется всё равно. Ответ 204.

Ошибки: 404 `local_model_not_found`; ошибки сервиса (строка тогда остаётся).

---

## 5. `/api` — чаты, навыки, агентный цикл

Чаты GUI и `llmhub chat` хранятся в БД ядра, текст в том числе (CLAUDE.md: в журнал текст не попадает, в историю чатов — да). Агентный цикл — только здесь; `/v1` остаётся чистым шлюзом, сторонние программы работают с инструментами сами.

### Чаты

Объект чата:
```json
{
  "id": 15, "title": "Разбор PR", "model": "anthropic/claude-sonnet-4-5", "skill_id": 3,
  "source": "gui", "created_at": "2026-12-04T09:00:00Z", "updated_at": "2026-12-04T09:20:00Z"
}
```
- `title` — `null`, пока не задан (пустая строка тоже сохраняется как `null`); GUI тогда показывает начало первого сообщения.
- `skill_id` — `null`, если навыка нет.
- `source`: `gui` | `cli`. Чаты `llmhub chat` видны в GUI.
- `updated_at` — время последнего сообщения или `PATCH`.

#### `GET /api/conversations?limit=50&before=<id>`
Чаты, недавние сверху: по `updated_at`, при равенстве — по `id`, оба по убыванию. `limit` — 1…200, по умолчанию 50. `before` — для следующей страницы: `id` последнего чата текущей; чат с таким `id` должен существовать, иначе страница пустая. Ошибка: 400 `invalid_parameter` (без `param`).

#### `POST /api/conversations`
```json
{"model": "anthropic/claude-sonnet-4-5", "skill_id": 3, "title": null, "source": "gui"}
```
`skill_id`, `title` необязательны; `source` — по умолчанию `gui`. Ответ 201 — объект чата.

Ядро проверяет только форму `model` и провайдера. Модели, которой нет в справочнике, оно заводит строку (недоступной); есть ли она у провайдера, выяснится на первом сообщении.

Ошибки: 400 `invalid_model` (не `<провайдер>/<модель>`), `invalid_parameter` (`param: "source"`); 404 `model_not_found` (нет такого провайдера), `skill_not_found`.

#### `GET /api/conversations/{id}`
Объект чата и все сообщения по порядку:
```json
{
  "id": 15, "title": "Разбор PR", "model": "anthropic/claude-sonnet-4-5", "skill_id": 3,
  "source": "gui", "created_at": "…", "updated_at": "…",
  "messages": [
    {"id": 101, "role": "user", "message": {"role": "user", "content": "Открой issue про падение тестов"},
     "created_at": "…"},
    {"id": 102, "role": "assistant",
     "message": {"role": "assistant", "content": null, "reasoning_details": [ … ],
                 "tool_calls": [{"id": "call_1", "type": "function",
                                 "function": {"name": "github__create_issue", "arguments": "{\"title\":\"…\"}"}}]},
     "mcp_calls": [{"id": 55, "tool_call_id": "call_1", "server": "github", "tool": "create_issue",
                    "arguments": {"title": "…"}, "status": "ok", "decision": "once",
                    "result": [{"type": "text", "text": "Issue #12 created"}], "created_at": "…"}],
     "created_at": "…"},
    {"id": 103, "role": "tool",
     "message": {"role": "tool", "tool_call_id": "call_1", "content": "Issue #12 created"}, "created_at": "…"},
    {"id": 104, "role": "assistant", "message": {"role": "assistant", "content": "Готово: issue #12."},
     "mcp_calls": [], "created_at": "…"}
  ]
}
```
- `message` — сообщение OpenAI целиком, со всеми полями провайдера (`reasoning_details`, `provider_content`, подписи). `role` снаружи дублирует `message.role`.
- `message.content` у `role: "tool"` — текст, который получила модель (текстовые части результата через перевод строки, остальные — JSON).
- `mcp_calls` — журнал вызовов MCP, которые сделало это сообщение, по порядку; есть только у `role: "assistant"` (пустой массив, если вызовов не было). По нему GUI после перезагрузки показывает решения и результаты:
  - `id` — номер вызова в ядре, тот же, что `tool_call_id` в событиях потока и `{id}` в `POST /api/tool-calls/{id}/decision`;
  - `tool_call_id` — id вызова от модели (`call_…`), как в `message.tool_calls[].id`; `null`, если модель его не дала;
  - `server`, `tool` — настоящие имена (у скрытого сервера и пропавшего инструмента тоже);
  - `arguments` — как в событии `tool_call`: JSON-объект или строка, если модель прислала невалидный JSON;
  - `status` — как в `tool_result`, плюс `pending`, пока вызов ждёт решения или выполняется;
  - `decision` — `once` | `always` | `deny` от пользователя, `auto` — решило разрешение `allow` или `deny`, `null` — никто не решил (`timeout`, клиент ушёл);
  - `result` — массив content из MCP, как в `tool_result`; `null`, пока `pending`.
  Вызовы инструментов, которых нет (`Unknown tool`), вызовы сверх лимита и после остановки хода в журнал не попадают, как и в события.
- Имя инструмента в `tool_calls` — то, что видит модель (`<server>__<tool>`).
- Навык в сообщениях не хранится: его текст подставляется системным сообщением при каждом запросе к модели.

Ошибка: 404 `conversation_not_found`.

#### `PATCH /api/conversations/{id}`
```json
{"title": "Новое имя", "model": "openai/gpt-4o", "skill_id": null}
```
Все поля необязательны; `title: ""` — убрать имя; `skill_id: null` — убрать навык. Ответ 200 — объект чата. Ошибки: 404 `conversation_not_found`, `model_not_found`, `skill_not_found`; 400 `invalid_model`, `invalid_parameter` (`param: "skill_id"`).

#### `DELETE /api/conversations/{id}`
Удаляет чат насовсем, с сообщениями и вызовами; у записей журнала `conversation_id` обнуляется. Ответ 204. Ошибка: 404 `conversation_not_found`.

### Навыки

Навык — именованный системный промпт.
```json
{"id": 3, "name": "reviewer", "description": "Строгий ревьюер Go", "prompt": "You are…", "updated_at": "…"}
```
`description` — `""`, если не задано.

- `GET /api/skills` → `{"data": [навык, …]}`, по имени.
- `POST /api/skills` `{name, description?, prompt}` → 201, навык. `name` и `prompt` обязательны; пробелы по краям обрезаются, после этого они не должны быть пустыми.
- `PATCH /api/skills/{id}` `{name?, description?, prompt?}` → 200, навык.
- `DELETE /api/skills/{id}` → 204; у чатов с этим навыком `skill_id` становится `null`.

Ошибки: 400 `invalid_parameter` (`param`: `name` или `prompt`); 404 `skill_not_found`; 409 `skill_name_taken`.

### Сообщение и агентный цикл

#### `POST /api/conversations/{id}/messages`
```json
{"content": "Открой issue про падение тестов"}
```
`content` — непустая строка или непустой массив частей OpenAI (`[{"type": "text", …}, {"type": "image_url", …}]`). Тело — до 32 МБ, как у `/v1`.

Ядро сохраняет сообщение пользователя и запускает цикл:
1. Запрос к модели чата через тот же маршрутизатор, что `/v1` (в журнал — с `conversation_id`, программа `llmhub`). В запросе — системное сообщение навыка, вся история, инструменты включённых серверов с разрешением `ask` или `allow`. Инструментов в запросе нет, только если известно, что модель их не умеет: `tool_call: false` у модели (как в `GET /api/models`), а если там `null` — в справочнике. Неизвестной модели инструменты передаются: решает провайдер; если он отверг запрос из-за них, ошибка приходит событием `error`, повтора без инструментов нет (ADR 17).
2. Ответ модели сохраняется. Если в нём вызовы инструментов — каждый идёт в сервис интеграций (`allow` — сразу, `ask` — после решения пользователя), результат сохраняется сообщением `role: "tool"`, и цикл возвращается к шагу 1.
3. Ход кончается, когда модель отвечает без вызовов, на ошибке или на лимите: **20 вызовов инструментов на одно сообщение пользователя**.

Имя инструмента для модели — `<server>__<tool>`; символы вне `[A-Za-z0-9_-]` заменяются на `_`, имя обрезается до 64 символов (ограничение OpenAI); если после обрезки имена совпали, предлагается только первый (по серверу и имени). Соответствие обратно ядро держит у себя; в событиях — настоящие `server` и `tool`. Если модель вызвала инструмент, которого нет, событий нет: модель получает ответ `Unknown tool "…".`

Ошибки до начала потока — обычный JSON со статусом: 404 `conversation_not_found`; 409 `conversation_busy` (в этом чате уже идёт ход); 400 `invalid_json`, `invalid_parameter` (`param: "content"`); 413 `request_too_large`. Всё остальное, включая ошибки модели и провайдера (`model_not_found`, `provider_key_missing`, …), приходит уже в потоке событием `error`.

Дальше ответ 200, `Content-Type: text/event-stream`. Каждое событие — одна строка `data: <JSON>` с полем `type`. Пока ничего не происходит (модель думает, ждём решения), каждые 15 с идёт комментарий `: keep-alive`. Строки `[DONE]` нет — конец хода обозначает событие `done`.

Типы событий:

| `type` | Поля | Когда |
|---|---|---|
| `message.start` | `message_id` | провайдер начал отвечать (ответов модели в ходе может быть несколько) |
| `delta` | `content?`, `reasoning?` | кусок текста или размышлений |
| `message.end` | `message_id`, `finish_reason`, `usage` | ответ модели сохранён |
| `tool_call` | `tool_call_id`, `server`, `tool`, `arguments` | модель вызвала инструмент |
| `approval_required` | `tool_call_id`, `server`, `tool`, `arguments` | нужен ответ пользователя |
| `tool_result` | `tool_call_id`, `status`, `content` | инструмент ответил (или нет) |
| `error` | `error` | ход прерван ошибкой |
| `done` | — | ход закончен, поток закрывается |

- `tool_call_id` — номер вызова в ядре (число): его передают в `POST /api/tool-calls/{id}/decision`. Это не id вызова от модели (`call_…` в `message.tool_calls`): тот в события не попадает.
- `arguments` — JSON-объект, который прислала модель (пустые аргументы — `{}`); если модель прислала невалидный JSON — строка как есть, а вызов получает `tool_result` со `status: "error"`.
- `finish_reason` — как прислал провайдер (`stop`, `length`, `tool_calls`, …) или `null`; `usage` — в формате OpenAI или `null`. Оба поля есть всегда.
- `status` в `tool_result`: `ok` | `error` (сервер ответил `is_error`, вызов не удался, сервис недоступен или не ответил за 2 минуты, невалидные аргументы) | `denied` (разрешение `deny`, отказ пользователя, клиент ушёл, пока ждали решения) | `timeout` (пользователь не ответил за 5 минут).
- `content` в `tool_result` — массив content из MCP как есть (`[{"type": "text", "text": "…"}]`, может быть `[]`); если вызова не было (`denied`, `timeout`, ошибка до вызова) — один текстовый элемент с причиной.
- `error` — `{message, type, code}` как в разделе 1. После `error` всегда идёт `done`.
- `message.start` уходит, только когда провайдер ответил; ошибка до этого — `error` без `message.start`. Ошибка посреди ответа — `error` без `message.end`.

Пример хода с вызовом, который ждёт разрешения:
```
data: {"type":"message.start","message_id":102}
data: {"type":"delta","reasoning":"Нужно создать issue…"}
data: {"type":"message.end","message_id":102,"finish_reason":"tool_calls","usage":{"prompt_tokens":900,"completion_tokens":60,"total_tokens":960}}
data: {"type":"tool_call","tool_call_id":55,"server":"github","tool":"create_issue","arguments":{"title":"Tests fail"}}
data: {"type":"approval_required","tool_call_id":55,"server":"github","tool":"create_issue","arguments":{"title":"Tests fail"}}
: keep-alive
data: {"type":"tool_result","tool_call_id":55,"status":"ok","content":[{"type":"text","text":"Issue #12 created"}]}
data: {"type":"message.start","message_id":104}
data: {"type":"delta","content":"Готово: "}
data: {"type":"delta","content":"issue #12."}
data: {"type":"message.end","message_id":104,"finish_reason":"stop","usage":{"prompt_tokens":1000,"completion_tokens":8,"total_tokens":1008}}
data: {"type":"done"}
```

Пример ошибки посреди хода:
```
data: {"type":"error","error":{"message":"the model made 20 tool calls for one message, the most allowed","type":"invalid_request_error","code":"tool_limit_reached"}}
data: {"type":"done"}
```

Коды в событии `error`: `tool_limit_reached`, ошибки маршрутизатора и провайдера как у `/v1` (`model_not_found`, `provider_key_missing`, `provider_*`, `rate_limit_exceeded`, …), `gateway_shutting_down`, `internal_error`.

На лимите вызовы сверх него не выполняются и событий не получают; модель получает на них текстовый ответ, чтобы история осталась целой.

**Клиент закрыл поток** — ход останавливается: запрос к модели отменяется, вызов, который ждёт решения, получает отказ (`denied`). Уже сохранённое остаётся; ответ модели, оборванный на середине, сохраняется только своим текстом, без недописанных вызовов инструментов, — иначе история сломается на следующем запросе.

#### `POST /api/tool-calls/{id}/decision`
```json
{"decision": "once"}
```
`{id}` — `tool_call_id` из события. `decision`: `once` — разрешить этот вызов; `always` — разрешить и поставить инструменту `allow`; `deny` — отказать. Ответ 204, цикл продолжается в открытом потоке.

Ждёт до 5 минут с события `approval_required`; потом вызов получает `timeout` сам.

Ошибки: 404 `tool_call_not_found`; 409 `tool_call_not_pending` (уже решён или не ждёт решения); 400 `invalid_parameter` (`param: "decision"`).

---

## 6. `/internal` — для сервиса интеграций

Сервис интеграций не открывает SQLite (ADR 9) и не хранит настроек: всё, что он узнал сам, пишет сюда. Только служебный пароль; пароль шлюза — 403 `forbidden`. Ответ на успех — 204 без тела. Ошибки полей — 400 `invalid_parameter` с `param`; неизвестное поле — 400 `invalid_json`.

#### `PUT /internal/mcp/catalog`
Заменяет каталог целиком. Тело — до 32 МБ.
```json
{"entries": [{
  "registry_name": "io.github.github/github-mcp-server", "version": "0.5.0",
  "description": "GitHub API", "package_type": "npm", "is_recommended": true,
  "run_config": {"transport": "stdio", "command_or_url": "npx -y @github/mcp-server", "env_keys": ["GITHUB_TOKEN"]}
}]}
```
- `registry_name` обязательно; `package_type` — `npm` | `pypi` | `remote` или пусто.
- `run_config` — любой JSON, его готовит сервис и ядро хранит как есть. Ядро читает из него только `transport` и `command_or_url` — для нового сервера из каталога, не разбираясь в npm и pypi; без них сервер из этой записи не добавить. Остальное (например `env_keys`) ядро не читает и через `/api` не отдаёт.
- Записи, на которые ссылаются серверы, ядро не удаляет, даже если их нет в новом каталоге.

#### `PUT /internal/mcp/servers/{name}/tools`
Список инструментов сервера изменился сам (MCP-уведомление `tools/list_changed`). При подключении этот вызов не нужен: список приходит в ответе на `connect`. Тело — до 32 МБ.
```json
{"tools": [{"name": "create_issue", "description": "Create a GitHub issue", "input_schema": {"type": "object"}}]}
```
`name` обязательно. Разрешения ядро сохраняет по имени (раздел 4). Ошибка: 404 `mcp_server_not_found` (нет или скрыт).

#### `PATCH /internal/mcp/servers/{name}`
Сервер запустился, остановился или упал.
```json
{"status": "error", "last_error": "npx: command not found"}
```
`status`: `running` | `stopped` | `error`; `last_error` сохраняется только с `error`, без секретов. Ошибки: 404 `mcp_server_not_found`; 400 `invalid_parameter`.

#### `POST /internal/local-models/status`
Прогресс загрузки. Слать не чаще раза в секунду и обязательно — последний статус (`ready` или `error`).
```json
{"hf_repo": "bartowski/Llama-3.2-3B-Instruct-GGUF", "quantization": "Q4_K_M",
 "ollama_name": "hf.co/bartowski/Llama-3.2-3B-Instruct-GGUF:Q4_K_M",
 "status": "downloading", "progress": 0.42, "size_bytes": 2019373888, "error": null}
```
- `hf_repo`, `ollama_name`, `status` обязательны; `progress` — 0…1; `quantization`, `progress`, `size_bytes`, `error` необязательны.
- Обновляет строку по `(hf_repo, quantization)`; строку заводит только `POST /api/local-models`. Отчёт о модели, которой нет (пользователь удалил её во время загрузки), — 404 `local_model_not_found`, строка не создаётся; сервис такой ответ просто принимает к сведению. `ollama_name` — тот, что пришёл в `POST /local/models/pull`.
- Отчёт без `progress` или `size_bytes` оставляет прежние значения. `error` сохраняется только со `status: "error"`.
- На `ready` ядро делает модель `ollama/<ollama_name>` доступной и в фоне обновляет список моделей локальных провайдеров (как `models/sync`).

Ошибки: 400 `invalid_parameter` (`hf_repo`, `ollama_name`, `status`, `progress`); 404 `local_model_not_found`.

---

## 7. Сервис интеграций :4100

Пишет Артём; вызывает ядро. Python-сервис, слушает только `127.0.0.1:4100`.

### Запуск
- Ядро запускает сервис дочерним процессом при `llmhub serve`: `/bin/sh -c "<integrations.command>"` (настройка ядра: `llmhub settings set integrations.command "…"` или `PUT /api/settings/integrations.command`; действует со следующего запуска `serve`), в своей группе процессов. Не задана — не запускает, и маршруты раздела 4, которым нужен сервис, отвечают 503 `integrations_unavailable`.
- Окружение — как у `serve`, плюс `LLMHUB_URL` (адрес ядра, `http://127.0.0.1:4000`) и `LLMHUB_TOKEN` (служебный пароль этого запуска `serve`).
- stdout и stderr сервиса построчно пишутся в лог `serve`.
- Сервис завершился — перезапуск через 2 с. Если он проработал меньше 30 с, пауза удваивается (2, 4, 8… до 1 минуты); после долгой работы — снова 2 с.
- При остановке `serve` группа процессов сервиса получает SIGTERM, через 5 с — SIGKILL; вместе с сервисом должны остановиться и его MCP-серверы.
- Готовность ядро не проверяет: о сервисе оно узнаёт по ответам на свои вызовы.

### Авторизация
В обе стороны — служебный пароль, `Authorization: Bearer <token>`: ядро шлёт его на каждом запросе к сервису (и на `/health`), сервис шлёт его в `/internal/*`. Сервис проверяет пароль на каждом запросе к себе; неверный — 401 `invalid_api_key`. Пароль новый при каждом запуске `serve`, но и сервис перезапускается вместе с `serve`, так что `LLMHUB_TOKEN` всегда актуален.

### Формат
JSON. Ошибки — в формате OpenAI из раздела 1: ядро отдаёт их GUI как есть (статус и `code`), поэтому в `message` не должно быть значений env. Ошибка в другом виде становится 502 `integrations_error`. Ответ — не больше 32 МБ.

### Таймауты на стороне ядра
| Вызов | Таймаут |
|---|---|
| `/mcp/servers/{name}/connect` | 2 мин (первый `npx` скачивает пакет) |
| `/mcp/tools/call` | 2 мин |
| остальные | 30 с |

Не ответил вовремя — ядро отвечает GUI 504 `integrations_timeout` (вызов инструмента — `tool_result` со `status: "error"`).

Длинные работы (реестр MCP, загрузка модели) сервис отвечает сразу 202 и доделывает сам, сообщая результат в `/internal/*`. Ядро принимает любой ответ 2xx.

### Маршруты

#### `GET /health`
200 `{"status": "ok"}`. Ядро его пока не вызывает.

#### `POST /mcp/catalog/refresh`
Без тела. 202 сразу; сервис скачивает реестр MCP и шлёт `PUT /internal/mcp/catalog`.

#### `POST /mcp/servers/{name}/connect`
Запустить (или перезапустить) сервер и получить его инструменты.
```json
{"transport": "stdio", "command_or_url": "npx -y @github/mcp-server", "env": {"GITHUB_TOKEN": "ghp_…"}}
```
`env` — всегда объект (`{}`, если пусто). Ответ 200:
```json
{"tools": [{"name": "create_issue", "description": "Create a GitHub issue", "input_schema": {"type": "object"}}]}
```
Не вышло — ошибка (например, 502 с текстом причины). Статус `running`/`error` ядро ставит само по ответу; `PATCH /internal/mcp/servers/{name}` — для того, что случилось потом.

#### `POST /mcp/servers/{name}/stop`
Без тела. 204; сервера нет — тоже 204.

#### `POST /mcp/tools/call`
Вызов инструмента. Ядро передаёт всё нужное для запуска: если сервер не запущен, сервис запускает его сам. Инструменты выключенных серверов ядро не вызывает.
```json
{"server": "github", "tool": "create_issue", "arguments": {"title": "Tests fail"},
 "transport": "stdio", "command_or_url": "npx -y @github/mcp-server", "env": {"GITHUB_TOKEN": "ghp_…"}}
```
`arguments` и `env` — всегда объекты. Ответ 200 — результат MCP как есть:
```json
{"content": [{"type": "text", "text": "Issue #12 created"}], "is_error": false}
```
Ошибка инструмента — это 200 с `is_error: true`. Ошибка ответа (4xx/5xx) — только если вызов не состоялся: сервер не запустился, нет такого инструмента. Нет `content` — ядро считает его `[]`.

#### `GET /local/search?query=`
Поиск GGUF-моделей на Hugging Face. Ответ ядро отдаёт GUI как есть.
```json
{"data": [{"hf_repo": "bartowski/Llama-3.2-3B-Instruct-GGUF", "quantizations": ["Q4_K_M", "Q8_0"],
           "size_bytes": 2019373888, "downloads": 120000}]}
```
`size_bytes` — размер самой ходовой квантизации или `null`.

#### `POST /local/models/pull`
```json
{"hf_repo": "bartowski/Llama-3.2-3B-Instruct-GGUF", "quantization": "Q4_K_M",
 "ollama_name": "hf.co/bartowski/Llama-3.2-3B-Instruct-GGUF:Q4_K_M"}
```
`quantization` — `""`, если не задана. Скачать под именем `ollama_name` (правило — раздел 4). 202 сразу; прогресс и итог — в `POST /internal/local-models/status` с тем же `ollama_name`.

#### `DELETE /local/models/{ollama_name}`
Удалить модель из Ollama; `ollama_name` в пути — один сегмент, `/` закодирован как `%2F` (`/local/models/hf.co%2Fbartowski%2FLlama-3.2-3B-Instruct-GGUF:Q4_K_M`). 204; модели нет — 204 или 404 в формате OpenAI (другой 404 ядро сочтёт ошибкой).

---

## 8. Коды ошибок

GUI держит словарь по этим кодам (ADR 10). Новый код в ядре — новая строка здесь и в словаре. Кроме этих, через `/api` могут прийти коды провайдеров (`/v1`) и коды сервиса интеграций (раздел 4).

| Код | HTTP | Где | Смысл |
|---|---|---|---|
| `invalid_api_key` | 401 | везде | нет пароля или он неверный |
| `forbidden` | 403 | `/api`, `/internal` | пароль шлюза вместо служебного |
| `unknown_url` | 404 | везде | нет такого пути или метода |
| `method_not_allowed` | 405 | `/v1` | неверный метод |
| `invalid_json` | 400 | везде | тело не JSON или в нём неизвестное поле (`/api`, `/internal`) |
| `request_too_large` | 413 | везде | тело больше предела |
| `invalid_parameter` | 400 | `/api`, `/internal` | неверное поле тела (`param` — его имя), параметр запроса или неизвестный ключ настройки |
| `internal_error` | 500 | везде; событие чата | сбой ядра, подробности в логе `serve` |
| `invalid_model` | 400 | `/v1`, `/api/conversations` | `model` не в форме `<провайдер>/<модель>` |
| `model_not_found` | 404 | `/v1`, `/api/conversations`; событие чата | нет провайдера с таким кодом или в `model` нет `/` |
| `provider_key_missing` | 424 | `/v1`; событие чата | у провайдера нет ключа |
| `secret_store_unavailable` | 503 | `/v1`, `/api` | Keychain не отдал или не принял ключ или env |
| `unsupported_parameter` | 400 | `/v1` | провайдер не умеет параметр, в `param` — его имя |
| `invalid_tool_arguments` | 400 | `/v1` | `tool_calls[].function.arguments` в истории — не JSON (Anthropic, Gemini) |
| `invalid_value` | 400 | `/v1` | неверное значение поля (`stop`, часть с картинкой), в `param` — его имя |
| `provider_auth_failed` | 502 | `/v1`; событие чата | провайдер отверг ключ (его 401/403) |
| `provider_timeout` | 504 | `/v1`, `/api`; событие чата | провайдер не ответил вовремя |
| `provider_unavailable` | 502 | `/v1`, `/api`; событие чата | не удалось соединиться с провайдером |
| `provider_error` | 502 | `/v1`; событие чата | 5xx провайдера или ошибка в его потоке |
| `rate_limit_exceeded` | 429 | `/v1`; событие чата | лимит провайдера (если он не дал свой код); `Retry-After` |
| *код провайдера* | 4xx | `/v1`; событие чата | прочие 4xx провайдера идут с его `code` как есть |
| `gateway_shutting_down` | 503 | `/v1`; событие чата | `serve` останавливается; в потоке — событие |
| `client_closed` | — | журнал | клиент ушёл посреди ответа; клиенту не отдаётся |
| `invalid_provider_code` | 400 | `/api/providers` | недопустимый код провайдера |
| `api_key_required` | 400 | `/api/providers` | пустой ключ |
| `base_url_not_allowed` | 400 | `/api/providers` | `base_url` у встроенного провайдера |
| `base_url_required` | 400 | `/api/providers` | у нового своего провайдера нет `base_url` |
| `invalid_base_url` | 400 | `/api/providers` | `base_url` не URL |
| `provider_key_rejected` | 400 | `/api/providers` | провайдер отверг ключ при проверке |
| `provider_key_not_needed` | 400 | `/api/providers` | ollama, lmstudio работают без ключа |
| `provider_not_found` | 404 | `/api/providers`, `/api/models/sync` | нет такого провайдера |
| `invalid_token_name` | 400 | `/api/tokens` | недопустимое имя пароля |
| `token_name_taken` | 409 | `/api/tokens` | пароль с таким именем уже есть |
| `token_not_found` | 404 | `/api/tokens` | нет пароля с таким именем |
| `integrations_unavailable` | 503 | `/api/mcp`, `/api/local-models` | сервис интеграций не настроен или не отвечает |
| `integrations_timeout` | 504 | `/api/mcp`, `/api/local-models` | сервис не ответил вовремя |
| `integrations_error` | 502 | `/api/mcp`, `/api/local-models` | сервис ответил не в формате OpenAI или сломанным JSON |
| `mcp_server_not_found` | 404 | `/api/mcp`, `/internal/mcp` | нет такого сервера (или он скрыт) |
| `mcp_server_name_taken` | 409 | `/api/mcp/servers` | сервер с таким именем уже есть |
| `mcp_server_disabled` | 409 | `/api/mcp/servers/{name}/sync` | сервер выключен |
| `mcp_tool_not_found` | 404 | `/api/mcp/.../tools` | нет такого инструмента |
| `invalid_permission` | 400 | `/api/mcp/.../tools` | разрешение не `ask`, `allow` или `deny` |
| `local_model_not_found` | 404 | `/api/local-models`, `/internal/local-models/status` | нет такой локальной модели (в отчёте сервиса — её удалили во время загрузки) |
| `conversation_not_found` | 404 | `/api/conversations` | нет такого чата |
| `conversation_busy` | 409 | `/api/conversations/{id}/messages` | в чате уже идёт ход |
| `skill_not_found` | 404 | `/api/skills`, `/api/conversations` | нет такого навыка |
| `skill_name_taken` | 409 | `/api/skills` | навык с таким именем уже есть |
| `tool_call_not_found` | 404 | `/api/tool-calls` | нет такого вызова |
| `tool_call_not_pending` | 409 | `/api/tool-calls` | вызов не ждёт решения |
| `tool_limit_reached` | — | событие чата | 20 вызовов инструментов за ход, ход остановлен |
