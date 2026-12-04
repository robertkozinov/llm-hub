# API ядра LLM Hub

Контракты между ядром (`llmhub serve`), GUI, CLI и сервисом интеграций. Решения, из которых они следуют, — в `docs/adr/` (особенно ADR 2, 9, 10, 11, 12, 13).

Пометка **«блок 2»** у маршрута значит: описан, но ещё не реализован. Остальные маршруты работают в `main`, и описаны по коду.

## Содержание
1. [Общее](#1-общее)
2. [Шлюз `/v1`](#2-шлюз-v1)
3. [`/api` — реализовано](#3-api--реализовано)
4. [`/api` — MCP и локальные модели (блок 2)](#4-api--mcp-и-локальные-модели-блок-2)
5. [`/api` — чаты, навыки, агентный цикл (блок 2)](#5-api--чаты-навыки-агентный-цикл-блок-2)
6. [`/internal` — для сервиса интеграций (блок 2)](#6-internal--для-сервиса-интеграций-блок-2)
7. [Сервис интеграций :4100 (блок 2)](#7-сервис-интеграций-4100-блок-2)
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
| Пароль шлюза из `llmhub tokens add` | да | 403 `forbidden` | 403 `forbidden` (блок 2) |
| Нет или неверный | 401 `invalid_api_key` | 401 | 401 |

Запросы со служебным паролем пишутся в журнал с программой `llmhub`; с паролем шлюза — с его именем.

### Формат
- Тело и ответ — JSON, `Content-Type: application/json`.
- Тело `/api/*` и `/internal/*` — не больше 64 КБ (413 `request_too_large`); исключения указаны у маршрутов. Неизвестное поле в теле `/api/*` — ошибка 400 `invalid_json`: опечатка в имени поля не проходит молча.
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

Формат OpenAI Chat Completions (ADR 2). Сюда ходят сторонние программы и, в блоке 2, агентный цикл самого ядра. Подробности перевода в форматы провайдеров — ADR 3 и 12.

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

## 3. `/api` — реализовано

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

**Блок 2** добавит поле `"integrations": {"configured": true, "running": true}` — задана ли команда сервиса интеграций и отвечает ли он на `/health`.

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
- `tool_call`, `reasoning`, `attachment` — `null`, если справочник не знает.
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
  "prompt_tokens": 1200, "completion_tokens": 300, "cost_usd": 0.006,
  "first_token_ms": 420, "latency_ms": 3100
}]}
```
- `status` — HTTP-код ответа; 499 — клиент ушёл до ответа.
- `error_code` — `code` ошибки (или `type`, если кода нет); среди них `client_closed` — клиент ушёл посреди потока.
- `cost_usd` — `null`, если цена модели неизвестна.

Ошибка: 400 `invalid_parameter`.

### `GET /api/log/summary?by=model&since=7d`
Сводка, самые дорогие сверху. `by`: `model` (по умолчанию) | `provider` | `client`.
```json
{"by": "model", "data": [{
  "key": "openai/gpt-4o", "requests": 120, "errors": 3,
  "prompt_tokens": 150000, "completion_tokens": 40000,
  "cost_usd": 0.775, "unpriced_requests": 0, "avg_latency_ms": 2800
}]}
```
`cost_usd` — сумма известных стоимостей; `unpriced_requests` — запросы, у которых цены нет и которые в сумму не вошли.

Ошибка: 400 `invalid_parameter`.

---

## 4. `/api` — MCP и локальные модели (блок 2)

GUI ходит только в ядро; к сервису интеграций обращается ядро (ADR 13). Если сервису нужно что-то сделать, а он не запущен или не отвечает, — 503 `integrations_unavailable`; если он ответил ошибкой — 502 `integrations_error` с его текстом в `message`.

Ядро — источник правды о настройках MCP: серверы, команды, env, разрешения. Значения env (токены) лежат в Keychain, запись `mcp:<server>`, и через API не отдаются — только их имена.

### Каталог MCP

#### `GET /api/mcp/catalog?query=&recommended=&limit=`
Каталог из БД ядра (его присылает сервис интеграций).
- `query` — подстрока в `registry_name` или `description`, без учёта регистра.
- `recommended=true` — только рекомендованные.
- `limit` — 1…500, по умолчанию 100. Сначала рекомендованные, затем по имени.

```json
{"data": [{
  "registry_name": "io.github.modelcontextprotocol/server-filesystem", "version": "1.2.0",
  "description": "Read and write local files", "package_type": "npm",
  "env_keys": ["ALLOWED_DIRS"], "is_recommended": true, "fetched_at": "2026-12-04T08:00:00Z"
}]}
```
`package_type`: `npm` | `pypi` | `remote`. `env_keys` — какие переменные окружения ждёт сервер (из `run_config`).

#### `POST /api/mcp/catalog/refresh`
Тело `{}`. Ядро просит сервис скачать реестр заново; ответ 202 сразу. Готово, когда у записей поменялся `fetched_at`.

### Серверы MCP

Имя сервера — `^[a-z0-9][a-z0-9-]{0,31}$`: без `_`, чтобы имя инструмента для модели `<server>__<tool>` однозначно делилось обратно.

Объект сервера:
```json
{
  "name": "github", "catalog_entry": "io.github.github/github-mcp-server",
  "transport": "stdio", "command_or_url": "npx -y @github/mcp-server",
  "env_keys": ["GITHUB_TOKEN"], "enabled": true,
  "status": "running", "last_error": null, "tools": 12
}
```
- `catalog_entry` — `registry_name` из каталога или `null`, если добавлен вручную.
- `transport`: `stdio` | `http`. Для `stdio` `command_or_url` — командная строка, делится на аргументы по правилам shell, но без shell (без `|`, `$VAR`, `~`); для `http` — URL.
- `status`: `running` | `stopped` | `error`. При запуске `serve` все серверы — `stopped`; сервис поднимает сервер при первом вызове.
- `tools` — число доступных инструментов.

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
- Либо `catalog_entry`, либо `transport` + `command_or_url`. Из каталога команда берётся из `run_config` записи.
- `env` → Keychain (`mcp:<name>`), в БД не пишется.
- Ядро сохраняет сервер, затем просит сервис подключиться (до 60 с) и сохраняет его инструменты, все с разрешением `ask`.
- Ответ 201 — объект сервера. Сервер сохраняется, даже если подключиться не вышло: тогда `status: "error"` и причина в `last_error` (в том числе когда сервис интеграций не запущен).
- Имя скрытого сервера можно занять: строка оживает с новыми настройками, старые инструменты сопоставляются по имени.

Ошибки: 400 `invalid_mcp_server_name`, `invalid_value` (`param` — поле: нет ни `catalog_entry`, ни `transport`, неизвестный `transport`, пустая команда); 404 `mcp_catalog_entry_not_found`; 409 `mcp_server_name_taken`; 503 `secret_store_unavailable`.

#### `PATCH /api/mcp/servers/{name}`
```json
{"enabled": false, "env": {"GITHUB_TOKEN": "ghp_new…"}}
```
Оба поля необязательны. `env` заменяет весь набор (`{}` — очистить). `enabled: false` — ядро просит сервис остановить сервер, его инструменты не предлагаются модели; `true` — подключиться заново. Новый `env` у работающего сервера — переподключение. Ответ 200 — объект сервера.

Ошибки: 404 `mcp_server_not_found`; 400 `invalid_value`; 503 `secret_store_unavailable`, `integrations_unavailable`.

#### `DELETE /api/mcp/servers/{name}`
Останавливает сервер, удаляет его `env` из Keychain. Если на его инструменты ссылаются вызовы из чатов — сервер скрывается, иначе удаляется с инструментами. Ответ 204. Ошибка: 404 `mcp_server_not_found`.

Если сервис интеграций не отвечает, удаление всё равно проходит: сервис сам гасит серверы, о которых ядро больше не спрашивает.

#### `POST /api/mcp/servers/{name}/sync`
Тело `{}`. Переподключиться и обновить список инструментов. Ответ 200 — объект сервера. Ошибки: 404 `mcp_server_not_found`, 502 `integrations_error`, 503 `integrations_unavailable`.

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
`permission`: `ask` — спрашивать каждый раз; `allow` — вызывать без вопроса; `deny` — не предлагать модели.

При обновлении списка: у инструмента с тем же именем разрешение сохраняется, новый получает `ask`, пропавший становится недоступным (не удаляется: на него ссылается история).

#### `PATCH /api/mcp/servers/{name}/tools/{tool}`
```json
{"permission": "allow"}
```
Ответ 200 — объект инструмента. Ошибки: 404 `mcp_server_not_found`, `mcp_tool_not_found`; 400 `invalid_permission`.

### Локальные модели

Модели с Hugging Face, которые сервис интеграций скачивает в Ollama. Имя в Ollama — `hf.co/<hf_repo>:<quantization>` (без `quantization` — `hf.co/<hf_repo>`), так Ollama сама тянет модели с Hugging Face. Ядро знает имя заранее и сразу заводит модель `ollama/<имя>` в справочнике, недоступной до конца загрузки.

Объект:
```json
{
  "id": 7, "hf_repo": "bartowski/Llama-3.2-3B-Instruct-GGUF", "quantization": "Q4_K_M",
  "model": "ollama/hf.co/bartowski/Llama-3.2-3B-Instruct-GGUF:Q4_K_M",
  "status": "downloading", "progress": 0.42, "size_bytes": 2019373888, "error": null
}
```
- `status`: `downloading` | `ready` | `error`.
- `progress` — 0…1 или `null`, если сервис ещё не знает размер.
- `model` — id для `/v1/chat/completions` и чатов; пользоваться можно с `status: "ready"`.

#### `GET /api/local-models`
`{"data": [объект, …]}`, новые сверху. GUI опрашивает его, пока есть `downloading`.

#### `GET /api/local-models/search?query=`
Поиск на Hugging Face через сервис интеграций (до 10 с).
```json
{"data": [{"hf_repo": "bartowski/Llama-3.2-3B-Instruct-GGUF", "quantizations": ["Q4_K_M", "Q8_0"],
           "size_bytes": 2019373888, "downloads": 120000}]}
```
`size_bytes` — размер самой ходовой квантизации или `null`. Ошибки: 400 `invalid_parameter` (пустой `query`), 502 `integrations_error`, 503 `integrations_unavailable`.

#### `POST /api/local-models`
```json
{"hf_repo": "bartowski/Llama-3.2-3B-Instruct-GGUF", "quantization": "Q4_K_M"}
```
Ответ 202 — объект со `status: "downloading"`. Прогресс приходит от сервиса в `/internal/local-models/status`.
- Такая модель уже есть и не в `error` — 200 с ней же, повторной загрузки нет.
- Есть в `error` — загрузка начинается заново, 202.

Ошибки: 400 `invalid_value` (`param: "hf_repo"`); 503 `integrations_unavailable`.

#### `DELETE /api/local-models/{id}`
Ядро просит сервис удалить модель из Ollama, удаляет строку, модель `ollama/…` становится недоступной (не удаляется: на неё ссылаются журнал и чаты). Ответ 204. Ошибки: 404 `local_model_not_found`; 503 `integrations_unavailable`.

---

## 5. `/api` — чаты, навыки, агентный цикл (блок 2)

Чаты GUI и `llmhub chat` хранятся в БД ядра, текст в том числе (CLAUDE.md: в журнал текст не попадает, в историю чатов — да). Агентный цикл — только здесь; `/v1` остаётся чистым шлюзом, сторонние программы работают с инструментами сами.

### Чаты

Объект чата:
```json
{
  "id": 15, "title": "Разбор PR", "model": "anthropic/claude-sonnet-4-5", "skill_id": 3,
  "source": "gui", "created_at": "2026-12-04T09:00:00Z", "updated_at": "2026-12-04T09:20:00Z"
}
```
- `title` — `null`, пока не задан; GUI тогда показывает начало первого сообщения.
- `source`: `gui` | `cli`. Чаты `llmhub chat` видны в GUI.
- `updated_at` — время последнего сообщения.

#### `GET /api/conversations?limit=50&before=<updated_at>`
Чаты, недавние сверху (по `updated_at`). `limit` — 1…200, по умолчанию 50. `before` — для следующей страницы: `updated_at` последнего чата текущей. Ошибка: 400 `invalid_parameter`.

#### `POST /api/conversations`
```json
{"model": "anthropic/claude-sonnet-4-5", "skill_id": 3, "title": null, "source": "gui"}
```
`skill_id`, `title` необязательны; `source` — по умолчанию `gui`. Ответ 201 — объект чата.

Ошибки: 400 `invalid_model`, `invalid_value`; 404 `model_not_found` (модели нет в справочнике или она недоступна), `skill_not_found`.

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
     "message": {"role": "assistant", "content": null, "reasoning": "…", "reasoning_details": [ … ],
                 "tool_calls": [{"id": "call_1", "type": "function",
                                 "function": {"name": "github__create_issue", "arguments": "{\"title\":\"…\"}"}}]},
     "mcp_calls": [{"id": 55, "tool_call_id": "call_1", "server": "github", "tool": "create_issue",
                    "arguments": {"title": "…"}, "decision": "once", "status": "ok"}],
     "created_at": "…"},
    {"id": 103, "role": "tool",
     "message": {"role": "tool", "tool_call_id": "call_1", "content": "Issue #12 created"}, "created_at": "…"},
    {"id": 104, "role": "assistant", "message": {"role": "assistant", "content": "Готово: issue #12."},
     "created_at": "…"}
  ]
}
```
- `message` — сообщение OpenAI целиком, со всеми полями провайдера (`reasoning_details`, `provider_content`, подписи). `role` снаружи дублирует `message.role`.
- `mcp_calls` — только у сообщений ассистента с вызовами инструментов: журнал вызовов для GUI. `decision`: `once` | `always` | `deny` | `auto` (разрешение `allow`) | `null` (ещё не решено). `status` — как в событии `tool_result`, плюс `pending` (ждёт решения) и `running`.
- Навык в сообщениях не хранится: его текст подставляется системным сообщением при каждом запросе к модели.

Ошибка: 404 `conversation_not_found`.

#### `PATCH /api/conversations/{id}`
```json
{"title": "Новое имя", "model": "openai/gpt-4o", "skill_id": null}
```
Все поля необязательны; `skill_id: null` — убрать навык. Ответ 200 — объект чата. Ошибки: 404 `conversation_not_found`, `model_not_found`, `skill_not_found`; 400 `invalid_model`, `invalid_value`.

#### `DELETE /api/conversations/{id}`
Удаляет чат насовсем, с сообщениями и вызовами; у записей журнала `conversation_id` обнуляется. Ответ 204. Ошибки: 404 `conversation_not_found`; 409 `conversation_busy` (в чате идёт ход).

### Навыки

Навык — именованный системный промпт.
```json
{"id": 3, "name": "reviewer", "description": "Строгий ревьюер Go", "prompt": "You are…", "updated_at": "…"}
```

- `GET /api/skills` → `{"data": [навык, …]}`, по имени.
- `POST /api/skills` `{name, description?, prompt}` → 201, навык. `name` — 1…64 символа, `prompt` непустой.
- `PATCH /api/skills/{id}` `{name?, description?, prompt?}` → 200, навык.
- `DELETE /api/skills/{id}` → 204; у чатов с этим навыком `skill_id` становится `null`.

Ошибки: 400 `invalid_value`; 404 `skill_not_found`; 409 `skill_name_taken`.

### Сообщение и агентный цикл

#### `POST /api/conversations/{id}/messages`
```json
{"content": "Открой issue про падение тестов"}
```
`content` — строка или массив частей OpenAI (`[{"type": "text", …}, {"type": "image_url", …}]`). Тело — до 32 МБ, как у `/v1`.

Ядро сохраняет сообщение пользователя и запускает цикл:
1. Запрос к модели чата через тот же маршрутизатор, что `/v1` (в журнал — с `conversation_id`, программа `llmhub`). В запросе — системное сообщение навыка, вся история, инструменты включённых серверов с разрешением `ask` или `allow`. Если модель не умеет вызывать инструменты (`tool_call` в справочнике `false` или `null`), инструментов в запросе нет.
2. Ответ модели сохраняется. Если в нём вызовы инструментов — каждый идёт в сервис интеграций (`allow` — сразу, `ask` — после решения пользователя), результат сохраняется сообщением `role: "tool"`, и цикл возвращается к шагу 1.
3. Ход кончается, когда модель отвечает без вызовов, на ошибке или на лимите: **20 вызовов инструментов на одно сообщение пользователя**.

Имя инструмента для модели — `<server>__<tool>`; символы вне `[A-Za-z0-9_-]` заменяются на `_`, имя обрезается до 64 символов (ограничение OpenAI). Соответствие обратно ядро держит у себя; в событиях и в `mcp_calls` — настоящие `server` и `tool`.

Ошибки до начала потока — обычный JSON со статусом: 404 `conversation_not_found`, `model_not_found`; 409 `conversation_busy` (в этом чате уже идёт ход); 400 `invalid_json`, `invalid_value`; 413 `request_too_large`; `provider_key_missing` и т. п. — как у `/v1`.

Дальше ответ 200, `Content-Type: text/event-stream`. Каждое событие — одна строка `data: <JSON>` с полем `type`. Пока ничего не происходит (модель думает, ждём решения), каждые 15 с идёт комментарий `: keep-alive`. Строки `[DONE]` нет — конец хода обозначает событие `done`.

Типы событий:

| `type` | Поля | Когда |
|---|---|---|
| `message.start` | `message_id` | начинается ответ модели (их в ходе может быть несколько) |
| `delta` | `content?`, `reasoning?` | кусок текста или размышлений |
| `message.end` | `message_id`, `finish_reason`, `usage` | ответ модели сохранён |
| `tool_call` | `id`, `tool_call_id`, `server`, `tool`, `arguments` | модель вызвала инструмент |
| `approval_required` | `id`, `tool_call_id`, `server`, `tool`, `arguments` | нужен ответ пользователя |
| `tool_result` | `id`, `tool_call_id`, `status`, `content` | инструмент ответил (или нет) |
| `error` | `error` | ход прерван ошибкой |
| `done` | — | ход закончен, поток закрывается |

- `id` — номер вызова в ядре: его передают в `POST /api/tool-calls/{id}/decision`. `tool_call_id` — id вызова от модели (`call_…`), связывает с `message.tool_calls`.
- `arguments` — разобранный JSON-объект; если модель прислала невалидный JSON — строка как есть, а вызов получает `tool_result` со `status: "error"`.
- `finish_reason`: `stop` | `length` | `tool_calls` | `content_filter`. `usage` — в формате OpenAI или `null`.
- `status` в `tool_result`: `ok` | `error` (сервер ответил ошибкой или `is_error`) | `denied` (запрет, `deny`, нет ответа за 5 минут) | `timeout` (сервис не ответил за 2 минуты).
- `content` в `tool_result` — массив content из MCP как есть (`[{"type": "text", "text": "…"}]`) или `[]`. Модели уходит текст: текстовые части через перевод строки, остальные — JSON.
- `error` — `{message, type, code}` как в разделе 1. После `error` всегда идёт `done`.

Пример хода с вызовом, который ждёт разрешения:
```
data: {"type":"message.start","message_id":102}
data: {"type":"delta","reasoning":"Нужно создать issue…"}
data: {"type":"message.end","message_id":102,"finish_reason":"tool_calls","usage":{"prompt_tokens":900,"completion_tokens":60,"total_tokens":960}}
data: {"type":"tool_call","id":55,"tool_call_id":"call_1","server":"github","tool":"create_issue","arguments":{"title":"Tests fail"}}
data: {"type":"approval_required","id":55,"tool_call_id":"call_1","server":"github","tool":"create_issue","arguments":{"title":"Tests fail"}}
: keep-alive
data: {"type":"tool_result","id":55,"tool_call_id":"call_1","status":"ok","content":[{"type":"text","text":"Issue #12 created"}]}
data: {"type":"message.start","message_id":104}
data: {"type":"delta","content":"Готово: "}
data: {"type":"delta","content":"issue #12."}
data: {"type":"message.end","message_id":104,"finish_reason":"stop","usage":{"prompt_tokens":1000,"completion_tokens":8,"total_tokens":1008}}
data: {"type":"done"}
```

Пример ошибки посреди хода:
```
data: {"type":"error","error":{"message":"20 tool calls in one turn: stopped","type":"invalid_request_error","code":"tool_limit_reached"}}
data: {"type":"done"}
```

Коды в событии `error`: `tool_limit_reached`, ошибки провайдера (`provider_*`, `rate_limit_exceeded`, …), `gateway_shutting_down`, `internal_error`.

**Клиент закрыл поток** — ход останавливается: запрос к модели отменяется, вызов, который ждёт решения, получает отказ. Уже сохранённое остаётся; ответ модели, оборванный на середине, сохраняется только своим текстом, без недописанных вызовов инструментов, — иначе история сломается на следующем запросе.

#### `POST /api/tool-calls/{id}/decision`
```json
{"decision": "once"}
```
`decision`: `once` — разрешить этот вызов; `always` — разрешить и поставить инструменту `allow`; `deny` — отказать. Ответ 204, цикл продолжается в открытом потоке.

Ждёт до 5 минут с события `approval_required`; потом вызов получает отказ сам.

Ошибки: 404 `tool_call_not_found`; 409 `tool_call_not_pending` (уже решён или не ждёт решения); 400 `invalid_value` (`param: "decision"`).

---

## 6. `/internal` — для сервиса интеграций (блок 2)

Сервис интеграций не открывает SQLite (ADR 9) и не хранит настроек: всё, что он узнал сам, пишет сюда. Только служебный пароль. Тело — до 32 МБ (каталог MCP большой). Ответ на успех — 204 без тела.

#### `PUT /internal/mcp/catalog`
Заменяет каталог целиком.
```json
{"entries": [{
  "registry_name": "io.github.github/github-mcp-server", "version": "0.5.0",
  "description": "GitHub API", "package_type": "npm", "is_recommended": true,
  "run_config": {"transport": "stdio", "command_or_url": "npx -y @github/mcp-server", "env_keys": ["GITHUB_TOKEN"]}
}]}
```
`run_config` готовит сервис: ядро берёт из него `transport` и `command_or_url` для нового сервера, не разбираясь в npm и pypi. Записи, на которые ссылаются серверы, ядро не удаляет, даже если их нет в новом каталоге.

#### `PUT /internal/mcp/servers/{name}/tools`
Список инструментов сервера изменился сам (MCP-уведомление `tools/list_changed`). При подключении этот вызов не нужен: список приходит в ответе на `connect`.
```json
{"tools": [{"name": "create_issue", "description": "Create a GitHub issue", "input_schema": {"type": "object"}}]}
```
Разрешения ядро сохраняет по имени (раздел 4). Ошибка: 404 `mcp_server_not_found`.

#### `PATCH /internal/mcp/servers/{name}`
Сервер запустился, остановился или упал.
```json
{"status": "error", "last_error": "npx: command not found"}
```
`status`: `running` | `stopped` | `error`; `last_error` — только с `error`, без секретов. Ошибки: 404 `mcp_server_not_found`; 400 `invalid_value`.

#### `POST /internal/local-models/status`
Прогресс загрузки. Слать не чаще раза в секунду и обязательно — последний статус (`ready` или `error`).
```json
{"hf_repo": "bartowski/Llama-3.2-3B-Instruct-GGUF", "quantization": "Q4_K_M",
 "ollama_name": "hf.co/bartowski/Llama-3.2-3B-Instruct-GGUF:Q4_K_M",
 "status": "downloading", "progress": 0.42, "size_bytes": 2019373888, "error": null}
```
- Upsert по `(hf_repo, quantization)`; `ollama_name` должен совпадать с правилом из раздела 4.
- На `ready` ядро делает модель `ollama/<ollama_name>` доступной и спрашивает у Ollama её свойства (контекст, инструменты).

Ошибка: 400 `invalid_value`.

---

## 7. Сервис интеграций :4100 (блок 2)

Пишет Артём; вызывает ядро. Python-сервис, слушает только `127.0.0.1:4100`.

### Запуск
- Ядро запускает сервис дочерним процессом при `llmhub serve`, командой из настройки `integrations.command`; не задана — не запускает, и маршруты из разделов 4 и 7 отвечают 503 `integrations_unavailable`.
- В окружение сервиса ядро передаёт `LLMHUB_DATA_DIR` — папку данных, где лежит `serve.json`.
- Готовность ядро проверяет через `GET /health`. Упал — перезапуск с паузой 1, 2, 4… до 30 с. При остановке `serve` сервис получает SIGTERM и через 5 с SIGKILL; вместе с ним должны остановиться и его MCP-серверы.

### Авторизация
В обе стороны — служебный пароль из `serve.json`, `Authorization: Bearer <token>`. Сервис проверяет его на каждом запросе к себе (кроме `/health`), а на 401 от ядра перечитывает `serve.json`. Неверный пароль — 401 `invalid_api_key`.

### Формат
JSON; ошибки — в формате OpenAI из раздела 1. Текст `message` ядро передаёт GUI в `integrations_error`, поэтому в нём не должно быть значений env.

### Таймауты на стороне ядра
| Вызов | Таймаут |
|---|---|
| `/health`, `/mcp/servers/{name}/stop`, `/local/models/*`, `/mcp/catalog/refresh` | 10 с |
| `/local/search` | 10 с |
| `/mcp/servers/{name}/connect` | 60 с (первый `npx` скачивает пакет) |
| `/mcp/tools/call` | 2 мин |

Длинные работы (реестр MCP, загрузка модели) сервис отвечает сразу 202 и доделывает сам, сообщая результат в `/internal/*`.

### Маршруты

#### `GET /health`
200 `{"status": "ok"}`. Без авторизации.

#### `POST /mcp/catalog/refresh`
Тело `{}`. 202 сразу; сервис скачивает реестр MCP и шлёт `PUT /internal/mcp/catalog`.

#### `POST /mcp/servers/{name}/connect`
Запустить (или перезапустить) сервер и получить его инструменты.
```json
{"transport": "stdio", "command_or_url": "npx -y @github/mcp-server", "env": {"GITHUB_TOKEN": "ghp_…"}}
```
Ответ 200:
```json
{"tools": [{"name": "create_issue", "description": "Create a GitHub issue", "input_schema": {"type": "object"}}]}
```
Не вышло — ошибка (например, 502 с текстом причины). Статус `running`/`error` ядро ставит само по ответу; `PATCH /internal/mcp/servers/{name}` — для того, что случилось потом.

#### `POST /mcp/servers/{name}/stop`
Тело `{}`. 204; сервера нет — тоже 204.

#### `POST /mcp/tools/call`
Вызов инструмента. Ядро передаёт всё нужное для запуска: если сервер не запущен, сервис запускает его сам.
```json
{"server": "github", "tool": "create_issue", "arguments": {"title": "Tests fail"},
 "transport": "stdio", "command_or_url": "npx -y @github/mcp-server", "env": {"GITHUB_TOKEN": "ghp_…"}}
```
Ответ 200 — результат MCP как есть:
```json
{"content": [{"type": "text", "text": "Issue #12 created"}], "is_error": false}
```
Ошибка инструмента — это 200 с `is_error: true`. Ошибка ответа (4xx/5xx) — только если вызов не состоялся: сервер не запустился, нет такого инструмента.

#### `GET /local/search?query=`
Поиск GGUF-моделей на Hugging Face.
```json
{"data": [{"hf_repo": "bartowski/Llama-3.2-3B-Instruct-GGUF", "quantizations": ["Q4_K_M", "Q8_0"],
           "size_bytes": 2019373888, "downloads": 120000}]}
```

#### `POST /local/models/pull`
```json
{"hf_repo": "bartowski/Llama-3.2-3B-Instruct-GGUF", "quantization": "Q4_K_M",
 "ollama_name": "hf.co/bartowski/Llama-3.2-3B-Instruct-GGUF:Q4_K_M"}
```
202 сразу; прогресс и итог — в `POST /internal/local-models/status`.

#### `DELETE /local/models/{ollama_name}`
Удалить модель из Ollama; `ollama_name` в пути закодирован (`/` → `%2F`). 204; модели нет — тоже 204.

---

## 8. Коды ошибок

GUI держит словарь по этим кодам (ADR 10). Новый код в ядре — новая строка здесь и в словаре.

### Реализованы

| Код | HTTP | Где | Смысл |
|---|---|---|---|
| `invalid_api_key` | 401 | везде | нет пароля или он неверный |
| `forbidden` | 403 | `/api`, `/internal` | пароль шлюза вместо служебного |
| `unknown_url` | 404 | везде | нет такого пути или метода |
| `method_not_allowed` | 405 | `/v1` | неверный метод |
| `invalid_json` | 400 | везде | тело не JSON или в нём неизвестное поле (`/api`) |
| `request_too_large` | 413 | везде | тело больше предела |
| `invalid_parameter` | 400 | `/api/log*` | неверный параметр запроса (`since`, `limit`, `before`, `by`) |
| `internal_error` | 500 | везде | сбой ядра, подробности в логе `serve` |
| `invalid_model` | 400 | `/v1` | `model` не в форме `<провайдер>/<модель>` |
| `model_not_found` | 404 | `/v1` | нет провайдера с таким кодом или в `model` нет `/` |
| `provider_key_missing` | 424 | `/v1` | у провайдера нет ключа |
| `secret_store_unavailable` | 503 | `/v1`, `/api` | Keychain не отдал или не принял ключ |
| `unsupported_parameter` | 400 | `/v1` | провайдер не умеет параметр, в `param` — его имя |
| `invalid_tool_arguments` | 400 | `/v1` | `tool_calls[].function.arguments` в истории — не JSON (Anthropic, Gemini) |
| `invalid_value` | 400 | `/v1` | неверное значение поля, в `param` — его имя |
| `provider_auth_failed` | 502 | `/v1` | провайдер отверг ключ (его 401/403) |
| `provider_timeout` | 504 | `/v1`, `/api` | провайдер не ответил вовремя |
| `provider_unavailable` | 502 | `/v1`, `/api` | не удалось соединиться с провайдером |
| `provider_error` | 502 | `/v1` | 5xx провайдера или ошибка в его потоке |
| `rate_limit_exceeded` | 429 | `/v1` | лимит провайдера (если он не дал свой код); `Retry-After` |
| *код провайдера* | 4xx | `/v1` | прочие 4xx провайдера идут с его `code` как есть |
| `gateway_shutting_down` | 503 | `/v1` | `serve` останавливается; в потоке — событие |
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

### Блок 2

| Код | HTTP | Где | Смысл |
|---|---|---|---|
| `integrations_unavailable` | 503 | MCP, локальные модели | сервис интеграций не настроен или не отвечает |
| `integrations_error` | 502 | MCP, локальные модели | сервис ответил ошибкой; его текст в `message` |
| `invalid_mcp_server_name` | 400 | `/api/mcp/servers` | имя сервера не по правилу `^[a-z0-9][a-z0-9-]{0,31}$` |
| `mcp_catalog_entry_not_found` | 404 | `/api/mcp/servers` | нет такой записи каталога |
| `mcp_server_not_found` | 404 | `/api/mcp`, `/internal/mcp` | нет такого сервера |
| `mcp_tool_not_found` | 404 | `/api/mcp/.../tools` | нет такого инструмента |
| `mcp_server_name_taken` | 409 | `/api/mcp/servers` | сервер с таким именем уже есть |
| `invalid_permission` | 400 | `/api/mcp/.../tools` | разрешение не `ask`, `allow` или `deny` |
| `local_model_not_found` | 404 | `/api/local-models` | нет такой локальной модели |
| `conversation_not_found` | 404 | `/api/conversations` | нет такого чата |
| `conversation_busy` | 409 | `/api/conversations` | в чате уже идёт ход |
| `skill_not_found` | 404 | `/api/skills`, `/api/conversations` | нет такого навыка |
| `skill_name_taken` | 409 | `/api/skills` | навык с таким именем уже есть |
| `tool_call_not_found` | 404 | `/api/tool-calls` | нет такого вызова |
| `tool_call_not_pending` | 409 | `/api/tool-calls` | вызов не ждёт решения |
| `tool_limit_reached` | — | поток чата | 20 вызовов инструментов за ход, ход остановлен |

Коды `invalid_value`, `invalid_parameter`, `model_not_found`, `invalid_model` из первой таблицы используются и в новых маршрутах.
