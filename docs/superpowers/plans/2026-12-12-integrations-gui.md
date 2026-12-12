# Сервис интеграций и GUI — план реализации

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** сервис интеграций `integrations/` по контракту `docs/api.md` (разд. 6–7) и GUI `gui/` (Wails v3 + React), визуально совпадающий с макетами отчёта, без правок `core/`.

**Architecture:** работа «от контракта». Этап 0 строит каркас обеих частей: весь HTTP-слой сервиса, типы и заглушки сервисов, поддельное ядро; оболочку GUI, клиент API, тему, мок-сервер. Этап 1 — семь независимых задач (I1–I3, G1–G4), каждая в своём worktree и своей папке, наполняет заглушки. Этап 2 — слияние, сквозная проверка с настоящим `llmhub serve`, README.

**Tech Stack:** Python 3.13, uv, FastAPI 0.168, httpx, `mcp` 2.3, `huggingface_hub`, pytest, ruff, mypy strict · Go 1.22+, Wails v3.1.0 · TypeScript strict, React 19, Vite, TanStack Query, react-markdown + shiki, Vitest + Testing Library + MSW, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-12-integrations-gui-design.md`. Контракты — `docs/api.md`, решения — `docs/adr/`. Макеты — `study-materials/02-interim-report/media/fig05…fig16-*.png` (папка не в git, лежит только в основном checkout `/Users/avboyvan/PycharmProjects/llm-hub/study-materials/`; агентам в worktree — читать по этому абсолютному пути).

## Global Constraints

- `core/` не меняется. `docs/api.md` не меняется. Если код ядра расходится с `api.md`, прав код ядра (Роберт о расхождениях знает).
- Всё слушает только `127.0.0.1`. Сервис — порт 4100; веб-режим GUI — порт 4001.
- Ни значения env MCP-серверов, ни ключи провайдеров, ни `LLMHUB_TOKEN` не попадают в логи, `message` ошибок, `last_error`, ответы.
- Ошибки сервиса — формат OpenAI `{"error":{"message","type","code","param"?}}`; `message` по-английски.
- Тексты GUI — по-русски, как на макетах; ошибки — по `code` из словаря (ru, en), неизвестный код — показать `message` (ADR 10).
- Перед первым кодом каждый исполнитель читает целиком `~/.claude/docs/testing/avito-unit-tests.md` и `~/.claude/docs/testing/pt-python-testing.md` и `CLAUDE.md` своей части.
- Тест до кода: сначала увидеть падение. Тесты — наблюдаемое поведение через публичный вход (HTTP сервиса, рендер компонента, HTTP Go-прокси); подменяются только внешние границы (ядро, HF, Registry, Ollama, загрузки, ОС). Подмена через DI, без monkeypatch и без изменяемых модульных глобальных. Параметризация — `pytest.mark.parametrize` / `it.each` / табличные тесты Go.
- Комментарии в коде — по-английски и только «почему». Код, повторённый три раза, — выносить.
- Один коммит на задачу, сообщение короткое, по-английски, без трейлеров. Push/PR не делать.
- Каждая задача этапа 1 правит только свои файлы (список в задаче). Нужна правка общего файла — не делать, записать в отчёт задачи.

## Review Focus

1. Секрет из `env` в тексте ошибки: MCP-сервер падает при старте и печатает свой env в stderr — ни ответ `connect`, ни `PATCH …/servers` с `last_error` не содержат значения (тест в I2).
2. MCP-сервер завис на `initialize` — `connect` отвечает ошибкой раньше 2-минутного таймаута ядра (свой таймаут из настроек, в тесте — 1 с) и убивает процесс (тест в I2).
3. Пользователь удаляет модель во время загрузки — pull отменяется, процесс не шлёт больше статусов, 404 ядра на последний статус не роняет сервис (тест в I3).
4. `serve` перезапущен, пока GUI открыт, — первый запрос получает 401, прокси перечитывает `serve.json` и повторяет один раз; пользователь ошибки не видит (тест в задаче 0B).
5. Поток чата обрывается посреди хода или приходит `event: error` — лента показывает ошибку по словарю, ввод снова доступен, частично полученный текст не теряется (тест в G1).

---

## Этап 0 — каркас (до распараллеливания; 0A и 0B независимы — два агента параллельно)

### Task 0A: каркас сервиса интеграций

**Files:**
- Create: `integrations/pyproject.toml` (пакет `llmhub-integrations`, скрипт `llmhub-integrations = "llmhub_integrations.main:main"`, ruff, mypy strict, pytest `asyncio_mode = "auto"`), `integrations/CLAUDE.md` (правила кода — перенос `core/CLAUDE.md` на Python + «Global Constraints» выше), `integrations/README.md`
- Create: `integrations/src/llmhub_integrations/{main.py, settings.py, app.py, errors.py, auth.py, models.py, core_client.py}`
- Create: `integrations/src/llmhub_integrations/{mcp_catalog,mcp_servers,local_models,runtimes}/__init__.py` и в каждой `service.py` с классом-заглушкой (методы `raise NotImplementedError`) и `router.py` (готовый HTTP-слой)
- Create: `integrations/tests/{conftest.py, fakes/fake_core.py, fakes/echo_mcp_server.py, test_app.py}`
- Create: `.github/workflows/integrations.yml`

**Interfaces (Produces — этим пользуются I1–I3, менять нельзя без записи в отчёт):**
- `settings.py`: `@dataclass(frozen=True) class Settings: core_url: str; core_token: str; data_dir: Path; host: str = "127.0.0.1"; port: int = 4100; registry_url: str = "https://registry.modelcontextprotocol.io"; hf_endpoint: str = "https://huggingface.co"; ollama_url: str = "http://127.0.0.1:11434"; connect_timeout_s: float = 110; catalog_refresh_interval_s: float = 86400; status_min_interval_s: float = 1.0` и `Settings.from_env(env: Mapping[str, str]) -> Settings` (`LLMHUB_URL`, `LLMHUB_TOKEN` обязательны; `data_dir` = `~/Library/Application Support/LLM Hub/integrations`, на Linux `~/.config/llmhub/integrations`).
- `models.py` (pydantic v2, `extra="forbid"` на входе): `ServerConfig(transport: Literal["stdio","http"], command_or_url: str, env: dict[str,str])`, `ToolInfo(name: str, description: str = "", input_schema: dict | None)`, `ToolCallRequest(ServerConfig + server: str, tool: str, arguments: dict)`, `ToolCallResult(content: list[dict], is_error: bool)`, `CatalogEntry(registry_name, version, description, package_type: Literal["npm","pypi","remote",""], is_recommended: bool, run_config: dict)`, `SearchHit(hf_repo: str, quantizations: list[str], size_bytes: int | None, downloads: int | None)`, `PullRequest(hf_repo: str, quantization: str, ollama_name: str)`, `ModelStatus(hf_repo, quantization: str | None, ollama_name, status: Literal["downloading","ready","error"], progress: float | None, size_bytes: int | None, error: str | None)`.
- `errors.py`: `class ApiError(Exception): status: int; message: str; code: str; type: str; param: str | None`; обработчики: `ApiError` → его статус; ошибки валидации тела → 400 `invalid_json` (неизвестное поле/не JSON) или `invalid_parameter` с `param`; прочие → 500 `internal_error` (подробности только в лог, без тела запроса).
- `auth.py`: зависимость FastAPI `require_token`; нет/неверный Bearer → 401 `invalid_api_key` (сравнение `hmac.compare_digest`).
- `core_client.py`: `class CoreClient: __init__(self, http: httpx.AsyncClient, base_url: str, token: str)`; `async put_catalog(entries: list[CatalogEntry]) -> None`; `async put_tools(server: str, tools: list[ToolInfo]) -> None`; `async patch_server(server: str, status: Literal["running","stopped","error"], last_error: str | None) -> None`; `async post_model_status(s: ModelStatus) -> bool` (False на 404 `local_model_not_found`, иначе ошибка — исключение `CoreError`).
- Сервисы (заглушки, наполняют I1–I3):
  - `mcp_catalog/service.py`: `class CatalogService: async start() -> None` (загрузка при старте + раз в `catalog_refresh_interval_s`); `def request_refresh() -> None` (не ждёт, повторный вызов во время загрузки не запускает вторую); `async aclose() -> None`.
  - `mcp_servers/service.py`: `class McpManager: async connect(name: str, cfg: ServerConfig) -> list[ToolInfo]`; `async stop(name: str) -> None`; `async call(req: ToolCallRequest) -> ToolCallResult`; `async aclose() -> None`. Ошибки — `ApiError` (`mcp_server_start_failed` 502, `mcp_connect_timeout` 504, `mcp_tool_not_found` 404).
  - `local_models/service.py`: `class LocalModels: async search(query: str) -> list[SearchHit]`; `def start_pull(req: PullRequest) -> None`; `async delete(ollama_name: str) -> None` (нет модели → `ApiError(404, code="local_model_not_found")`); `async aclose() -> None`.
  - `runtimes/service.py`: `class Runtimes: async ensure_ollama() -> str` (URL сервера); `async ensure_node() -> Path` (каталог с `npx`); `def uvx_path() -> Path`; `async aclose() -> None`.
- `app.py`: `@dataclass class Deps: settings: Settings; core: CoreClient; catalog: CatalogService; mcp: McpManager; local_models: LocalModels; runtimes: Runtimes`; `create_app(deps: Deps) -> FastAPI` — все маршруты разд. 7 `api.md`, `GET /health` → `{"status":"ok"}`, lifespan: `catalog.start()`, на выходе `aclose()` у всех; `build_deps(settings: Settings) -> Deps` — сборка реальных зависимостей (один `httpx.AsyncClient` на всё).
- `main.py`: `main() -> None` — `Settings.from_env(os.environ)`, `uvicorn.run(create_app(build_deps(s)), host=s.host, port=s.port)`, SIGTERM → корректная остановка (uvicorn делает lifespan shutdown).
- Тестовые фейки:
  - `tests/fakes/fake_core.py`: `class FakeCore` — FastAPI-приложение с маршрутами `/internal/*` из разд. 6, проверяет Bearer, пишет вызовы в `self.calls: list[tuple[str, str, dict]]`, умеет ответить 404 на `post_model_status` по флагу `self.deleted_models: set[str]`. Подключается к `CoreClient` через `httpx.ASGITransport`.
  - `tests/fakes/echo_mcp_server.py`: настоящий stdio MCP-сервер на `mcp` SDK; инструменты `echo(text)` → текст, `fail()` → `is_error: true`, `add_tool()` → добавляет инструмент `extra` и шлёт `tools/list_changed`; режимы по аргументу командной строки: `--hang-on-init`, `--crash-with-env` (печатает весь env в stderr и выходит с кодом 1).
  - `tests/conftest.py`: фикстуры `settings(tmp_path)`, `fake_core`, `core_client`, `http_transport_factory` (для MockTransport HF/Registry/Ollama), `app_client(deps)` (httpx.AsyncClient поверх ASGI с Bearer).

- [ ] **Step 1:** написать `tests/test_app.py`: `test_health_ok`; `test_requires_token` (`parametrize` по маршрутам разд. 7: без заголовка и с неверным → 401, `error.code == "invalid_api_key"`); `test_unknown_field_is_invalid_json` (`POST /local/models/pull` с лишним полем → 400 `invalid_json`); `test_internal_error_hides_details` (заглушка сервиса бросает `RuntimeError("secret")` → 500 `internal_error`, `"secret"` нет в теле); `test_routes_call_services` — параметризованно по маршрутам: тело/путь доходят до метода сервиса (сервисы — тестовые реализации протоколов в conftest), статус ответа как в разд. 7 (202 для refresh/pull, 204 stop/delete, 200 остальные), `DELETE /local/models/hf.co%2Forg%2Frepo:Q4` передаёт `hf.co/org/repo:Q4`.
- [ ] **Step 2:** `uv run pytest` — падает (нет модулей).
- [ ] **Step 3:** реализовать файлы из списка по интерфейсам выше.
- [ ] **Step 4:** `uv run ruff format --check && uv run ruff check && uv run mypy && uv run pytest` — всё зелёное.
- [ ] **Step 5:** `test_core_client.py`: каждый метод `CoreClient` против `FakeCore` (тело, Bearer), `post_model_status` → `False` на 404; запустить, зелёное.
- [ ] **Step 6:** CI `integrations.yml` по образцу `core.yml` (пути `integrations/**` и сам файл; `astral-sh/setup-uv`; macOS + Ubuntu; шаги из Step 4).
- [ ] **Step 7:** коммит `feat(integrations): service skeleton, HTTP layer, core client, test fakes`.

### Task 0B: каркас GUI

**Files:**
- Create: `gui/go.mod` (модуль `github.com/robertkozinov/llm-hub/gui`, Wails `v3.1.0`), `gui/main.go`, `gui/CLAUDE.md`, `gui/README.md`
- Create: `gui/internal/coreconn/{runfile.go, runfile_test.go, launcher.go, launcher_test.go}`, `gui/internal/proxy/{proxy.go, proxy_test.go}`, `gui/internal/appapi/{appapi.go, appapi_test.go}`, `gui/internal/webserver/webserver.go`
- Create: `gui/frontend/{package.json, tsconfig.json, vite.config.ts, index.html, eslint.config.js, .prettierrc}`
- Create: `gui/frontend/src/{main.tsx, app/App.tsx, app/routes.tsx, app/Shell.tsx, app/Sidebar.tsx, app/Toolbar.tsx, app/StatusBar.tsx}`
- Create: `gui/frontend/src/theme/{tokens.css, global.css}` — палитра таблицы 5 отчёта, обе темы (`[data-theme]` + `prefers-color-scheme`), шрифты `-apple-system`/`ui-monospace, "SF Mono"`, размеры и отступы — сняты с макетов
- Create: `gui/frontend/src/ui/{Button, Toggle, Segmented, SearchField, Sheet, List, Row, Badge, ProgressRing, Icon}.tsx` — общие элементы, видимые на нескольких макетах
- Create: `gui/frontend/src/api/{client.ts, types.ts, sse.ts, queryClient.ts, app.ts}`, `gui/frontend/src/i18n/{errors.ru.ts, errors.en.ts, index.ts}`
- Create: `gui/frontend/src/screens/{chat,providers,models,mcp,skills,log}/index.tsx` (заглушки «экран в разработке») и `gui/frontend/src/screens/chat/RecentChats.tsx` (заглушка)
- Create: `gui/frontend/src/mocks/{browser.ts, server.ts, handlers/index.ts, handlers/{chat,providers,models,mcp,skills,log,app}.ts, data.ts}`
- Create: `gui/frontend/e2e/{playwright.config.ts, shell.spec.ts}`, `.github/workflows/gui.yml`

**Interfaces (Produces):**
- Go: `coreconn.ReadRunfile(dataDir string) (Runfile, error)`, `type Runfile struct{ PID, Port int; Token string }`, `coreconn.DefaultDataDir() string`; `coreconn.Launcher{Bin string; DataDir string}` с `Start(ctx) error` (запуск `llmhub serve` в своей сессии, ждать появления `serve.json` и ответа порта), `Stop() error` (SIGTERM по `pid`), `Running() bool`; `coreconn.FindLLMHub(exeDir string, lookPath func(string) (string, error)) (string, error)`.
- Go: `proxy.New(runfile func() (coreconn.Runfile, error)) http.Handler` — проксирует только `/api/*` на `127.0.0.1:<port>` с `Authorization: Bearer <token>`, на 401 перечитывает runfile и повторяет один раз (тело буферизуется до 32 МБ), потоки SSE не буферизует (`FlushInterval: -1`); `serve` не запущен → 503 `{"error":{"code":"core_not_running",…}}`.
- Go: `appapi.Handler(deps appapi.Deps) http.Handler` под `/app/*`: `GET /app/info` → `{"mode":"desktop"|"web","memory_bytes":int,"gateway":{"running":bool,"port":int|null},"llmhub_found":bool}`; `POST /app/gateway/start`, `POST /app/gateway/stop` → 204; в веб-режиме start/stop → 403. `Deps{Mode string; Launcher; MemoryBytes func() uint64}`.
- Go: `webserver.Run(ctx, addr string, assets fs.FS, h http.Handler)` — `127.0.0.1:4001`: статика + `proxy` + `appapi`.
- `main.go`: Wails v3 приложение; обработчик ассетов: `/api/*` → proxy, `/app/*` → appapi, остальное — собранный `frontend/dist`; флаг `--web` — без окна, `webserver.Run`. Окно 960×606 pt (пропорции макетов), прозрачный заголовок macOS. Иконка в строке меню — задача G2 (оставить точку подключения `tray.Setup(app, deps)` — пустая функция в `internal/tray/tray.go`).
- TS `api/client.ts`: `class ApiError extends Error { status: number; code?: string; param?: string }`; `api<T>(path: string, init?: RequestInit & { json?: unknown }): Promise<T>` — относительные пути (тот же origin), разбор ошибок OpenAI; `apiList<T>(path): Promise<T[]>` (снимает `data`).
- TS `api/types.ts`: типы всех объектов `api.md` разд. 3–5 и 8 (`Provider`, `Model`, `LogEntry`, `LogSummary`, `Setting`, `CatalogEntry`, `McpServer`, `McpTool`, `LocalModel`, `SearchHit`, `Conversation`, `ConversationDetail`, `StoredMessage`, `McpCall`, `Skill`, `ChatEvent` — дискриминированное объединение по `type` из разд. 5, `ErrorCode` — объединение строк разд. 8 + `core_not_running`).
- TS `api/sse.ts`: `streamEvents(path: string, body: unknown, signal: AbortSignal): AsyncGenerator<ChatEvent>` — POST, разбор `data:` построчно, ошибка до потока → `ApiError`.
- TS `api/app.ts`: `useAppInfo()`, `startGateway()`, `stopGateway()`.
- TS `i18n/index.ts`: `errorText(e: unknown, lang?: "ru"|"en"): string` — по `code` из словаря, иначе `message`; словари покрывают каждый `ErrorCode` (проверяется типом: `Record<ErrorCode, string>`).
- TS `app/Toolbar.tsx`: `<ToolbarSlot>` в оболочке и `<ScreenToolbar title={…} actions={…}/>` — экран сам кладёт заголовок и элементы панели (портал). `app/StatusBar.tsx` — так же для строки состояния чата.
- TS `app/routes.tsx`: `/chat/new`, `/chat/:id`, `/providers`, `/models`, `/mcp`, `/skills`, `/log`; `Sidebar` — пункты меню как на рис. 6, «Недавние» = `<RecentChats/>` из `screens/chat`.
- Моки: `mocks/data.ts` — данные, повторяющие то, что видно на макетах (чаты «REST и gRPC», «Архитектура курсов…», «Рефакторинг на Go», «Перевод README», модели Qwen и т. д.); `handlers/<area>.ts` экспортирует `handlers: HttpHandler[]` — каждый файл принадлежит своей задаче этапа 1. `npm run dev:mock` — Vite + MSW в браузере.

- [ ] **Step 1:** Go-тесты (табличные): `TestReadRunfile` (нет файла → `ErrNotRunning`; битый JSON → ошибка); `TestProxyAddsToken`; `TestProxyRetriesOnceOn401` (поддельное ядро на `httptest`: первый ответ 401, runfile подменён на новый токен → второй запрос с новым токеном, клиент видит 200; второй 401 — отдаётся как есть); `TestProxyStreamsSSE` (события доходят до клиента до закрытия потока); `TestProxyCoreNotRunning` → 503 `core_not_running`; `TestAppInfoWebModeForbidsGateway`; `TestFindLLMHub` (рядом с бинарником → он; иначе PATH; иначе ошибка).
- [ ] **Step 2:** `cd gui && go test -race ./...` — падает.
- [ ] **Step 3:** реализовать Go-часть по интерфейсам.
- [ ] **Step 4:** `go test -race ./...`, `gofmt -l .` пусто, `go vet ./...` — зелёное.
- [ ] **Step 5:** Vitest (`src/**/*.test.ts(x)`, MSW node): `client.test.ts` — ошибка OpenAI → `ApiError` с `code`; `sse.test.ts` — поток из примера разд. 5 (с `approval_required`) разбирается в те же события в том же порядке, обрыв без `done` → генератор завершается ошибкой; `i18n.test.ts` — `errorText` по коду и запасной `message`; `Shell.test.tsx` — меню рендерит пункты рис. 6, переход по пунктам меняет экран.
- [ ] **Step 6:** `npm test` падает → реализовать фронтенд-каркас → зелёное; `npx tsc --noEmit && npx eslint . && npx prettier --check .` — чисто.
- [ ] **Step 7:** Playwright `shell.spec.ts`: снимок оболочки (тёмная тема, 1920×1212 px как макеты) на `dev:mock`; сверить глазами с `fig06-chat-dark.png` боковое меню, заголовок окна, разделитель — совпадает по сетке, шрифтам и цветам; снимок в `gui/e2e/screens/shell-dark.png`.
- [ ] **Step 8:** `wails3 build` (или `task build`) собирается; `.github/workflows/gui.yml` (пути `gui/**`; Go-шаги + `npm ci`, проверки Step 6, `vite build`; macOS + Ubuntu для Go-тестов без сборки Wails на Ubuntu).
- [ ] **Step 9:** коммит `feat(gui): Wails shell, core proxy, API client, theme, mock server`.

**После этапа 0:** ревью обоих коммитов (`superpowers:requesting-code-review`), исправления, затем запуск этапа 1.

---

## Этап 1 — параллельно (каждая задача в своём worktree от `feat/integrations-gui`, ветка `feat/ig-<id>`)

Общий порядок внутри каждой задачи: прочитать статьи о тестах, `CLAUDE.md` части, указанные разделы `api.md`/ADR → тесты списком ниже (сначала падают) → код → проверки части (Task 0A Step 4 / Task 0B Steps 4, 6) → для GUI: Playwright-снимки экранов обеих тем, сверка с макетом, правки до совпадения, снимки в `gui/e2e/screens/` → один коммит → отчёт: что сделано, что не вышло, какие общие файлы надо поправить.

### Task I1: каталог MCP

**Files:** `integrations/src/llmhub_integrations/mcp_catalog/{service.py, registry.py, mapping.py, recommended.py}`, `integrations/tests/mcp_catalog/*`, `integrations/tests/fixtures/registry/*.json` (записать реальные страницы реестра один раз).
**Interfaces:** Consumes `CoreClient.put_catalog`, `Settings.registry_url`, `catalog_refresh_interval_s`. Produces `CatalogService` из 0A.
**Поведение:** реестр `GET {registry_url}/v0/servers` постранично (`cursor`, `limit=100`; версию API и форму ответа сверить с реальным ответом и записать в fixtures); из каждого сервера — только последняя версия; `packages[].registryType` `npm` → `run_config {"transport":"stdio","command_or_url":"npx -y <id>@<ver>","env_keys":[…]}`, `pypi` → `uvx <id>==<ver>`, `oci` — пропустить запись; без пакетов, с `remotes[]` streamable-http → `{"transport":"http","command_or_url":<url>}`, `package_type: "remote"`. `recommended.py` — кортеж `registry_name` (filesystem, fetch, git, memory, time, github, playwright, sequential-thinking — точные имена сверить с fixtures). Ошибка сети/5xx — лог, каталог в ядре не трогается, следующая попытка по расписанию.
**Тесты:** `test_refresh_sends_catalog_to_core` (MockTransport с двумя страницами → один `PUT /internal/mcp/catalog`, записи из обеих страниц); `test_maps_package_types` (`parametrize`: npm, pypi, remote, oci-only → ожидаемые `package_type`/`run_config` или отсутствие); `test_keeps_only_latest_version`; `test_marks_recommended`; `test_registry_down_keeps_core_untouched` (500 → `FakeCore.calls` пуст); `test_refresh_endpoint_returns_202_and_dedups` (два `POST /mcp/catalog/refresh` подряд при медленном реестре → один набор запросов к реестру); `test_loads_on_startup`.
**Commit:** `feat(integrations): MCP registry catalog`.

### Task I2: MCP-серверы и вызов инструментов

**Files:** `integrations/src/llmhub_integrations/mcp_servers/{service.py, process.py, session.py, redact.py}`, `integrations/tests/mcp_servers/*`.
**Interfaces:** Consumes `CoreClient.put_tools`, `patch_server`, `Runtimes.ensure_node`/`uvx_path`, `Settings.connect_timeout_s`, `data_dir`. Produces `McpManager` из 0A.
**Поведение:** stdio — запуск команды (`shlex.split`; `npx`/`uvx` подменяются путями из `Runtimes`, если их нет в PATH) с env = окружение сервиса + `cfg.env`, stderr — в `data_dir/mcp-logs/<name>.log`; http — streamable-HTTP клиент `mcp`. `connect` перезапускает уже запущенный, ограничен `connect_timeout_s`, при превышении убивает процесс → 504 `mcp_connect_timeout`. `call` запускает сервер, если не запущен; `is_error` инструмента → 200. Неожиданная смерть процесса → `patch_server(name, "error", <причина>)`. `tools/list_changed` → `put_tools`. `aclose` останавливает всех (SIGTERM, через 5 с SIGKILL). `redact.py`: любой текст, уходящий наружу (ошибка, `last_error`), очищается от значений `cfg.env` длиной ≥ 4.
**Тесты** (на `echo_mcp_server.py`): `test_connect_returns_tools`; `test_call_echo`; `test_call_tool_error_is_200_with_is_error`; `test_call_starts_server_if_needed`; `test_call_unknown_tool_404`; `test_connect_restarts_running_server` (pid меняется); `test_stop_unknown_is_204`; `test_connect_timeout_kills_process` (`--hang-on-init`, `connect_timeout_s=1` → 504 `mcp_connect_timeout`, процесса нет); `test_secret_not_leaked` (`--crash-with-env`, `env={"TOKEN":"s3cr3t-value"}` → ответ и последующий `patch_server` без `s3cr3t-value`); `test_crash_after_start_reports_error`; `test_tools_list_changed_pushes_tools` (`add_tool` → `PUT …/tools` с `extra`); `test_aclose_stops_all`; `test_http_transport` (MCP-сервер `echo` по streamable HTTP на случайном порту).
**Commit:** `feat(integrations): MCP server manager and tool calls`.

### Task I3: среды и локальные модели

**Files:** `integrations/src/llmhub_integrations/runtimes/{service.py, ollama.py, node.py, download.py}`, `integrations/src/llmhub_integrations/local_models/{service.py, hf_search.py, puller.py}`, `integrations/tests/{runtimes,local_models}/*`, `integrations/tests/fixtures/{hf,ollama}/*`.
**Interfaces:** Consumes `CoreClient.post_model_status`, `Settings.{hf_endpoint, ollama_url, status_min_interval_s, data_dir}`. Produces `Runtimes`, `LocalModels` из 0A. Внешние действия ОС (поиск `.app`, `open -a`, запуск процесса, `which`) — за протоколом `System` в `runtimes/service.py`, в тестах — тестовая реализация.
**Поведение:**
- `ensure_ollama`: порт отвечает → URL; иначе `Ollama.app` → `open -a Ollama`; иначе `ollama` в PATH → `ollama serve` в своей сессии; иначе скачать официальную сборку macOS, сверить SHA-256 из релиза, распаковать в `data_dir/runtimes/ollama`, запустить; ждать порт до 30 с. Не останавливать при `aclose`. Повторные одновременные вызовы — одна установка.
- `ensure_node`: `npx` в PATH → его каталог; иначе tarball `node-v<LTS>-darwin-arm64` + `SHASUMS256.txt`, распаковать в `data_dir/runtimes/node`.
- `search`: HF API моделей `search=<q>`, фильтр `gguf`, сортировка по загрузкам, 20 результатов; `quantizations` — из имён `.gguf`-файлов (`Q4_K_M`, `Q8_0`, …, без дублей, порядок — частые сначала); `size_bytes` — размер файла `Q4_K_M` (или первой квантизации) по метаданным файла, при ошибке `null`.
- `start_pull`: `ensure_ollama`, затем `POST /api/pull {"model": ollama_name, "stream": true}`; строки JSON → `ModelStatus` с `progress = completed/total`, не чаще `status_min_interval_s`; конец — `ready`; ошибка/обрыв — `error` с текстом; `post_model_status` вернул `False` → прекратить pull.
- `delete`: идёт pull этой модели → отменить (закрыть поток) и не слать статусов; затем `DELETE /api/delete {"model": …}`; 404 Ollama → `ApiError 404 local_model_not_found`.
**Тесты:** `test_search_maps_hf_results` (fixture HF → `SearchHit` с квантизациями и размером); `test_search_size_null_on_metadata_error`; `test_pull_reports_progress_and_ready` (MockTransport Ollama со строками прогресса → статусы в `FakeCore`, последний `ready`, `progress` растёт); `test_pull_throttles_statuses` (100 строк за 0 с → ≤ 2 промежуточных + финальный); `test_pull_error_reported`; `test_pull_stops_when_core_says_404`; `test_delete_during_pull_cancels` (после `DELETE` нет новых статусов, Ollama получил `DELETE /api/delete`); `test_delete_missing_404`; `test_ensure_ollama` (`parametrize`: порт отвечает / есть .app / есть бинарник в PATH / ничего → ожидаемое действие `System`); `test_download_checksum_mismatch_fails`; `test_ensure_ollama_concurrent_single_install`.
**Commit:** `feat(integrations): Ollama runtime, HF search, model pulls`.

### Task G1: чат

**Files:** `gui/frontend/src/screens/chat/**`, `gui/frontend/src/mocks/handlers/chat.ts`, `gui/frontend/e2e/chat.spec.ts`.
**Макеты:** fig05 (новый чат), fig06/fig07 (диалог, обе темы), fig08 (подтверждение).
**API:** `api.md` разд. 5 целиком; `/api/models` (выбор модели, `context_length`), `/api/skills`, `PATCH /api/mcp/servers/{s}/tools/{t}` («разрешать всегда»).
**Поведение:** новый чат — логотип с градиентом, сводка ресурсов (число провайдеров с ключом, моделей, MCP-серверов `running`), подсказки; лого скрывается после первого сообщения. Диалог — лента моноширинным шрифтом: `›` сообщение пользователя, `✦` ответ, markdown + подсветка кода, строки вызова инструмента в рамке (`✓/✗ server.tool аргумент · размер`, раскрываются), размышления свёрнуты. Ввод: `⌘↩` отправить; `/` — выбор навыка (меняет `skill_id` чата); `@` — выбор файла: текст → часть `{"type":"text"}` с именем файла, картинка → `image_url` data-URL. Строка состояния: провайдер · `контекст N%` (`usage.prompt_tokens / context_length` последнего `message.end`) · `/навык`. Выбор модели — кнопка в панели. «Недавние» в меню (`RecentChats`) — `GET /api/conversations`, переход, активный подсвечен. Карточка подтверждения: инструмент, аргументы, превью (если в аргументах есть `path` и `content`/`edits` — дифф, иначе JSON), «шаг N» (номер вызова в ходе), три кнопки; на время хода кнопка отправки → «стоп» (abort потока). История после перезагрузки — из `GET /api/conversations/{id}` с `mcp_calls`.
**Тесты** (Vitest + MSW, поток — реальный разбор `sse.ts`): `sends message and renders streamed answer`; `renders tool call row from tool_call/tool_result`; `approval card: allow once / always / deny` (`it.each`: проверить тело `POST /api/tool-calls/{id}/decision`, для «всегда» — ещё `PATCH …/tools/{t}` с `allow`); `stop aborts the stream and re-enables input`; `stream error shows dictionary text and keeps partial answer` (Review Focus 5); `conversation_busy shows message`; `context percent from usage`; `reload shows history with mcp_calls`; `@ attaches text file as content part`. Playwright: `chat.spec.ts` — снимки fig05, fig06, fig07, fig08 на мок-данных и сверка.
**Commit:** `feat(gui): chat, tool approval, new chat screen`.

### Task G2: провайдеры, шлюз, строка меню, веб-режим

**Files:** `gui/frontend/src/screens/providers/**`, `gui/frontend/src/mocks/handlers/{providers,app}.ts`, `gui/internal/tray/**`, `gui/internal/appapi/**` (только расширение), `gui/frontend/e2e/providers.spec.ts`.
**Макеты:** fig09, fig10, fig16.
**API:** `api.md` разд. 3 (`/api/status`, `/api/providers`, `POST/DELETE /api/providers`), `/app/*` из 0B.
**Поведение:** первая строка — шлюз: значок статуса, адрес `http://127.0.0.1:<port>/v1`, переключатель → `/app/gateway/start|stop` (в веб-режиме переключатель недоступен, только статус); строки провайдеров (`key`: `set`/`missing`/`not_needed`/`unavailable`), «Добавить ключ» у `missing`; лист ключа (fig10): поле ключа скрытое, своя кнопка проверки, ошибки `provider_key_rejected` и т. п. — текстом словаря в листе; удаление ключа — контекстное меню. Строка меню (Wails v3 systray): статус, переключатель, «Скопировать адрес», «Открыть окно», «Открыть в браузере» (запускает веб-сервер :4001, если не запущен, и открывает адрес), «Выйти». Если `llmhub` не найден — экран-заглушка с командой из README.
**Тесты:** `providers list renders key states` (`it.each` по четырём `key`); `add key success closes sheet and refreshes list`; `add key rejected shows error in sheet`; `gateway toggle calls app api`; `web mode hides toggle`; Go: `TestTrayMenuItems` (по состоянию лаунчера — какие пункты включены). Playwright: fig09, fig10.
**Commit:** `feat(gui): providers, API key sheet, gateway toggle, menu bar`.

### Task G3: модели и MCP

**Files:** `gui/frontend/src/screens/{models,mcp}/**`, `gui/frontend/src/mocks/handlers/{models,mcp}.ts`, `gui/frontend/e2e/{models,mcp}.spec.ts`.
**Макеты:** fig11, fig12, fig13.
**API:** `api.md` разд. 4 целиком; `/app/info` (`memory_bytes`); `/api/models?provider=ollama` (`context_length` установленных).
**Поведение:** «Модели» — переключатель «Каталог / Установленные», поиск в панели (дебаунс 300 мс); строка каталога: имя, квантизация, размер; действие: «Скачать» / кольцо прогресса со стопом (`DELETE /api/local-models/{id}`) / «Установлена» / «⚠ Недостаточно памяти» (`size_bytes > memory_bytes * 0.75`); подпись «Доступно для моделей: N ГБ объединённой памяти. Модели запускаются через Ollama.»; опрос `GET /api/local-models` раз в секунду, пока есть `downloading`. «MCP» — «Каталог / Подключённые»: рекомендованные и все, «Установить» → лист (имя сервера по правилу `^[A-Za-z0-9][A-Za-z0-9-]{0,31}$`, пары env вручную); подключённые — переключатель `enabled`, статус, ошибка в строке + «Повторить» (`POST …/sync`), раскрытие — инструменты с выбором разрешения; опрос списка, пока есть сервер без `running`/`error` после изменения. `integrations_unavailable` — баннер на весь экран с текстом словаря.
**Тесты:** `search shows results with actions` (`it.each`: не скачана / загружается / установлена / не хватает памяти); `download starts and progress ring updates` (MSW меняет `progress`); `stop cancels download`; `install MCP server validates name`; `connected server error shows retry and retry calls sync`; `toggle disables server`; `tool permission change`; `integrations unavailable banner`. Playwright: fig11, fig12, fig13.
**Commit:** `feat(gui): local models and MCP screens`.

### Task G4: навыки и журнал

**Files:** `gui/frontend/src/screens/{skills,log}/**`, `gui/frontend/src/mocks/handlers/{skills,log}.ts`, `gui/frontend/e2e/{skills,log}.spec.ts`.
**Макеты:** fig14, fig15.
**API:** `api.md` разд. 5 «Навыки», разд. 3 «Журнал» (`/api/log`, `/api/log/summary`).
**Поведение:** «Навыки» — список слева, редактор справа (имя, описание, инструкции), автосохранение с дебаунсом 600 мс (`PATCH`), новый/удалить, `skill_name_taken` — ошибка у поля имени. «Журнал» — период (24ч/7д/30д) в панели; сводные показатели (запросы, токены, стоимость, ошибки) из `/api/log/summary`; диаграмма запросов по дням — агрегация `/api/log` на клиенте (страницы по `before` до начала периода); таблица: время, модель, программа, токены, стоимость, задержка, код; сортировка по столбцу, фильтр по модели/программе; `null` стоимость — «—».
**Тесты:** `skill autosaves after typing`; `duplicate skill name shows field error`; `delete skill`; `log summary cards`; `daily chart aggregates pages` (MSW отдаёт 2 страницы → сумма по дням); `table sort and filter`; `null cost shows dash`. Playwright: fig14, fig15.
**Commit:** `feat(gui): skills and request log`.

**После каждой задачи этапа 1:** ревью ветки (`superpowers:requesting-code-review`) → исправления в той же ветке → слияние в `feat/integrations-gui` (`git merge --no-ff`).

---

## Этап 2 — сборка

### Task E1: сквозная проверка и документация

**Files:** `scripts/dev-setup.sh`, `README.md` (раздел «Запуск»), `integrations/README.md`, `gui/README.md`, `docs/adr/0014-gui-web-mode-and-proxy.md`, `docs/adr/0015-ollama-lifetime.md`, `docs/adr/README.md`.

- [ ] **Step 1:** `scripts/dev-setup.sh`: собрать `core` → `~/.local/bin/llmhub`; `uv sync` в `integrations/`; `llmhub serve` запущен? иначе подсказка; `llmhub settings set integrations.command "uv run --project <abs>/integrations llmhub-integrations"`; собрать GUI. Скрипт идемпотентный.
- [ ] **Step 2:** сквозной сценарий вручную с настоящими процессами (записать результат по шагам в отчёт задачи):
  1. `llmhub serve` поднимает сервис (`lsof -i :4100`), каталог MCP появляется в `GET /api/mcp/catalog` (через минуту);
  2. GUI: «MCP» → установить `filesystem` на временную папку → `running`, инструменты видны;
  3. «Модели» → найти `SmolLM2-135M-Instruct-GGUF` → скачать → `ready` → модель в выборе чата;
  4. чат с моделью, у которой есть `tool_call` (облачная, если есть ключ; иначе подтвердить на моках и записать), вызов `write_file` → карточка подтверждения → «Разрешить один раз» → файл создан;
  5. остановить загрузку на середине (большая модель) → строка исчезла, Ollama модели не содержит;
  6. перезапуск `serve` при открытом GUI → GUI продолжает работать;
  7. веб-режим `:4001` — те же экраны в браузере.
- [ ] **Step 3:** ADR 14 (веб-режим на :4001 через Go-часть приложения, прокси с токеном; почему не `:4000/ui`), ADR 15 (запущенная сервисом Ollama живёт отдельно, модели в `~/.ollama`); добавить в оглавление.
- [ ] **Step 4:** все проверки обеих частей зелёные; финальное ревью всей ветки (`superpowers:requesting-code-review`); исправления.
- [ ] **Step 5:** коммит `docs: dev setup, ADR 14-15`. Push и PR — делает Артём.
