# Запуск и разработка Bombasters

## Первый запуск на новой базе

Нужны Docker с Docker Compose, Git и `openssl`. Команды выполняются
из корня репозитория. Go и Node на хосте для Docker-запуска не нужны.
Используйте новую пустую БД, уникальное имя Compose project и отдельный env:
эти команды не являются обновлением или откатом существующей установки.
`scripts/playable up` сам не выполняет обязательную offline-активацию.

Создайте новый env с правами 600. `noclobber` откажется перезаписывать
существующий файл. Выберите свободное имя project; порт0 назначает свободный
localhost-порт автоматически. Чтобы закрепить порт, замените0 свободным номером.
Каталог включает точные Basic/A/B; секреты генерируются на вашем компьютере.

```sh
umask 077
mkdir -p .local
(set -o noclobber; cat > .local/development.env <<ENV
COMPOSE_PROJECT_NAME=bombasters-dev
BOMBERS_MANAGED_DB=1
BOMBERS_BIND=127.0.0.1
BOMBERS_PORT=0
BOMBERS_COOKIE_SECURE=false
POSTGRES_PASSWORD=$(openssl rand -hex 24)
DATABASE_URL=
BOMBERS_DATABASE_CONTAINER=
BOMBERS_NPM_CA_FILE=
BOMBERS_DIAGNOSTICS_TOKEN=$(openssl rand -hex 24)
BOMBERS_BOTS_CONTROL_TOKEN=$(openssl rand -hex 32)
BOMBERS_BOTS_GAME_TOKEN=$(openssl rand -hex 32)
BOMBERS_BOT_CATALOG=/app/content/bot-models/catalog.json
ENV
)
```

Если npm требует корпоративный CA, до сборки укажите путь к вашему
сертификату в `BOMBERS_NPM_CA_FILE`; Docker передаёт его как build secret.
Соберите закреплённые Go 1.26.12, Node 22.20.0 и npm 10.9.3, затем поднимите только БД:

```sh
compose=(docker compose --env-file .local/development.env -f deploy/compose.yml)
"${compose[@]}" build app bots
"${compose[@]}" --profile managed-db up -d --wait db
"${compose[@]}" run --rm --no-deps --entrypoint /usr/local/bin/bombers-entrypoint app schema-only
"${compose[@]}" run --rm --no-deps --entrypoint /usr/local/bin/offline-activate app --inspect
```

Для новой базы inspect должен показать `interval_seconds:60`, `revision:0`,
`active_slots:0`, `named_pool_activated:false` и SHA256 пустого списка
`e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`.
Если значения другие, остановитесь: это не ожидаемая новая база.
Только при этих значениях выполните guarded-активацию и старт:

```sh
"${compose[@]}" run --rm --no-deps --entrypoint /usr/local/bin/offline-activate app \
  --interval 180 --expected-revision 0 --retire-old-pool \
  --expected-slot-sha256 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
"${compose[@]}" up -d --no-build --wait app bots
"${compose[@]}" port app 18102
```

Откройте `http://` с адресом последней команды. Приложение допускает игроков
только после energy180/activation-проверки и создания всех306 именованных ботов.
Обычные профили, энергия, предметы и результаты сохраняются; стартер ботам
повторно не выдаётся. Env/секреты исключены из Git, БД и телеметрия — в volumes.
При первом создании пула внешность распределяется поровну между Джо и R2-D3,
у каждого из которых четыре расцветки.

## Игра и повторный запуск

Войдите по нику. «Быстрая игра» запускает поиск без ручной готовности.
Цель — четыре участника; отдельный сервис последовательно добавляет ботов.
Возможен старт с двумя или тремя участниками. Комнаты друзей существуют
отдельно, боты в них не входят. Нажмите «Пригласить» рядом со свободным местом, чтобы скопировать ссылку
на комнату. Гость без сессии войдёт по нику и сможет занять свободное место.

WASD или стрелки — движение, пробел — бомба, X — выбранный предмет;
на телефоне доступны сенсорные кнопки. В магазине выбирается один тип предмета
или none, приобретённый запас сохраняется между матчами. Вход стоит3 энергии,
бесплатная энергия восстанавливается по1 за180 секунд до предела40.
Первые пять начавшихся quick-матчей сохраняют Basic override.

