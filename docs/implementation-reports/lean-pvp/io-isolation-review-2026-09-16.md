# Независимая итоговая проверка изоляции игрового цикла

Дата: 2026-09-16  
Роль: единственный итоговый Sol-reviewer  
Кандидат: `0c46b68b815711e43095a45967be6954461d5d7b`  
Вердикт: **PASS**  
Блокирующие / существенные / мелкие замечания: **0 / 0 / 0**

## Проверенный результат

Кандидат устраняет обнаруженные ранее пути, в которых профильный или сессионный I/O мог влиять на доставку боевого события:

- HTTP activity фиксируется до профильного чтения;
- истечение сессии превращается в событие с исходным дедлайном и доставляется actor без ожидания durable timeout SQL;
- подтверждённый выход из боя проходит через ограниченный actor-local control mailbox, а профильный I/O выполняется вне input/world/snapshot цепочки;
- состояния forfeit `queued`, `processing`, `canceled`, `committed` линейризуют гонку renewal/expiry/leave; отменённый запрос не убивает игрока, принятый запрос не теряется;
- ошибка `world.Step` не теряет pending forfeit, а очистка старой комнаты выполняется только для того же actor и действительно пустого старого lobby;
- частично успешно зафиксированный набор expirations не теряется при ошибке следующего durable effect;
- равенство дедлайна с другим событием мира имеет детерминированный порядок.

Статический просмотр production-кода и тестов не выявил ожидания внешнего I/O под actor mutex, в `world.Step` или при публикации снимка. Каналы actor ограничены; операции cancellation/commit используют атомарные переходы и сохраняют исходные `SessionID` и deadline. Изменение не расширяет scope за пределы сессионного истечения, боевого forfeit и тестового доказательства.

## Независимые проверки

Все проверки выполнялись в `/private/tmp/bombers-expiry-review`. До финальной очистки его дерево было побайтово эквивалентно кандидату: `git diff --quiet HEAD 0c46b68...` вернул 0. Отличался только идентификатор локального test-only commit, который уже вошёл в `0c46b68`.

### Go

- `go test -count=1` для `internal/session`, `internal/playable`, `internal/simulation/world`, `internal/simulation/movement` и `cmd/...`: **PASS**.
- `go vet` для тех же production-пакетов: **PASS**.
- `go test -race -count=1` для session/playable/world/movement: **PASS**, DATA RACE нет.
- Реальная PostgreSQL, полный `internal/playable`: **93 успешных test nodes (80 leaf, включая 33 integration-prefixed) + package PASS**, 0 fail, 0 skip.
- Реальная PostgreSQL, полный `tests/integration/s01`: **48 успешных test nodes (45 leaf) + package PASS**, 0 fail, 0 skip.
- Всего в двух tagged-наборах: **125 leaf**, из них **78 integration-prefixed**.
- Адресный actual-PostgreSQL write-gate тест после исправления monitor connection: **5 последовательных PASS**.

Артефакты: `go-unit.log`, `go-vet.log`, `go-race.log`, `go-postgres-playable-final.jsonl`, `go-postgres-s01-final.jsonl`, `go-postgres-writegate-monitor-fix.log` в `io-isolation-2026-09-16/review/`.

### Web и Chrome

- `npm run build`: **PASS**.
- Выбранный финальный Chrome-набор: **22/22 PASS**, 0 fail, 0 skip:
  - P1: 2;
  - P2: 1;
  - P4: 1;
  - content: 2;
  - visuals: 1;
  - rooms на новой БД: 6;
  - results: 2;
  - recovery: 5;
  - I/O isolation: 2.

Recovery подтвердил короткое восстановление, единственного controller, смерть во время disconnect, истечение после более 30 секунд и progress при HTTP latency выше polling interval. Сценарий более 30 секунд различил prestart refund и live technical defeat.

Result JSON сохранены как `chrome-*-results.json` в `io-isolation-2026-09-16/review/`.

