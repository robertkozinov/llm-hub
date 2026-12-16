# LLM Hub

Локальный аналог OpenRouter для macOS: один шлюз в формате OpenAI к облачным и локальным моделям.

## Запуск

Нужны Go, [uv](https://docs.astral.sh/uv/), для GUI — Node.js и `wails3` (`go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`). Из корня репозитория:

```bash
scripts/dev-setup.sh
```

Скрипт собирает `llmhub` в `~/.local/bin` (предупредит, если этой папки нет в PATH), ставит зависимости сервиса интеграций (`uv sync`), собирает GUI (`gui/bin/llm-hub`) и прописывает ядру команду сервиса интеграций — `integrations.command` с абсолютными путями к `uv` и к `integrations/`: `serve`, запущенный из GUI, не получает PATH терминала. Если `serve` не запущен, скрипт напечатает команду `llmhub settings set …` — выполнить её после запуска. Повторный запуск скрипта безопасен.

Дальше:

```bash
llmhub serve                     # шлюз на 127.0.0.1:4000 и сервис интеграций на 127.0.0.1:4100
gui/bin/llm-hub                  # окно; запускает serve сам, если он не запущен, и не гасит его при выходе
gui/bin/llm-hub --web            # без окна: печатает одноразовую ссылку http://127.0.0.1:4001/?k=…
```

`integrations.command` действует со следующего запуска `serve`: если `serve` уже работал, его нужно перезапустить. В окне приложения тот же интерфейс в браузере открывает пункт «Открыть в браузере» в строке меню (ADR 14).

Где логи:
- `llmhub serve` пишет лог в свой stderr; туда же построчно попадают stdout и stderr сервиса интеграций. Если `serve` запустил GUI, лог не сохраняется (виден только хвост в ошибке, если `serve` не поднялся) — для отладки запускайте `llmhub serve` в терминале, GUI подключится к нему.
- Сервис интеграций хранит свои файлы в `~/Library/Application Support/LLM Hub/integrations`: логи MCP-серверов — `mcp-logs/<имя>.log`, лог Ollama, которую запустил сервис, — `logs/ollama.log`, скачанные Node.js и Ollama — `runtimes/`.
- Журнал запросов к моделям — `llmhub log` или экран «Журнал» в GUI.

## Ядро: быстрый старт

Сборка (из папки `core/`):

```bash
go build -o llmhub ./cmd/llmhub
```

Запустить шлюз на `127.0.0.1:4000` и оставить его работать:

```bash
./llmhub serve
```

В другом терминале добавить ключ провайдера. При вводе ключ не показывается на экране, хранится он в Keychain:

```bash
./llmhub keys add openai
```

Провайдер, которого нет во встроенном списке, добавляется с адресом его OpenAI-совместимого API:

```bash
./llmhub keys add myproxy --base-url https://proxy.example.com/v1
```

Создать пароль шлюза для своей программы. Пароль показывается один раз:

```bash
./llmhub tokens add my-app
```

Программа обращается к `http://127.0.0.1:4000/v1` с этим паролем как с API-ключом OpenAI и выбирает модель в форме `<провайдер>/<модель>`, например `openai/gpt-4o` или `ollama/llama3.2`. Ollama и LM Studio работают без ключа.

Проверить из терминала (вместо `<пароль>` — пароль из `tokens add`):

```bash
curl http://127.0.0.1:4000/v1/chat/completions \
  -H "Authorization: Bearer <пароль>" \
  -H "Content-Type: application/json" \
  -d '{"model": "ollama/llama3.2", "messages": [{"role": "user", "content": "Привет!"}]}'
```

Или через OpenAI SDK для Python:

```python
from openai import OpenAI

client = OpenAI(base_url="http://127.0.0.1:4000/v1", api_key="<пароль>")
reply = client.chat.completions.create(
    model="ollama/llama3.2",
    messages=[{"role": "user", "content": "Привет!"}],
)
print(reply.choices[0].message.content)
```

Или прямо в терминале — `llmhub chat` (диалог сохраняется и виден в GUI; модель может вызывать инструменты MCP-серверов и спрашивает разрешения; `echo "…" | llmhub chat --model …` — один ответ без диалога):

```bash
llmhub chat --model ollama/llama3.2
```

MCP-серверы — `llmhub mcp servers|add|remove|enable|disable|sync|tools|allow|ask|deny|catalog`, локальные модели с Hugging Face через Ollama — `llmhub local list|search|pull|remove`.

Настройки — `llmhub settings list|set <ключ> <значение>|unset <ключ>`: команда сервиса интеграций (`integrations.command`) и таймауты. Таймауты провайдеров действуют сразу, `integrations.command` и `serve.shutdown_timeout` — после перезапуска `llmhub serve`:

```bash
llmhub settings set integrations.command "/opt/homebrew/bin/uv run --project /path/to/llm-hub/integrations llmhub-integrations"
```

Остальные команды: `llmhub status`, `llmhub keys list|remove`, `llmhub tokens list|remove`, `llmhub models list|sync`, `llmhub log` (последние запросы; `--by model|provider|client` — сводка: токены и стоимость; `-` в стоимости — цена не известна ни у одного запроса, `*` — только у части). Данные лежат в `~/Library/Application Support/LLM Hub` (другую папку можно указать через `--data-dir`).

## Справочник моделей

Цены, лимиты и возможности моделей берутся из [models.dev](https://models.dev) (лицензия MIT). Урезанная копия вшита в ядро (`core/internal/catalog/models.dev.json`), `llmhub models sync` скачивает свежую.
