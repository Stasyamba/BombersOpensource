# Сервер после перехода R0–R7

Проверенная реализация: `9b37898d2637c542851540a29f859d625c6f4055`.
Период работы: 21–22 сентября 2026 года. Финальный образ:
`sha256:b60f04a083f31f3ea1438497a11c52987708db76ac4fbf0e81218be1d0784c36`.

[Независимая итоговая приёмка](final-independent-review.md) — **PASS**.
22 сентября проверенный образ установлен в локальную игру
[127.0.0.1:4303](http://127.0.0.1:4303/). Резервная копия и прежний образ сохранены.

## Архитектура и размер

HTTP/WS и кодеки находятся в `transport`, сценарии и владельцы жизненного цикла —
в `app`, чистый мир и правила — в `game`, SQL и транзакции — в `storage`.
`cmd/playable` явно собирает зависимости. В мире один `Player` на участника;
постоянные зеркала героя/зарядов/снаряжения и их индексная синхронизация удалены.
SQL, сетевые записи, ожидание остановки и сохранение диагностики вынесены
за пределы прохода владельца мира. [Карта кода](../../architecture/server-layers.md) показывает
маршруты добавления предмета, покупки и поля снимка.

Один рабочий сервер, единый [проверочный запуск](../../../tools/servercheck/README.md),
предметные имена файлов и явные владельцы состояния закреплены в
[server/AGENTS.md](../../../server/AGENTS.md). Каталог, схемы БД, ключи операций
и внешний протокол сохранены. Исторические отчёты читаются по указанным в них SHA.

| Измерение | Исходный `f01c861` | Проверенный кандидат |
| --- | ---: | ---: |
| Runtime Go: физические строки | 18 453 | 21 536 |
| Runtime Go: файлы | 52 | 105 |
| Runtime: пакеты / собственные связи импортов | 34 / 89 | 41 / 141 |
| Самый большой runtime-файл | 1 628 | 923 |
| Go-тесты: строки | 33 577 | 36 330 |
| Рукописные инструменты вне runtime: строки | 4 482 | 4 655 |
| Тестовая поддержка: строки | 31 | 122 |
| Генерация: строки | 1 059 | 1 059 |

До (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/architecture-before.json`) и после (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/architecture-after.json`) используют
физические строки с комментариями/пробелами и замыкание импортов `cmd/playable`.
Runtime вырос на **16,7%**: явные контракты слоёв, проекции, управление остановкой
и защита владения имеют стоимость. Самая длинная функция владельца матча
сохранила188 строк; перенос файлов не объявляется сокращением алгоритма.
Упрощение подтверждается устранением параллельных моделей игрока и разделением
владения. Уменьшения общего объёма кода нет.

R6 разделил агрегат мира по назначению без изменения94 объявлений и16 уникальных
импортов: проверка AST (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/r6-world-split-equivalence.json`),
независимый review (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/r6-independent-review.md`). Семантика R5, фазовые проверки,
сохранённое поведение одновременного подбора/бомбы и отдельное исправление
изоляции ошибочного результата описаны в отчёте модели (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/r5-model.md`).

## Функциональная приёмка

Все строки ниже относятся к одному чистому кандидату9b37898.
Полный receipt (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/final-receipt.json`), smoothness receipt (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/final-smoothness-receipt.json`).

| Набор | Результат |
| --- | --- |
| Go unit / те же случаи с race | 991 / 991, PASS |
| Вся tagged-сборка, реальная PostgreSQL | 1227, PASS; 236 дополнительных к ordinary |
| Вся tagged-сборка дополнительно с race | 1227, PASS |
| Go vet/lint, ordinary и tagged | PASS, 0 замечаний |
| govulncheck | 0 достижимых уязвимостей; 1 в required-модуле вне вызываемого кода |
| Web typecheck / build / unit | PASS / PASS / 241 PASS |
| Компоненты в Chrome | 36 PASS |
| 14 игровых Chrome-наборов / API обеих форм пути | 35 / 2 PASS |
| Smoothness | 2 Chrome PASS; архив11→12 после рестарта, байты сохранены, 3 replay |

Нет пропусков обязательных случаев, flaky и глобальных browser errors.
Повторы unit внутри tagged/race не прибавляются к числу уникальных проверок.
L01 с настоящими браузерами входит в tagged и не прибавляется повторно.
Отдельные tagged race (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/final-integration-race.json`) и
vet/lint (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/final-tagged-analysis.json`) также относятся к этому SHA.

Карта тестов (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/final-test-map.json`) сохраняет1967 исходных записей двух наборов;
1189 записей сменили пакет. Разделённая проверка каталога/operation ID связана
с обеими новыми группами. Шесть прежних проверок рассинхронизации зеркал заменены
проверками единственной записи тех же полей с явным обоснованием. Новые проверки
владения и неизменённые13 ручных сценариев/576 сгенерированных наблюдений
сохраняют предметные ожидания.

Первый полный R7 (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/r7-first-attempt.json`) остаётся FAIL: native-клавиша L01
опоздала на32,4ms при допуске25ms. Исправлен планировщик тестового драйвера;
raw timestamps и допуск не менялись. Отдельная проверка исправления (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/l01-scheduler-receipt.json`)
и последующий полный прогон записаны отдельно. Ранее исправленная погрешность
представления100µs и её отрицательные контроли описаны в отчёте R5.

## Время и выделения памяти шага мира

Go1.26.8, Apple M2, darwin/arm64, один CPU,10 повторов по3 секунды для каждого
сценария; последовательность старый→новый→старый без параллельных тяжёлых работ.
Сырые данные (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/benchmark-paired-receipt.json`), benchstat (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/benchmark-comparison.txt`),
фиксированные бюджеты (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/benchmark-budget.json`).

| Сценарий | Время старое→новое, µs | B/op старое→новое | allocs/op старое→новое |
| --- | ---: | ---: | ---: |
| 2P, покой | 6,178→5,473 | 15160→14408 | 61→49 |
| 2P, движение | 8,622→8,110 | 19072→18928 | 96→87 |
| 4P, покой | 8,843→7,520 | 20152→18392 | 91→73 |
| 4P, движение | 13,03→11,94 | 25776→25232 | 150→135 |

В этих четырёх сценариях время сократилось на5,9–15,0%, выделения — на9,4–19,8%.
Обе старые серии статистически не различаются; бюджеты10% времени/5% выделений
не ослаблялись. Идентичность всего server-дерева (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/benchmark-candidate-equivalence.json`)
связывает замер4b3aa3d с финальным9b37898: поздняя правка затронула только
L01-драйвер и документацию.

Отдельный замер отказа (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/benchmark-rejected-comparison.txt`) показывает стоимость
устранения общих ссылок между входом и результатом ошибочного Step: отказ аптечки
при полном здоровье добавляет0,951/1,229µs и9/11 выделений для2P/4P.
Пустой некорректный мир добавляет126ns без выделений. Эти расходы не скрываются
за ускорением успешных шагов; логический результат отказа сохранён.

## Нагрузка и профили

Все12 измерений (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/load-comparison.json`):100 игроков,2/4 настоящих Chrome,
2P/4P,30 секунд наблюдения, seed1, HTTP concurrency2, setup parallel1,
по3 парных повтора. Фактические ограничения одинаковы: Docker8CPU и
8 218 316 800 байт памяти, отдельных CPU/memory caps контейнеров нет.

**9 PASS, 3 FAIL.** Все дуэли прошли. У4P —2/3 PASS старого и1/3 PASS нового
образа; каждый отказ содержит один HTTP429. Игровые проверки, подтверждения
команд, движение, снимки и видимость прошли во всех12 измерениях; неожиданных
WS-закрытий и page errors нет. Эти отказы остаются в результатах.

Единственные production-обработчики429 находятся в неизменённом
`internal/telemetry/http.go`. Отнесение ошибок к его ограничителю основано на
исходниках: probe сохранял код ответа, но не URL. Трёх повторов недостаточно
для вывода об изменении частоты таких ошибок или целевой ёмкости.

| Наблюдаемый диапазон | Старый2P | Новый2P | Старый4P | Новый4P |
| --- | ---: | ---: | ---: | ---: |
| Средний CPU app по прогонам, % | 52,1–55,5 | 52,2–55,6 | 57,9–64,6 | 53,9–61,5 |
| Память контейнера, MiB | 23,1–36,1 | 27,9–34,4 | 26,1–30,1 | 24,4–32,9 |
| p95 подтверждения ввода по прогонам, ms | 49,4–50,7 | 47,3–50,4 | 49,9–53,3 | 48,6–51,9 |

Это описательные диапазоны всех записей, включая FAIL; percentiles разных
прогонов не объединены. Диапазоны перекрываются; общий выигрыш CPU/RAM сервера
не заявлен. Good/bad/unknown и пропуски записаны в JSON. Архивные окна могут
включать подготовку до30-секундного наблюдения; их экспозиция не подменяет
точный знаменатель наблюдения. Отсутствующие начало/хвост не объявлены хорошими.

Профилирование (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/profile-comparison.json`) выполнено отдельными образами:
по одному2P/4P до и после, с CPU/mutex/block/heap/goroutine. Все файлы успешно
декодированы; обе дуэли PASS, оба4P сохраняют FAIL с одним429.

| Снимок профайлера | Старый2P | Новый2P | Старый4P | Новый4P |
| --- | ---: | ---: | ---: | ---: |
| Goroutine | 377 | 477 | 316 | 414 |
| Sampled in-use heap, MiB | 8,05 | 7,02 | 10,57 | 8,03 |
| Средний CPU app, % | 51,21 | 54,09 | 54,90 | 59,46 |

Независимый разбор стеков связал рост ровно с одним terminal-closer на каждый
из100 живых WebSocket: `MatchWebSocketHandler.ServeHTTP.func1`. Он ожидает terminal
или `connection.Done`; обработчик закрывает соединение и дожидается writer/closer.
Рост ограничен числом живых соединений. Разница4P на98 вместо100 связана с двумя
временными стеками только в старом снимке: ожиданием `tryLobbyLock` и read-only
транзакцией; архитектурная прибавка —100 closer. Точный объём памяти их стеков не измерен.
Один снимок с профайлером не доказывает утечку или снижение постоянной памяти.
Сравнение с тремя обычными прогонами включает системный разброс и не выделяет
чистые накладные расходы профайлера; в старых прогонах наблюдаемый CPU даже ниже.
Block-профиль в основном отражает суммарное ожидание `select` всех goroutine,
а не остановку мира на соответствующее число секунд.

## Совместимость данных и установка

Свежий dump и восстановление (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/final-restore.json`):178989 байт,
SHA256 `3f57e69ff95c4bcb87f57815becd85001a3d4b0d6154bc39478584faa042e083`.
Все20 таблиц копии совпали с рабочей БД. Сохраняются72 профиля,216 кошельков,
144 записи персонажей,72 энергии,106 сеансов,406 операций,44 матча,
93 участника и366 outbox-событий, из них357 без ACK, а также все остальные
журналы/резервы/каталог и5 прежних `playable_profiles`. Активных матчей/сеансов нет.

Репетиция (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/final-rehearsal.json`) проверила кандидат→прежний рабочий образ→кандидат
на этой копии. Все19 таблиц пользовательских и служебных фактов сохранились;
менялся только `runtime_control`, поколения151/152/153. Три остановки штатные.
Старый receipt (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/final-retained-operation.json`) повторён дважды на другой копии
того же dump: текущий герой/экономика не изменились, другой запрос с тем же ID
дал409. Прочитаны старый итог на2 участников и10 уведомлений.

Процедура установки привязана к проверенным байтам четырёх helpers (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/install-helpers-manifest.json`)
и независимому review (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/install-script-review.md`). Она повторно проверяет свежие
факты, отсутствие игроков, образ и полный PASS; после контролируемой остановки
ещё раз сверяет данные до старта кандидата. Откат возвращает прежний код,
проверяет здоровье/данные/поколение и никогда не восстанавливает старый dump
поверх новых операций. Первоначальные пробелы процедуры и их исправления
сохранены в первом review (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/install-script-initial-review.md`).

Установка (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/live-install.json`) выполнена без пересборки принятого образа.
Старый процесс завершился штатно; после старта совпали все19 сохраняемых таблиц,
владение перешло к поколению151. На рабочем адресе прошла проверка свежим Chrome (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/live-browser.json`): экран входа,
health и каталог, без входа в профиль и изменяющих запросов. Снимок страницы (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/live-login.png`)
осмотрен; повторная сверка (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/live-preservation.json`) подтвердила неизменность всех
таблиц после браузера. Первый локальный smoke (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/live-browser-initial-failure.json`)
ошибочно счёл ожидаемый401 анонимного `/c/{UUID}/api/state` посторонней ошибкой;
классификатор исправлен для обеих действующих форм пути, исходный FAIL сохранён.
Образ отката: `bombers-playable-app:pre-server-refactor-20260921`
(`sha256:b211fef4a4039e0b92f85534308cd27e80125c73f5884106f3b9df6ad70375da`).
Первоначальный отказ автоматической проверки разрешений не запускал команду;
после подтверждения loopback-only адреса и объёма одобренного R7 действие
прошло повторную проверку. Публичный внешний сервис не развёртывался.

После завершения удалена собственная временная PostgreSQL64985 (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/server-refactor-2026-09-21/final-owned-cleanup.json`)
с восстановленными тестовыми копиями; проверенный dump и исходные доказательства
сохранены локально. Рабочая PostgreSQL53665 не останавливалась. Полный runner,
нагрузочные и профильные Compose-проекты также удалили свои временные ресурсы.

Внешний запуск, production SLO/ёмкость, физический телефон и чат не принимались.
Статусы старых спецификаций не повышались по факту рефакторинга.