## Прямое доказательство инварианта I/O

Chrome тесты удерживали `profiles` под `ACCESS EXCLUSIVE` lock и отдельно наблюдали `pg_stat_activity`. Пара `pid + query_start` идентифицирует тот же выполняющийся statement; запрос monitor дополнительно отбирает только `wait_event_type='Lock'` и `query ILIKE '%profiles%'`.

1. При неизменном заблокированном чтении PID `65938`, `query_start=2026-09-16 15:58:27.510565+00` авторитетный snapshot продвинулся `sequence 27 -> 30`, world time `1.35s -> 1.50s`, input cursor `0 -> 1`, герой `x=16 -> 15.8125`, held стал `left`. SQL всё ещё присутствовал в `stillWaiting` после движения.
2. При неизменном заблокированном чтении PID `65947`, `query_start=2026-09-16 15:58:36.551669+00` подтверждённый выход продвинул snapshot `sequence 30 -> 32`, world time `1.50s -> 1.60s`; `LeaveAlpha` изменился с `15 HP / alive` на `0 HP / dead`, phase стал `result`. Исходный SQL всё ещё присутствовал в `stillWaiting`.

Машиночитаемые доказательства:

- `io-isolation-2026-09-16/review/io-authoritative-progress.json`
- `io-isolation-2026-09-16/review/io-authoritative-forfeit.json`

Это проверяет именно независимое продвижение input/world/snapshot и actor forfeit при всё ещё заблокированном профильном SQL, а не ACK после SQL timeout.

## Визуальная проверка

Вручную осмотрены три PNG:

- `battle-during-profile-lock.png`: арена, HUD, управление и герой отображаются без наложений;
- `forfeit-during-profile-lock.png`: победитель и результат видны, фон и элементы управления не ломаются;
- `expired-session.png`: форма повторного входа и сообщение о завершённой сессии читаемы, фокус виден.

Все файлы находятся в `io-isolation-2026-09-16/review/`.

## Прозрачность прогонов

В первом последовательном `scripts/test-playable.sh all` пять первых наборов прошли, затем `rooms` дал 1 PASS / 5 FAIL. Первый отказ показывал UI-баннер, который создаётся только при `navigator.onLine === false`; Go server не завершился и не сообщил ownership/SQL ошибку. Остальные context этого запуска каскадно оставались offline. Артефакт сохранён как `chrome-rooms-transient-offline-results.json`, общий вывод — `chrome-all.log`.

Изолированный повтор `rooms` на новой БД, новых портах и чистых browser contexts прошёл **6/6** за 1.6 минуты, включая исходный 20-секундный auto-ready сценарий. Таймауты не увеличивались, JS state не подменялся, retry Playwright не включался. Поэтому первый отказ классифицирован как transient Chrome/network precondition, а не production regression.

В одном промежуточном параллельном PostgreSQL JSON-прогоне monitor не увидел waiter: сам monitor выполнялся внутри той же долгой транзакции, и snapshot `pg_stat_activity` не обновлялся. Изолированный повтор прошёл; затем monitor переведён на отдельное autocommit connection, адресный тест прошёл пять раз и оба полных PostgreSQL-набора прошли без fail/skip. Исходный лог сохранён как `go-postgres.jsonl`; он не скрыт и не включён в финальные зелёные числа.

## Ограничения

Эта проверка закрывает исправление real-time I/O isolation, deadline/forfeit semantics и связанные регрессии recovery. Отдельная массовая 500-player нагрузочная кампания в этом review не повторялась. LIVE на порту 4303 и primary checkout reviewer не изменял.

Архив исходных проверок: локальный каталог `io-isolation-2026-09-16/review/` (raw-артефакты исключены из публичного снимка).
Машинная квитанция (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/lean-pvp/io-isolation-2026-09-16/receipt.json`) различает test nodes, leaf cases и интеграционные leaf cases.
