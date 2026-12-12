# LLM Hub — сервис интеграций

Python-сервис на `127.0.0.1:4100`: MCP-серверы и вызов их инструментов, каталог MCP Registry, поиск GGUF-моделей
на Hugging Face и их загрузка в Ollama. Его запускает и останавливает ядро (`llmhub serve`), он сам вызывает ядро
по `/internal/*`. Контракт — `docs/api.md`, разделы 6 и 7.

## Подключение к ядру

Проще всего — `scripts/dev-setup.sh` из корня репозитория. Вручную:

```sh
cd integrations && uv sync
llmhub settings set integrations.command "$(command -v uv) run --project $(pwd) llmhub-integrations"
```

Путь к `uv` — абсолютный: `serve`, запущенный из GUI, не получает PATH терминала. Настройка действует со следующего
запуска `llmhub serve`. Ядро передаёт сервису `LLMHUB_URL` и `LLMHUB_TOKEN`; stdout и stderr сервиса попадают в лог `serve`.
Проверить, что сервис поднялся: `lsof -nP -iTCP:4100 -sTCP:LISTEN`.

Свои файлы сервис хранит в `~/Library/Application Support/LLM Hub/integrations` (на Linux — `$XDG_CONFIG_HOME/llmhub/integrations`, по умолчанию `~/.config/llmhub/integrations`),
даже если `serve` запущен с другой `--data-dir`: ядро не передаёт сервису свою папку.
- `runtimes/node`, `runtimes/ollama` — Node.js и Ollama, если их не было на машине (скачиваются при первой нужде, SHA-256
  сверяется с релизом);
- `mcp-logs/<имя>.log` — stderr MCP-серверов (значения env заменены);
- `logs/ollama.log` — лог Ollama, которую запустил сервис.

## Что делает сервис
- **Каталог MCP** — при старте и раз в сутки обходит MCP Registry (десятки тысяч записей, несколько минут) и шлёт в ядро
  только записи, которые запускаются без обязательных аргументов: npm (`npx -y …`) и PyPI (`uvx …`). Удалённые серверы
  в каталог не попадают — их добавляют вручную по URL (ADR 16).
- **MCP-серверы** — процессы в группе процессов сервиса: останавливаются вместе с `serve`. Нет `npx` — сервис ставит Node.js.
- **Локальные модели** — поиск GGUF на Hugging Face и загрузка в Ollama (`hf.co/<repo>:<квантизация>`). Нет Ollama —
  сервис ставит её сам. Запущенная сервисом Ollama живёт отдельно и переживает перезапуск `serve`, модели — в `~/.ollama`
  (ADR 15). Остановить её: `pkill -f "ollama serve"`.

## Разработка

Нужен [uv](https://docs.astral.sh/uv/). Правила кода и тестов — `CLAUDE.md`.

```sh
uv sync
uv run ruff format --check && uv run ruff check && uv run mypy && uv run pytest
```
