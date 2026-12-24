# Решения

1. [Ядро — отдельный процесс `llmhub serve`](0001-core-as-separate-process.md)
2. [Шлюз в формате OpenAI: вход, формат, маршрутизация](0002-openai-compatible-gateway.md)
3. [Адаптеры провайдеров, ошибки, картинки](0003-provider-adapters.md)
4. [Ключи провайдеров и пароли шлюза](0004-secrets-and-tokens.md)
5. [Справочник моделей](0005-model-catalog.md)
6. [Журнал запросов](0006-request-log.md)
7. [Библиотеки и тестирование ядра](0007-stack-and-testing.md)
8. [Схема БД и миграции](0008-database-schema.md)
9. [Сервис интеграций работает с БД через ядро](0009-integrations-db-via-core.md)
10. [Ошибки: ядро отдаёт код, текст показывает GUI](0010-error-codes.md)
11. [Хранилище: CLI через `serve`, провайдеры, таймауты](0011-storage-via-serve.md)
12. [Параметры OpenAI, которых провайдер не умеет](0012-unsupported-parameters.md)
13. [Агентный цикл, чаты и сервис интеграций](0013-agent-loop-and-integrations.md)
14. [Веб-режим GUI на :4001 и прокси Go-части](0014-gui-web-mode-and-proxy.md)
15. [Ollama живёт отдельно от сервиса интеграций](0015-ollama-lifetime.md)
16. [Что из MCP Registry попадает в каталог](0016-mcp-catalog-scope.md)
17. [Инструменты для моделей, которых нет в справочнике](0017-tools-for-unknown-models.md)
18. [Стоимость прерванного стрима](0018-interrupted-stream-usage.md)

Контракты ядра, GUI и сервиса интеграций — в [`docs/api.md`](../api.md).
