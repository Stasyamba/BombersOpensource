# Reference: версии, карта исходников и ограничения

Пути к архивам ниже указаны относительно этого документа.

## Проверенные версии reference

Проверено **2026-09-08, Europe/Moscow** прямым `git ls-remote --symref origin` для каждого клона и сравнением с локальными `HEAD`, `origin/master` и состоянием рабочего дерева. На GitHub каждый из четырёх репозиториев объявлял `HEAD -> refs/heads/master`; других веток и тегов в ответах не было. Во всех четырёх клонах дерево чистое, история полная (`is-shallow-repository=false`), отставание и опережение `master` — 0/0. Первые три копии уже были актуальны; `Bombers-Server` добавлен отдельным клоном.

| Клон относительно этого репозитория | GitHub | Полный SHA локального и удалённого `master` | Дата коммита | Коммитов / файлов под Git |
| --- | --- | --- | --- | --- |
| `../../reference/Bombers---development/` | [Bombers---development](https://github.com/stasyamba/Bombers---development) | `dac8654a9956475cfb3ac9b8464e8a67374f619a` | 2010-12-15 | 17 / 470 |
| `../../reference/Bombers-Client/` | [Bombers-Client](https://github.com/stasyamba/Bombers-Client) | `aec8d65b59c5e2fbc2265d3e67547cbcfbbe446e` | 2011-06-08 | 160 / 829 |
| `../../reference/Bombers-Client-New/` | [Bombers-Client-New](https://github.com/stasyamba/Bombers-Client-New) | `e4ac8519f332fec311d887f693e719fd3d595c03` | 2011-08-19 | 312 / 1071 |
| `../../reference/Bombers-Server/` | [Bombers-Server](https://github.com/Stasyamba/Bombers-Server) | `b76c63aa6e4ab18d7fbfa73b3f4a64305b36d829` | 2011-12-10 | 31 / 73 |

Совпадение с GitHub означает актуальность копии на дату проверки. Работоспособность старого приложения, доступность серверов и полнота внешнего контента этой проверкой не установлены.

## Приоритет источников

1. **`Bombers-Server` + `Bombers-Client-New` — основная пара позднего мультиплеера.** Сервер содержит 71 Java-файл: расширения SmartFoxServer 2X для диспетчера и комнаты, движение и столкновения, урон, объекты, групповые взрывы, профили, экономику и выдачу наград за миссии. Клиент — ActionScript 3 / Flex MXML: представление, управление, сетевые сообщения и ресурсы. Начинай с [аудита соответствия](client-server-audit.md), а не с предположения о полном совпадении версий.
2. **`Bombers-Client-New` — основной источник локальной симуляции квестов, монстров и интерфейса.** Квестовый бой считается на клиенте; найденный сервер принимает старт/результат миссии и начисляет награды, но не воспроизводит её покадровую симуляцию. Регулярный матч и квест имеют разные менеджеры — проверяй режим конкретного метода.
3. **`Bombers-Client` — дополнительный источник и материал для сравнения.** Аналогичная структура `src/engine/`, `src/components/`, `src/assets/`, срез июня 2011 года. При сравнении файлов под Git по одинаковым путям с `Bombers-Client-New`: 285 совпадают по blob, 340 отличаются, 204 пути есть только в `Bombers-Client`, 446 — только в `Bombers-Client-New`. Этот клиент не является готовой парой к декабрьскому серверу: в `game.IDC` отсутствуют координаты, нет обработки `game.MultiDOAct` и поздних ID объектов.
4. **`Bombers---development` — ранняя самостоятельная пара, декабрь 2010.** Клиент: `Client/Bombers/src/theGame/`; сервер: `Server/Bombers/src/com/vensella/bombers/` (26 Java-файлов). Имена 7 запросов и 11 ответов совпадают внутри этой пары, но это другая модель игры и другой протокол. Не смешивай её параметры с поздним мультиплеером.

У четырёх локальных историй попарно **нет общих SHA коммитов**. Это самостоятельные репозитории; отношение Git-предок/потомок между их `HEAD` не подтверждается. Сопоставляй реализации по файлам и поведению. Не откатывай сервер к августовскому коммиту только ради близкой даты: ID объектов, нужные последнему клиенту, появились в серверном `b76c63a` после `46c71b3`.

## Карта основного клиента

Все пути в этой таблице относительны к **`../../reference/Bombers-Client-New/src/`**. Названия `bombss`, `explosionss`, `expirance`, `enviroment` в архиве действительно написаны так.

| Что исследуем | Точки входа |
| --- | --- |
| Запуск и состояние приложения | `Bombers.mxml`, `Context.as`, `Settings.as`, `appmodel/ApplicationModel.as`, `components/ApplicationView.mxml` |
| Создание игры и переходы лобби/матч/квест | `engine/model/GameModel.as`, `engine/games/GameBuilder.as`, `engine/games/GameBase.as`, `engine/games/regular/RegularGame.as`, `engine/games/quest/QuestGame.as` |
| Игровой цикл и события | `components/pages/game/GameView.mxml`, `engine/EngineContext.as`, `engine/model/signals/`, `engine/model/managers/regular/`, `engine/model/managers/quest/` |
| Движение, координаты и столкновения | `engine/bombers/mapInfo/MapCoords.as`, `engine/bombers/PlayerBomber.as`, `engine/bombers/EnemyBomber.as`, `engine/bombers/QuestPlayerBomber.as`, `engine/model/managers/PlayerManagerBase.as` |
| Карта, клетки, препятствия и объекты | `engine/maps/MapBase.as`, `engine/maps/Map.as`, `engine/maps/QuestMap.as`, `engine/maps/builders/`, `engine/maps/mapBlocks/`, `engine/maps/mapObjects/`, `engine/maps/bigObjects/` |
| Бомбы, взрывы и оружие | `engine/bombss/BombBase.as`, `engine/bombss/`, `engine/explosionss/RegularExplosion.as`, `engine/explosionss/`, `engine/weapons/`, `engine/model/explosionss/ExplosionType.as` |
| Квесты, цели, медали и поведение монстров | `engine/games/quest/EngineQuestObject.as`, `engine/games/quest/goals/`, `engine/games/quest/medals/`, `engine/games/quest/monsters/walking/`, `engine/games/quest/spawns/` |
| Сетевые команды и разбор ответов | `engine/model/gameServer/GameServer.as` — подкласс `SmartFox`, отправка `ExtensionRequest`, обработчик `onExtensionResponse` |
| Интерфейс и прогресс игрока | `components/pages/game/`, `components/pages/quest/`, `components/pages/world/`, `components/pages/global/`, `components/common/items/`, `components/common/resources/`, `components/common/quests/`, `skins/` |
| Данные карт, квестов и персонажей | `engine/data/Consts.as`, `engine/data/location1/maps/`, `engine/data/quests/`, `engine/data/bombers/bombers.xml`, `engine/data/monsters/monsters.xml` |
| Графика, звук и загрузка контента | `assets/`, `engine/content/`, `engine/content/CommonContent.as`, `engine/content/files.xml`, `engine/imagesService/ImageService.as`, `loading/BombersContentLoader.as`, `loading/SoundManager.as` |
| Существующие примеры тестов | `tests/map/CoordsTest.as`, `tests/map/CoordsTests.as`, `tests/UnicodeToPostIdEncoderTest.as`, `tests/EncoderTests.as` — старые FlexUnit-тесты |

Подтверждённые опорные детали:

- `Consts.as`: регулярная карта 17 × 11 клеток, клетка 40 px, внутренние смещения координат от −20 включительно до +20 исключительно. Размеры квестовых карт читаются из XML и могут отличаться.
- `GameView.mxml`, `onEnterFrame`: вычисляет прошедшее время через `getTimer()` и передаёт миллисекунды в `EngineContext.frameEntered`. `RegularGame` подписывает движение и проверки взрывов/объектов на этот сигнал. В `Bombers.mxml` задано `frameRate="30"`; константа `MOVE_TIMER_DELAY=40` сама по себе не доказывает фиксированный шаг симуляции.
- `MapBase.as`: индекс клетки `y * width + x`. `MapCoords.as` содержит переходы между клетками, смещения и проверки возможности движения.
- `BombBase.as`: бомба — динамический объект клетки; при активации создаёт взрыв и помещает его в `explosionExchangeBuffer`. `RegularExplosion.as` распространяет взрыв в четыре стороны с учётом мощности и свойств клеток.
- `GameBuilder.makeQuest` собирает карту, игрока, монстров, объекты и цели из XML. Для примеров данных смотри `engine/data/quests/sample.xml` и `engine/data/location1/maps/map1.xml`.

## Карта основного сервера и контракт

Все пути ниже относительны к **`../../reference/Bombers-Server/src/com/vensella/bombers/`**:

| Что исследуем | Точки входа |
| --- | --- |
| Зона, логин, создание и поиск комнаты | `dispatcher/BombersDispatcher.java`, `dispatcher/eventHandlers/` |
| Лобби, матч, готовность, очереди, движение, смерть, результаты | `game/BombersGame.java`, `dispatcher/GameEvent.java`, `game/eventHandlers/` |
| Координаты, коллизии, контакт с уроном и объектами | `game/mapObjects/DynamicGameMap.java`, `game/PlayerGameProfile.java` |
| Параметры персонажей | `game/PlayerGameProfile.java`, `game/Bombers.java`; старый `game/UserGameParams.java` не задаёт параметры позднего матча |
| Оружие, бомбы, групповые взрывы, разрушение | `game/WeaponsManager.java`, `game/weapons/`, `game/WeaponActivateEvent.java`, `game/DamageObject.java` |
| ID объектов, бонусы, стены, шипы, лава | `game/DynamicObject.java`, `game/DynamicObjectManager.java`, `game/dynamicObjects/` |
| Загрузка и выбор карт | `dispatcher/MapManager.java`, `game/mapObjects/DynamicGameMap.java` |
| Профиль, цены, уровни, коллекции, миссии | `dispatcher/PlayerProfile.java`, `dispatcher/PricelistManager.java`, `dispatcher/InterfaceManager.java`, `dispatcher/Reward.java` |
| Сохранение, ресурсы, рекорды | `dispatcher/DBQueryManager.java`, `dispatcher/MoneyManager.java`, `dispatcher/RecordsManager.java` |

Опорный контракт поздней пары: `game.IDC` передаёт `x`, `y` как `int` в тысячных пикселя и `dir`; `M` возвращает массивы `ID/CX/CY` в порядке стартовых профилей; `game.AW` читает тип `game.AW.f.t`, клетку сервер получает из позиции игрока. `game.DOAdd`, `game.DOAct` и `game.MultiDOAct` используют ID объектов; `destroyList` различает статические клетки и динамические ID. Точные поля, ссылки на строки, границы доверия и расхождения — в [аудите](client-server-audit.md).

Для мультиплеера сервер — исходная точка по урону, активации объектов и результатам. Клиент предсказывает собственное движение; сервер принимает его координаты после проверки границ, а применение серверной коррекции у своего персонажа закомментировано. Это не полностью авторитетная серверная физика. Отключённые клиентские `sendPlayerDamaged` и `sendActivateDynamicObject` согласуются с переносом этих решений на сервер; сами по себе они не означают потерянную реализацию.

Известные расхождения нельзя переносить без явного решения: бонус скорости +5 у клиента против +0,05 у сервера; очистка ящика динамитом через 2000 против 1500 мс; лишний возврат обычного заряда при серверном взрыве динамита; луч за смертельной стеной; неполная обработка отказа запуска миссии. Атомная бомба и бомба-ящик в серверном `WeaponsManager` отключены. Подробности и сценарии проверки находятся в аудите.

## Границы восстановленной реализации

**Загрузка внешнего контента встроена в клиент.** `loading/BombersContentLoader.as` запрашивает XML, графику и звук по историческим адресам `http://46.182.31.151/vp/...`. `GameServer.useDefaultLocalServerConfig()` выбирает `46.182.31.151` либо `cs1.vensella.ru`, порт 9933, зону `bombers`. Доступность этих адресов не проверялась; наличие локальных XML/PNG/SWF не означает автономного запуска. При восстановлении контента сопоставляй манифесты и загрузчик с реально имеющимися файлами.

**Квесты и данные требуют отдельного сопоставления.** `GameModel.tryCreateQuest` вызывает `questGameCreated.dispatch(questId, 666)` как имитацию создания, при этом `interface.missions.start/submitResult` действительно существуют на обеих сторонах. Карты и прайс-лист Java-сервер также загружает по историческим HTTP-адресам. В его клоне нет конфигурации SmartFoxServer, Java-зависимостей, XML-карт/цен или DDL базы. Локальные клиентские XML — доступные образцы, не подтверждённый полный набор данных действовавшего сервера.

## Исследование и повторная проверка

Reference содержат Flex/Flash IDE-файлы, SWC и FlexUnit-тесты, но не готовую
воспроизводимую сборку. Точный SDK и запуск старого приложения не проверены.
Наличие локальных ресурсов не доказывает доступность внешнего контента.

Из корня рабочего репозитория:

```sh
python3 tools/audit_reference_protocol.py
python3 tools/audit_reference_protocol.py --json
```

Скрипт читает reference, исключает комментарии и показывает SHA, команды и
строки источников. Типы полей, порядок событий и запуск он не проверяет.
При переносе поведения сначала читай спецификацию и решения, затем конкретные
методы основной пары. Устанавливай, кто вычисляет результат и кто его отображает;
сопоставляй единицы, порядок событий и реальные вызовы. Для квестов начинай
с клиентских менеджеров. Сохраняй SHA, путь источника и сведения об авторстве.

Повторная сверка GitHub из корня рабочего репозитория:

```sh
for repo in ../reference/Bombers---development ../reference/Bombers-Client ../reference/Bombers-Client-New ../reference/Bombers-Server; do
  git -C "$repo" status --short --branch
  git -C "$repo" log -1 --format='%H %cI'
  git -C "$repo" ls-remote --symref origin
done
```

Сравни локальные SHA с удалёнными `refs/heads/master`. При расхождении сначала
выполни `fetch` и изучи изменения; обновляй дату и SHA только после проверки.
