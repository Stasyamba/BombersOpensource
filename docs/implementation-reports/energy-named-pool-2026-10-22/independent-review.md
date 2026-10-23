# Независимое review: energy180 / named306

22.10.2026. Роль: независимый GPT-6.1 Sol, запрошенный effort `xhigh`
(энергетические состояния, миграция, ownership и retry). Ревьюер реализацию
не исправлял и дочерних агентов не создавал. Opus пропущен пользователем для
этого блока; Sonnet не использовался.

Проверены:

- Runtime SOURCE `b23195c1f402c86811d652c7616c83bcc099dff2` относительно exact
  `195b86c468dac879a8eb985c7e8e9b8f202d888b`.
- Дельта install descriptor `05047c21a4dccce6018ededb34a15bc60bfbeec9`.
- Дельта fencing `fc2202428a2091db116c71ba9874fa65754e4814`:
  материальная активация повышает generation и завершает старые sessions
  в той же транзакции; no-op этого не повторяет.
- Адресная доработка обоих замечаний и финальный clean SOURCE
  `667f703f7b411691c50f7eea195fa6d4c8f93509`. Неизменённая часть b231/05047
  перенесена после проверки точной дельты; drifting HEAD не подменял кандидата.
- Адресная дельта до clean SOURCE
  `3c2a9a26e7dea4e77f3f0a3f5fa51ba077640f36`: только явное игнорирование
  результата `fmt.Fprintf` в SHA256 hash writer. `hash.Hash.Write` не возвращает
  ошибку; формат/байты digest не изменились. Предыдущий SOURCE PASS перенесён.

Итог после финальной адресной проверки: **SOURCE / RUNTIME / INSTALL CANDIDATE
PASS на3c2a9a26**, открытых blockers не осталось. Код после source PASS не менялся.
Пользователь разрешил Docker/остановку и обновление. Автор может устанавливать
точный пакет ниже после CODE INSTALL координатора; live-установка ещё не
выполнена и этим отчётом не объявляется выполненной.

## Закрытые замечания и адресная повторная проверка

1. **P2 — admission обходит обязательный bootstrap306 при отключённом executor.**
   `server/cmd/playable/runtime.go:189–197` в b231 вызывает
   `ProvisionNamedBots` только при `botDispatcher != nil`. Пустой
   `BOMBERS_BOTS_URL` поддержан в строках98–108; после успешного retirement
   `RequireActive` проверяет marker, но не полноту slots. Поэтому такой запуск
   открывает human admission с0/частью manifest-профилей. Человек может занять
   ещё свободное manifest-имя, после чего обычный bootstrap с executor будет
   останавливаться на коллизии. Минимальная правка: provision/validate всех306
   до admission независимо от dispatcher либо отказ такого запуска до
   завершённого manifest. Нужен regression для отсутствующего BotsURL.
   **Исправлено в667f:** ProvisionNamedBots и проверка размера выполняются
   безусловно до создания/публикации admission. Новый PG regression использует
   настоящий newGeneration без BotsURL, прерывает bootstrap на129, требует
   отказа при128, затем проверяет306/6L4 и сохранение gold17. По исходникам
   и compile PASS; реальное исполнение этого PG regression теперь PASS
   в авторском `pg-targeted-001.log` (3.91с).