После успешной первой активации используйте тот же env для управления:

```sh
BOMBERS_ENV_FILE=.local/development.env ./scripts/playable status
BOMBERS_ENV_FILE=.local/development.env ./scripts/playable logs
BOMBERS_ENV_FILE=.local/development.env ./scripts/playable stop
BOMBERS_ENV_FILE=.local/development.env ./scripts/playable up
```

`stop` сохраняет базу. Повторный `up` собирает текущий код и сохраняет прогресс;
не выполняйте им произвольный rebuild другой проверенной установки.
Fresh-активацию с revision0 повторно не запускайте. Для второй установки
создайте новый env с другим Compose project; относительный путь env разрешается
от текущего каталога, поэтому команды выполняются из корня репозитория.

Параметры подбора в env:

| Параметр | По умолчанию | Назначение |
| --- | --- | --- |
| `BOMBERS_QUICK_FIRST_BOT_DELAY` | `5s` | Ожидание первого бота |
| `BOMBERS_QUICK_NEXT_BOT_INTERVAL` | `5s` | Следующий бот |
| `BOMBERS_QUICK_FALLBACK_WAIT` | `20s` | Допуск старта с 2–3 участниками |
| `BOMBERS_BOT_POOL_SIZE` | `306` | Полный именованный пул |
| `BOMBERS_BOTS_CAPACITY` | `32` | Одновременные bot-клиенты |

Это начальная конфигурация, не измеренная production-ёмкость. Размер
именованного пула должен оставаться 306. У app есть доступ к PostgreSQL;
сервис bots получает только адрес игры и собственные служебные ключи.
Публичный сервер по умолчанию использует общий реестр профилей с входом по нику.

## Статические сборки для площадок

```sh
npm ci --prefix web
BOMBERS_PLATFORM=web npm --prefix web run build -- --outDir ../.local/distribution/web
BOMBERS_PLATFORM=hosted npm --prefix web run build -- --outDir ../.local/distribution/hosted
```

Цель `web` использует вход по нику и отключённые покупки за деньги. Для
`hosted` страница площадки предоставляет [мост BombastersHostV1](src/distribution/hosted.ts),
а сервер регистрирует [проверяющие адаптеры](../server/internal/app/distribution.go).
`BOMBERS_AUTH_PROVIDER` и `BOMBERS_PAYMENTS_PROVIDER` позволяют отдельно выбрать
адаптеры из [реестра сборки](build/distribution.ts). Например, `hosted` с
`BOMBERS_PAYMENTS_PROVIDER=disabled` оставляет вход через хост и выключает checkout.
Секреты проверяющих адаптеров задаются в серверном окружении.

Для совместной игры направляйте `/c/` (включая WebSocket upgrade), `/api/` и
`/healthz` с каждого origin в общий сервер, сохраняя исходные `Host`, `Origin`
и путь. На HTTPS включите `BOMBERS_COOKIE_SECURE=true`. Внешний вход и checkout
проверяйте в среде целевой площадки.

Миграция 15 добавляет внешние идентификаторы. Серверный реестр провайдеров
по умолчанию пуст. После регистрации адаптера входа можно отключить вход
по нику через `BOMBERS_LEGACY_NICKNAME_LOGIN=false`.

## Проверки исходников

Для разработки на хосте установите Go 1.26.12, Node 22.20.0 и npm 10.9.3.
Зависимости закреплены в `server/go.mod`, `server/go.sum` и `web/package-lock.json`.
Из корня:

```sh
npm ci --prefix web
npm --prefix web run build
npm --prefix web run test:unit
(cd server && go test ./...)
(cd server && go build ./cmd/playable ./cmd/bots ./cmd/offline-activate)
```

Интеграционные тесты требуют отдельной тестовой PostgreSQL и миграций;
не направляйте их на рабочую базу. [Сервер](../server/README.md) и
[полный runner](../tools/servercheck/README.md) описывают окружение.
Для изменений клиента/сервера обязателен
[gate плавности](../tools/smoothness/README.md):

```sh
python3 tools/smoothness/gate.py --output .local/smoothness-run-001
```

Gate использует отдельные ресурсы; папка результата должна быть новой.
Исторические PASS относятся к указанным в них версиям, а не к новому запуску.
Архивные reference-клиенты и соседние рабочие копии для сборки не нужны.
