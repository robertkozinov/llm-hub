# LLM Hub

Локальный аналог OpenRouter для macOS: один шлюз в формате OpenAI к облачным и локальным моделям.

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
llmhub settings set integrations.command "uv run llmhub-integrations"
```

Остальные команды: `llmhub status`, `llmhub keys list|remove`, `llmhub tokens list|remove`, `llmhub models list|sync`, `llmhub log` (последние запросы; `--by model|provider|client` — сводка: токены и стоимость; `-` в стоимости — цена не известна ни у одного запроса, `*` — только у части). Данные лежат в `~/Library/Application Support/LLM Hub` (другую папку можно указать через `--data-dir`).

## Справочник моделей

Цены, лимиты и возможности моделей берутся из [models.dev](https://models.dev) (лицензия MIT). Урезанная копия вшита в ядро (`core/internal/catalog/models.dev.json`), `llmhub models sync` скачивает свежую.
