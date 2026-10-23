# Сервер Bombers

Рабочая точка входа — `cmd/playable`: HTTP/WebSocket, комнаты и матчи,
постоянные профили и экономика в PostgreSQL. `make build` и Docker собирают
этот же сервер. Архитектурные границы обязательны: [AGENTS.md](AGENTS.md).
[Карта текущих владельцев и примеры маршрутов изменений](../docs/architecture/server-layers.md)
показывает transport → app → game/storage и единственный Player.
[Приёмка перехода R0–R7](../docs/implementation-reports/server-refactor-2026-09-21/final.md)
содержит полный manifest, сравнение ресурсов, проверку данных и установленный образ.

Для полной локальной игры с клиентом и базой используйте `./scripts/playable`
из корня репозитория: [запуск игры](../web/README-playable.md).

Действующие маршруты `/api/...`, `/c/{context}/api/...` и WebSocket v1 описаны
в [контракте транспорта](../specs/tech/playable-transport.md). Формат боевых
команд и снимков закреплён в [JSON Schema](../contracts/playable/), поведение
HTTP — в [проверке публичного API](../web/tests/playable/api-contract.spec.ts).
Файл `contracts/http/openapi.yaml` описывает отдельный проект `/api/v1`;
его сгенерированные типы и проверки сохранены, но рабочие маршруты
`cmd/playable` из него не создаются.

## Сборка и запуск отдельно

Нужен Go **1.26.8**. Из `server/`:

```sh
GOTOOLCHAIN=local make build VERSION=development
# DATABASE_URL задаётся в окружении; база должна иметь штатные миграции v3.
BOMBERS_CONTENT_ROOT=.. BOMBERS_PLAYABLE_ADDR=127.0.0.1:18102 ./bin/playable
```

| Переменная | Назначение |
| --- | --- |
| `DATABASE_URL` | Строка подключения к PostgreSQL |
| `BOMBERS_PLAYABLE_ADDR` | Адрес HTTP/WS; по умолчанию `127.0.0.1:18102` |
| `BOMBERS_CONTENT_ROOT` | Каталог с `content/`; по умолчанию `..` |
| `BOMBERS_WEB_ROOT` | Необязательный каталог собранного Web с `index.html` |
| `BOMBERS_COOKIE_SECURE` | Признак Secure у cookie для окружения с HTTPS |
| `BOMBERS_TELEMETRY_DIR` | Каталог постоянного архива диагностики |
| `BOMBERS_DIAGNOSTICS_TOKEN` | Доступ к закрытым диагностическим маршрутам |
| `BOMBERS_BUILD_VERSION` | Метка диагностики; иначе используется `VERSION` сборки |

Версии библиотек и инструментов закреплены в `go.mod`, `go.sum` и
[accepted-foundation.md](../specs/tech/accepted-foundation.md). Схема обновляется
миграциями [db/migrations](db/migrations), Goose **3.27.3**. Обычный бинарник
не содержит pprof: отдельная диагностическая сборка описана в
[нагрузочном стенде](../tools/loadlab/README.md).

## Проверки

Полная воспроизводимая приёмка из корня репозитория:

```sh
python3 tools/servercheck/run.py --output .local/servercheck-unique-run
```

[Описание контура](../tools/servercheck/README.md) перечисляет инструменты,
обязательный manifest, собственную PostgreSQL, Chrome, smoothness, сырые
результаты и проверку чистого SHA. Это же команда для финальной проверки
рефакторинга; отдельный unit-прогон её не заменяет.

Из `server/` доступны короткие команды:

```sh
make test
make integration
make lint
make bench
```

Для интеграции `TEST_DATABASE_URL` должен указывать на изолированную тестовую
PostgreSQL; `GOOSE_BIN` задаёт Goose либо он берётся из PATH. Проверки создают
свои базы. L01 также запускает настоящий Chrome. `make lint` использует
golangci-lint **2.12.2**. `GO` и `LINTER` позволяют выбрать исполняемые файлы;
кеши Go/npm наследуются от вызывающего окружения.

`testcount` не принимает пустой выбранный набор за успех. Смысл старых
F01-контрактов сохранён: прежний процесс только с `/healthz` находится в
`tests/contract/f01/testdata/bootstrap` и собирается исключительно этими тестами.
Он больше не является альтернативной рабочей сборкой сервера.
