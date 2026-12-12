# LLM Hub — сервис интеграций

Python-сервис на `127.0.0.1:4100`: MCP-серверы и вызов их инструментов, каталог MCP Registry, поиск GGUF-моделей
на Hugging Face и их загрузка в Ollama. Его запускает и останавливает ядро (`llmhub serve`), он сам вызывает ядро
по `/internal/*`. Контракт — `docs/api.md`, разделы 6 и 7.

## Подключение к ядру

```sh
cd integrations && uv sync
llmhub settings set integrations.command "uv run --project $(pwd) llmhub-integrations"
```

Настройка действует со следующего запуска `llmhub serve`. Ядро передаёт сервису `LLMHUB_URL` и `LLMHUB_TOKEN`.

Свои файлы (среды Node.js и Ollama, логи MCP-серверов) сервис хранит в `~/Library/Application Support/LLM Hub/integrations`
(на Linux — `~/.config/llmhub/integrations`).

## Разработка

Нужен [uv](https://docs.astral.sh/uv/). Правила кода и тестов — `CLAUDE.md`.

```sh
uv sync
uv run ruff format --check && uv run ruff check && uv run mypy && uv run pytest
```