2. **P2 — offline/schema commands могут подменить отсутствующий pinned image
   автоматической сборкой.** `deploy/energy-named-pool/prepare.py:47–64`
   в05047 задаёт `image`, сохраняя наследуемый `build` из compose; helper и
   schema используют `compose run` без запрета pull/build. При отсутствии
   проверенного local image команда может получить/построить другой образ
   из текущего checkout прежде, чем защищённый `start --no-build --pull never`
   будет вызван. Минимальная правка: убрать `build` в deployment overrides,
   запретить pull для всех run и явно отказать при отсутствии exact local
   image. Семантика image+build подтверждена
   [официальной Compose Build Specification](https://docs.docker.com/reference/compose-file/build/#using-build-and-image).
   **Исправлено в667f:** оба overrides удаляют build через `!reset null`,
   задают `pull_policy: never`; все run содержат `--pull never`, starts —
   `--no-build --pull never`. Перед каждым из семи действий preflight сравнивает
   все четыре exact local image IDs и отказывает до compose при отсутствии
   или несовпадении. Независимо исполненный fake-Docker regression всех семи
   действий — PASS, ни compose/stop/run/build/pull не вызваны. Проверка реальных
   images и полного обратного пути завершена в финальном runtime review ниже.
   Отдельно проверен авторский
   результат реального локального Compose config merge: build отсутствует у
   app/bots, обе pull_policy=never, pool306. Синтаксис `!reset` принимается
   установленным Compose; этот config check не запускал контейнеры.

## Проверки и границы

- Независимый local `go test -count=1` и `go test -race -count=1` для
  `internal/energy`, `internal/botpool`, `internal/app/session` — PASS.
- Независимый `TestEnergyRecoveryProjectionUsesMaterializedServerClock`
  в `internal/transport` — PASS.
- На exact667f независимые integration compile без исполнения
  (`go test -tags=integration -run '^$' ./cmd/playable`), vet playable/offline
  и package missing-image regression — PASS. Эти проверки не подключались к PG.
- Полный локальный transport/playable run этого ревьюера не выполнен:
  sandbox запрещает bind локального TCP-порта. Это ограничение среды,
  а не обнаруженная регрессия. Использован отдельный writable GOCACHE.
- Авторский `.local/energy-named-pool/go-race.log` проверен: полный
  `go test -race -count=1 ./internal/... ./cmd/playable ./cmd/offline-activate`
  отмечен PASS. Это авторское доказательство, не повторный запуск ревьюера.
- Проверен авторский `.local/energy-named-pool/pg-targeted-001.log`:
  реальные `TestIntegrationNamedPoolActivationLifecycle` (4.49с),
  `TestIntegrationNamedPoolActivationCollisionAndIdleRollback` (0.47с),
  `TestIntegrationNamedPoolCompletesBeforeAdmissionWithoutDispatcher` (3.91с)
  — PASS, ни SKIP, ни FAIL нет. По сообщению автора/координатора запуск
  выполнен на667f в новой изолированной PG. Лог подтверждает named lifecycle,
  точный replay, stale/reverse/forward helper, human collision, owner/reserve
  guards и настоящее восстановление interrupted bootstrap до306. Это не
  доказательство исполнения exact195b image или реальной потери ответа COMMIT.
- SHA256 runtime names.json точно совпадает с принятым306-файлом:
  `fc4b28e69f1161db5d53707b0f792c3a40de09c9cd1c2cc66fd419ba48870b34`.
  Exact195b rollback image IDs совпадают с сохранённым current.json195b.
- По исходникам проверены integer-microsecond conversion/cap/surplus,
  revision/replay/stale guard, retirement marker и сохранение FK-строк,
  manifest-only resolve-before-create, human collision, starter только при
  FirstLogin, слот306 и отдельная execution capacity32, фактический suffix.
- Ревьюер Docker/PG/live4303, `bombers-playable`, существующие DB/volumes
  и previews не изменял и общий стенд не занимал. После прямого разрешения
  пользователя автор остановил app/bots и выполняет разрешённую изолированную
  проверку. Прежний Docker approval block снят, повторное разрешение не нужно.
  Готовые runtime evidence и install package проверены адресно ниже; исходный
  код повторно не ревьюился, новая матрица прогонов не добавлялась.

## Финальная runtime-проверка и пакет установки

Проверены сохранённые артефакты автора в
`../feat-energy-named-pool/.local/energy-named-pool/`, включая исходные логи,
снимки, harness и скриншоты. Ревьюер самостоятельно сопоставил fingerprints,
source/image IDs и команды из двух пакетов; повторные runtime-прогоны не выполнял.

- `smoothness-3c2a9a26-001/receipt.json`: точный clean SHA3c2a9a26, **24/24**
  успешных шагов без timeout, **2 Chrome cases**, race/vet/Web unit, restart,
  сохранность архивов, три trace replay и cleanup — PASS. Это development gate,
  а не принятие production SLO.
- `unknown-commit-proxy.json`, клиентский stderr, inspect и exact-retry:
  loopback proxy действительно отбрасывает PostgreSQL `CommandComplete(COMMIT)`
  после durable commit. Реальный helper возвращает unknown; inspect показывает
  policy180/revision1 и retirement marker, точный retry — no-op без второго
  перехода. Исходный harness проверен; это не подмена ошибки mock-ответом.
- Exact195b/schema13 с завершённой synthetic human history → schema14:
  `runtime-human-before.json` / `runtime-human-after-activation.json` имеют
  одинаковые human identity/progress, wallets/items/characters и history hashes.
  Manifest:306/0mismatch,300L1+6L4,100L1+2L4 каждого Basic/A/B,24 архивных;
  cap нормализован до40, купленный избыток45 сохранён. Retry активации — no-op.
- `runtime-candidate-quick.json` и оба PNG: настоящий ordinary quick в Полях
  и Замке с отдельным cmd/bots, по три движущихся внешних бота; уровни1 и4,
  фактические Basic/A/B, видимые соседние метки `[Bs]`/`[A]`/`[B]` — PASS.
  Castle human L4 и energy boundary values являются явными synthetic fixtures.
- `runtime-candidate-fresh.json` **остаётся исходным harness FAIL**: ошибочное
  ожидание4 DOM heroes при допустимом fallback3. `fresh-first5-frozen-proof.json`
  фиксирует3 participants и actual Basic у slots4/5; slot5 — nominal A в manifest.
  Это подтверждает сохранение first5 override по тому же матчу. Решение в
  `fresh-first5-resolution.json` обосновано принятыми правилами2–4; ошибочный
  тест не переименован в PASS, дополнительный матч для замены не запускался.
- `runtime-rollback-195b.log`, exact195b image IDs/startup log и
  `runtime-old-compat.json`: reverse180→60/revision2, текущая schema14,
  exact195b healthy, публичное чтение60000ms и настоящий Ready/reserve3 с
  последующим release — PASS. Forward вернул policy180/revision3 и180000ms.
- Сопоставлены `runtime-played-before-reverse.json` / `...after-forward.json`:
  все306 identity/progress/wallet/item fingerprints совпадают; active306,
  archived24, played11 сохранены. Все прежние match/participant row hashes
  присутствуют неизменными после forward; отдельная новая Ready/cancel-запись
  не выдаётся за повреждение истории.333 profiles имеют333 уникальных
  `profile.created`, дубликатов0; kind `profile.create` также включает known login
  и поэтому его345 операций не являются345 созданными профилями.

**Принятый install package:**
`../feat-energy-named-pool/.local/energy-named-pool/live-install-packet-3c2a9a26/descriptor.json`.
Source `3c2a9a26e7dea4e77f3f0a3f5fa51ba077640f36`, schema14, candidate pool306;
rollback exact195b/pool24 без schema-down и без возврата архивных ботов.

- Candidate app: `sha256:2215ee357946f90527825d49c7e8169d4366c3d5fb0afa7ef6f3dcfb9bb5142b`.
- Candidate bots: `sha256:d7c027b25ce0f01d8e6d5038b687b277a92ce8e17d29b0e178e23349307cacff`.
- Rollback app: `sha256:3f81f8eab3113134d7e5febc663ec33a48be57849beea71b741df40a94fcd0ae`.
- Rollback bots: `sha256:268c12e83b4b409cbceb1fa2678d1214b701308150c9e7b0f4f2f06bf5884f95`.

Candidate IDs совпадают с full gate, фактическим runtime после forward и
descriptor. Все10 исполняемых/Compose файлов live-пакета побайтно совпадают с
проверенным isolated-пакетом после нормализации только project/env-file path/
package path. Project live-пакета — `bombers-playable`; scripts не содержат
down/удаления volumes, preflight не допускает fallback build/pull. Private env
файлы ревьюер не читал и не печатал. Существующие DB/telemetry volumes и protected
previews не являются тестовыми ресурсами и не переключаются этими проверками.

Ограничения приняты и не скрыты: аварийный exact195b/pool24 временно не имеет
Castle bots (L4slots301–306 остаются в БД);10 прежних baseline lint findings
не относятся к новой дельте; runtime fixtures синтетические. На момент review
live4303 app/bots остановлены по разрешению пользователя, live DB остаётся
schema13; post-install health/read-only preservation и обычный quick выполняются
после установки принятого exact пакета. Эти ограничения не блокируют CODE INSTALL.
