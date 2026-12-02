# llm-hub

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

В другом терминале добавить ключ провайдера. Ключ вводится без эха и хранится в Keychain:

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

Остальные команды: `llmhub status`, `llmhub keys list|remove`, `llmhub tokens list|remove`, `llmhub models list|sync`. Данные лежат в `~/Library/Application Support/LLM Hub` (другую папку можно указать через `--data-dir`).

## Справочник моделей

Цены, лимиты и возможности моделей берутся из [models.dev](https://models.dev) (лицензия MIT). Урезанная копия вшита в ядро (`core/internal/catalog/models.dev.json`), `llmhub models sync` скачивает свежую.
