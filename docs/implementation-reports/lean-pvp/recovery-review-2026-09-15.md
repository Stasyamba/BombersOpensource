# Итоговая независимая Sol-проверка восстановления Bombers

Дата: 2026-09-15  
Роль: один итоговый Sol-проверяющий этапа recovery  
Базовый принятый игровой кандидат: `9be67b0100276f0440e7fb26f7aff3b37e2885fe`  
Проверенный итоговый кандидат: `ab6b3221fbe40ea86ed8d5d9fc19e6b645ab6be4`  
Worktree: `/private/tmp/bombers-recovery-review`, detached HEAD

## Вердикт

**PASS. Блокирующих замечаний по согласованному этапу восстановления нет.**

Проверялся реальный код HTTP/WS-сессии, клиентского восстановления и
канонического world actor, а не только отчёты автора. Итоговый commit
`ab6b322` отличается от ранее проверяемого `7f48cbc` только двумя строками
пользовательского текста и соответствующей строкой Chrome-теста. Новая
формулировка не обещает, что мир продолжает существовать после возможной
утраты владельца: при неподтверждённом состоянии клиент показывает последнее
полученное поле и сообщает, что ждёт ответ сервера.

## Проверенные свойства

- Невалидная/завершённая сессия отделена от инфраструктурного сбоя:
  `401 session_missing/session_expired` против `503 session_unavailable`.
  Это проверено unit-тестом и реальными HTTP-запросами после закрытия
  изолированного пула PostgreSQL.
- Второй WebSocket получает `4409` после upgrade и не вытесняет действующий
  контроллер. Старая epoch получает `4401`; её поздний `Detach` не снимает
  новый контроллер. `Activity` проверяется до постановки команды в очередь,
  поэтому stale input не действует и не продлевает завершённую сессию.
- HTTP polling допускает только один фоновый запрос, медленный ответ не
  отменяется следующим интервалом 750 мс, а явное обновление использует
  `AbortController` и sequence fence. Ошибка 503 сохраняет профиль; каталог
  повторно загружается после временного отказа.
- Боевой ввод разрешается только после свежего snapshot. После reconnect
  клиент заново создаёт модель предсказания от серверного snapshot и fresh
  cursor. Физически удерживаемое направление согласуется с серверным held;
  bomb/item не копятся и не проигрываются после обрыва.
- Исправление post-damage timing адресное: новые команды и внешние timeout
  переносятся на следующий шаг 25 мс только когда damage уже применён ровно
  через текущий `NowUS`; обычные шаги сохраняют прежнюю метку времени.
  Дополнительный независимый probe под `-race` подтвердил сохранение трёх
  упорядоченных move-transition и отдельного session timeout на этом пути.
- Порог inactivity подтверждён ровно по правилу: 29,999 с и 30 с активны;
  30 с + 1 мкс завершают сессию до позднего события. Application heartbeat
  продлевает срок неподвижного игрока, transport pong — нет.
- Chrome подтвердил короткий обрыв с уже потраченным предметом и потерянным
  HP, release удерживаемого направления, отсутствие offline one-shot replay,
  reload, конфликт/передачу контроллера, смерть во время обрыва и spectator,
  timeout ожидания с возвратом резерва, timeout боя с 0 XP и повторный вход
  без второй стартовой выдачи 100 premium.

## Исполненные проверки и фактические leaf-case counts

Иерархические родительские `testing.T` не прибавлялись к дочерним случаям.
SKIP, unexpected и flaky отсутствуют.

| Проверка | Фактический результат |
| --- | --- |
| Go unit: playable + world + movement | PASS, 180 leaf cases: playable 27, world 87, movement 66 |
| Тот же Go-набор с `-race` | PASS, 180 leaf executions, race reports отсутствуют |
| Real PostgreSQL integration: Recovery + S01 K01/K02/K04 | PASS, 19 leaf cases: Recovery 5, S01 14 |
| Real PostgreSQL heartbeat K03 | PASS, 1 leaf case |
| Независимый post-damage probe с `-race` | PASS, 2 leaf cases |
| Web production build | PASS, 39 modules transformed |
| Chrome `all`, 8 наборов | PASS, 20/20 leaf cases, 0 skipped/unexpected/flaky |
| `git diff --check` и чистота review worktree | PASS; detached HEAD точно `ab6b3221...`, tracked/untracked изменений после проверки нет |

Chrome cases по наборам: `p1=2`, `p2=1`, `p4=1`, `content=2`,
`visuals=1`, `rooms=6`, `results=2`, `recovery=5`.

Основные команды:

```sh
env -u GOROOT \
  PATH=/private/tmp/bombers-continuation-20260915/toolchains/go1.26.8/go/bin:$PATH \
  GOTOOLCHAIN=local GOPROXY=off \
  GOCACHE=/private/tmp/bombers-continuation-20260915/gocache \
  GOMODCACHE=/private/tmp/bombers-continuation-20260915/gomodcache \
  /private/tmp/bombers-continuation-20260915/toolchains/go1.26.8/go/bin/go \
  test -count=1 -json ./internal/playable ./internal/simulation/world ./internal/simulation/movement

# Та же команда с `test -race -count=1 -json`.

# После `set -a; source /private/tmp/bombers-continuation-20260915/database.env; set +a`:
env -u GOROOT \
  PATH=/private/tmp/bombers-main-20260909/tools/bin:/private/tmp/bombers-continuation-20260915/toolchains/go1.26.8/go/bin:$PATH \
  GOTOOLCHAIN=local GOPROXY=off \
  GOCACHE=/private/tmp/bombers-continuation-20260915/gocache \
  GOMODCACHE=/private/tmp/bombers-continuation-20260915/gomodcache \
  /private/tmp/bombers-continuation-20260915/toolchains/go1.26.8/go/bin/go \
  test -tags=integration -count=1 -json \
  -run '^(TestIntegrationRecovery_|TestIntegrationS01K01|TestIntegrationS01K02ExactInactivityBoundaries|TestIntegrationS01K04)' \
  ./internal/playable ./tests/integration/s01

# Отдельно выполнен точный K03 heartbeat target.

npm run build

# С тем же безопасным source database.env:
PLAYABLE_GO_PORT=18113 PLAYABLE_WEB_PORT=4315 \
  zsh web/scripts/test-playable.sh all
```

Среда: Go `1.26.8 darwin/arm64`, Node `22.20.0`, npm `10.9.3`,
Playwright `1.61.1`, headless native Chrome channel. Каждый из восьми Chrome
наборов поднял собственную свежую PostgreSQL-базу и собственные Go/Web
процессы; использовались только порты `18113/4315`. Route fixtures в recovery
только разрывают/задерживают транспорт браузера; состояние мира обслуживали
реальные Go и PostgreSQL. В `p1` сохранена реальная остановка процесса.

## Визуальная проверка

Вручную просмотрены четыре PNG размером 1280×780:

- `offline-last-state.png`: сообщение о потере связи читаемо, не перекрывает
  HUD/арену, боевые кнопки визуально отключены;
- `duplicate-controller.png`: конфликт и кнопка явного подключения читаемы,
  не перекрывают HUD/поле; отвергнутая новая вкладка не получает фальшивый
  snapshot;
- `reconnected-spectator.png`: смерть и режим наблюдения обозначены отдельно,
  здоровье 0/15 и отключённые действия видимы;
- `expired-session.png`: завершение сессии, ник и повторный вход читаемы без
  наложений.

## Отдельная Docker/DB-проверка координатора

Дополнительно просмотрен отдельный receipt реальной паузы QA PostgreSQL на
7 секунд для того же source SHA `ab6b3221...`. Это не засчитано как мой
независимый leaf-case count. Зафиксированы generation `3 → 4`, для двух
участников энергия `37 → 40`, refund rows `0 → 1`, premium остался 100,
experience остался 0, повторная загрузка не изменила результат, page errors
нет. Проверка соответствует D-27/D-21: новый владелец отменяет утраченный
матч и возвращает фактически списанную энергию один раз.

## Артефакты

- Полный независимый набор: `/private/tmp/bombers-recovery-final-artifacts/`
- Go unit: `/private/tmp/bombers-recovery-final-artifacts/go-unit.jsonl`
- Go race: `/private/tmp/bombers-recovery-final-artifacts/go-race.jsonl`
- PostgreSQL integration: `/private/tmp/bombers-recovery-final-artifacts/go-pg-integration.jsonl`
- PostgreSQL heartbeat: `/private/tmp/bombers-recovery-final-artifacts/go-pg-heartbeat.jsonl`
- Reviewer probe: `/private/tmp/bombers-recovery-final-artifacts/reviewer_postdamage_test.go`
  и `/private/tmp/bombers-recovery-final-artifacts/reviewer-postdamage.log`
- Web build: `/private/tmp/bombers-recovery-final-artifacts/web-build.log`
- Chrome all log: `/private/tmp/bombers-recovery-final-artifacts/chrome-all.log`
- Восемь Chrome JSON: `/private/tmp/bombers-recovery-final-artifacts/chrome-*-results.json`
- Четыре просмотренных PNG находятся в том же каталоге.
- Docker DB-pause receipt:
  `локальный архив: docs/implementation-reports/lean-pvp/recovery-2026-09-15/docker-db-recovery.json`

## Ограничения вердикта

PASS относится к согласованному этапу recovery поверх принятого playable
среза. Полный прежний прогон 70/71 пакета не выполнялся по явной границе
этапа. Целевая нагрузка ещё не измерялась. `p4` проверяет настоящий touch
input в Chrome portrait/landscape, но физический телефон на этом этапе не
проверялся и таким не заявляется. Рабочий Docker/LIVE этой Sol-проверкой не
обновлялся.
