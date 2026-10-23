# Соответствие клиента и сервера Bombers

Проверено **2026-09-08, Europe/Moscow**. Это аудит исходников и истории Git; старые клиент и сервер не собирались и совместный матч не запускался.

**Основная опорная пара для восстановления мультиплеера — `Bombers-Client-New` + `Bombers-Server`.** В добавленном сервере нашлась поздняя логика движения, столкновений, урона, объектов и групповых взрывов, которой нет в раннем `Bombers---development`. У пары совпадают основные команды, поля и модель объектов. Полное поведенческое соответствие отсутствует: ниже зафиксированы конкретные расхождения.

Для **квестового боя и монстров** основным источником остаётся `Bombers-Client-New`: эта симуляция локальная. Сервер содержит запуск миссии, проверку токена/времени и выдачу наград, но не покадровое исполнение квеста.

## 1. Версии и выбор пары

Полные SHA и результаты проверки удалённых веток находятся в [AGENTS.md](../AGENTS.md). Все четыре клона чистые, с полной историей, `HEAD = origin/master =` проверенному удалённому `master`.

| Источник | Зафиксированный коммит | Дата | Роль |
| --- | --- | --- | --- |
| `Bombers---development` | `dac8654a9956475cfb3ac9b8464e8a67374f619a` | 2010-12-15 | Ранняя пара AS3 + Java |
| `Bombers-Client` | `aec8d65b59c5e2fbc2265d3e67547cbcfbbe446e` | 2011-06-08 | Промежуточный клиент |
| `Bombers-Client-New` | `e4ac8519f332fec311d887f693e719fd3d595c03` | 2011-08-19 | Основной поздний клиент |
| `Bombers-Server` | `b76c63aa6e4ab18d7fbfa73b3f4a64305b36d829` | 2011-12-10 | Основной поздний сервер; 31 коммит, 71 Java-файл |

Между четырьмя историями нет общих SHA коммитов. Совместимость установлена сопоставлением кода, а не общим релизным тегом.

Дата сама по себе здесь вводит в заблуждение: предыдущий серверный коммит `46c71b3dd9d31ebf463b0ec658cbbf6069b2608d` датирован 2011-08-09, но ещё не содержит ID динамических объектов. Декабрьский коммит добавляет `DynamicObject.getId()`, `game.DOAdd.f.id`, `game.DOAct.f.id`, `mapObjects[].ID`, которые уже читает августовский клиент. Поэтому откат к ближайшей дате ухудшает контракт. Это подтверждает выбор серверного HEAD, но не доказывает, какой бинарный сервер был развёрнут в августе. Источники: [изменения сервера][S-Diff], [объекты клиента][C-Objects].

## 2. Проверка имён команд

Повторить из рабочего репозитория:

```sh
python3 tools/audit_reference_protocol.py
python3 tools/audit_reference_protocol.py --json
```

[Скрипт](../tools/audit_reference_protocol.py) исключает комментарии, разрешает строковые AS3-константы, собирает `ExtensionRequest`, строковые `case`, Java `addRequestHandler` и `send`. JSON содержит SHA и исходные пути/строки. Считаются уникальные имена в коде; встроенные SmartFox login/join/chat, достижимость методов, схемы и порядок пакетов этим подсчётом не проверяются. Пустой обработчик тоже считается совпадением имени.

| Клиент | Сервер | Запросы клиента с обработчиком / все его запросы | События сервера с веткой клиента / все события сервера |
| --- | --- | ---: | ---: |
| development | development | 7 / 7 | 11 / 11 |
| development | Bombers-Server | 1 / 7 | 0 / 30 |
| Bombers-Client | development | 2 / 22 | 0 / 11 |
| Bombers-Client | Bombers-Server | 15 / 22 | 22 / 30 |
| Bombers-Client-New | development | 2 / 26 | 0 / 11 |
| **Bombers-Client-New** | **Bombers-Server** | **23 / 26** | **26 / 30** |

Поздний сервер регистрирует 25 имён запросов: 22 в диспетчере зоны и 3 в комнате (`game.lobby.userReady`, `game.IDC`, `game.AW`). У позднего клиента 28 строковых веток ответов.

Остаточные различия поздней пары:

- Клиентские отправки без регистрации на сервере: `PO`, `bombersWall.submitPrize`, `view_direction_changed`. Это находки в коде методов, а не доказательство отправки всех трёх при обычном матче. Например, `PO` отвечает на `PI`, которого этот сервер не посылает.
- Клиентские ветки без серверной отправки: `Mm`, `PI`; обработка `Mm` фактически пустая.
- Серверные отправки без клиентской ветки: `bombersWall.isRegisteredLoaded`, `interface.getUsersInfo.result`, `interface.setBomber.result`, `interface.setNick.result`. Их отсутствие нужно учитывать при восстановлении соответствующих экранов и подтверждения изменений профиля.

Июньский клиент нельзя считать готовой заменой: его `game.IDC` отправляет только `dir`, тогда как поздний обработчик читает ещё `x/y`; нет `game.MultiDOAct`, поздних ID и начального `mapObjects`. Совпавшего имени команды недостаточно. Источники: [июньский запрос][Old-Move], [поздний обработчик][S-MoveHandler].

## 3. Сопоставленный контракт основной пары

Здесь `C` означает `Bombers-Client-New/src/`, `S` — `Bombers-Server/src/com/vensella/bombers/`. `int`, `bool`, `UTF`, `array`, `object` обозначают типы SmartFox, реально записываемые/читаемые кодом.

| Действие / событие | Поля и соглашение | Проверенные точки |
| --- | --- | --- |
| Создать комнату | `interface.gameManager.createGame`: `fields.locationId:int`, `fields.gameName:UTF`, `fields.password:UTF`, с полным префиксом команды | C `GameServer.as:276`; S `dispatcher/eventHandlers/GameManagerCreateGame.java`; комнату создаёт `BombersDispatcher.java:694` |
| Готовность | `game.lobby.userReady.fields.isReady:bool`; ответ `game.lobby.readyChanged`: `Id:UTF`, `IsReady:bool`, `NewEnergy:int` | [C запросы][C-Requests], S `game/eventHandlers/LobbyUserReadyEventHandler.java:14`, [S матч][S-Game] строки 273–307 |
| Начало через 3 секунды | `game.lobby.3SecondsToStart.fields.PlayerGameProfiles:array`: `StartX/StartY:int` в клетках, `UserId:UTF`, `BomberId/AuraOne/AuraTwo/AuraThree:int`; `fields.MapId:int` | [C объекты][C-Objects] строки 1367–1408; [S матч][S-Game] строки 347–410 |
| Начальные объекты | В том же событии `game.lobby.3SecondsToStart.fields.mapObjects:array`: `ID/X/Y/T:int`; `P0/P1/P2` зависят от типа: ресурс/предмет, специальная стена, шипы | C `GameServer.as:1393`, `RegularGame.as:195`; [S карта][S-Map] строки 567–603 |
| Движение | `game.IDC`: `x:int`, `y:int` — px × 1000; `dir:int`: 0 стоп, 1 влево, 2 вправо, 3 вверх, 4 вниз | [C запросы][C-Requests] строки 304–311; [S обработчик][S-MoveHandler]; S `DynamicGameMap.java:120` |
| Синхронизация | `M`: массивы `ID`, `CX`, `CY` из `int`; `ID` здесь **направления**, не ID пользователей. Индекс соответствует порядку стартовых профилей; `dir=-1` означает пропуск | C `GameServer.as:1341`; S `BombersGame.java:518`, `677` |
| Использовать оружие | `game.AW.f.t:int`. Сервер читает только тип и вычисляет клетку из сохранённых координат игрока | [C запросы][C-Requests] строки 340–346; [S обработчик оружия][S-WeaponHandler]; S `BombersGame.java:726` |
| Добавить объект | `game.DOAdd.f.userId:UTF`, `.type/.id/.x/.y:int`; x/y здесь уже **клетки** | C `GameServer.as:1411`; [S оружие][S-Weapons] строки 106–158 |
| Активировать объект | `game.DOAct.f.type/.id/.x/.y:int`; по типу добавляются `userId:UTF`, `s.power/s.lifetime:int`, `isActive:bool`, `s.destroyList:array` либо `lifeLeft:int` для типа 200 | C `GameServer.as:1424`; [S обычная бомба][S-Bomb], `game/dynamicObjects/` |
| Разрушение и группа взрывов | `destroyList[]`: `X/Y:int`, `isS:bool`, `ID:int` у динамических целей. `game.MultiDOAct` содержит `DOs:array` из тел `DOAct` | C `GameServer.as:1440`, `1459`, `RegularGame.as:250`; [S разрушение][S-Destroy], S `BombersGame.java:561` |
| Урон / смерть | `game.playerDamaged`: `UserId:UTF`, `HealthLeft:int`; `game.playerDied`: `UserId:UTF` | C `GameServer.as:676`; S `BombersGame.java:647–673` |
| Смертельная стена | `game.deathWallAppeared`: `x/y:int` в клетках | C `GameServer.as:693`; S `BombersGame.java:586–645` |
| Конец матча | `game.gameEnded`: `expProfiles:array` с `Id:UTF`, `Experience:int`, `Rank:int`; клиент открывает итог через 3 секунды | C `GameServer.as:699`; S `BombersGame.java:435–492` |
| Профиль и экономика | `interface.gameProfileLoaded`: поля профиля, предметы, медали, custom parameters; `Pricelist:object`, `MissionRecords:array`. В ценах предметов совпадают `Id`, ресурсы, `GoldDelta/CrystalDelta`, `Level/Stack/MaxStack`, `SpecialOffer` | [S профиль][S-Profile] строки 474–523, `BombersDispatcher.java:499`, [S цены][S-Prices] строки 859–904; C `GameServer.as:720–1010` |
| Миссия | `interface.missions.start.f.missionId:UTF`; submit: `missionId:UTF`, `token:int`, `isBronze/isSilver/isGold:bool`, `result:int`. Ответ старта содержит token/energy только при успехе | C `GameServer.as:408–426`, `1198`; S `dispatcher/eventHandlers/Mission*`, [S миссии][S-Missions] |

Не все поля обязательны у каждого варианта `DOAct`. Сервер, например, не пишет `ID` статической цели и `power/lifetime/isActive` обычного бонуса, а клиент местами читает их без `containsKey`. Поведение точной версии SFS AS3 API при отсутствующем ключе здесь не проверено; это задача для проверки сериализации, а не доказанная ошибка исполнения. Нужна явная схема по типам объектов в новой реализации.

В `GameType.REGULAR` клиента сохранилось имя раннего класса `com.vensella.bombers.BombersGameProcess`. Активный путь создания комнаты идёт через диспетчер, который задаёт `com.vensella.bombers.game.BombersGame` (`BombersDispatcher.java:712`). Старое строковое имя в `GameType` не доказывает использование раннего сервера.

## 4. Кто вычисляет результат

| Механика | Регулярный матч | Квест |
| --- | --- | --- |
| Движение | Клиент двигает своего персонажа и сообщает координаты; сервер также считает движение/коллизии, но принимает клиентские координаты после проверки границ | Клиентские `QuestPlayerManager`, `QuestPlayerBomber`, `MonstersManager` |
| Установка / активация бомб | Сервер принимает оружие, создаёт объект, планирует активацию и отправляет ID/событие | Клиентские `QuestDOManager`, оружие `qActivate/qActivateStatic` |
| Взрыв и разрушение | Сервер считает урон и `destroyList`; клиент строит изображение взрыва и применяет список разрушений | `QuestExplosionsManager` сам вызывает взрывы клеток и поражение существ |
| Здоровье | Обычный взрыв игрока на клиенте — пустой `PlayerBomber.explode`; HP приходит от сервера. Для смертельной стены есть также локальное отражение смерти | `QuestPlayerBomber` считает попадания и неуязвимость локально |
| Прогресс | Сервер считает места/опыт, хранит профиль, цены и покупки | Клиент сообщает медали/время; сервер проверяет часть условий и начисляет награды |

Главные источники: [C игрок][C-Player], [C регулярный матч][C-Regular], [C объекты матча][C-Dyn], [C квестовые объекты][C-QuestDO], [C квестовые взрывы][C-QuestExpl], [S матч][S-Game], [S карта][S-Map].

Отправки `game.damagePlayer` и `game.actDO` в позднем клиенте закомментированы, и поздний сервер их не регистрирует. Вместе с серверным расчётом урона/подбора это подтверждает перенос ответственности. Их не следует автоматически восстанавливать как «потерянные вызовы».

Сервер не является полностью авторитетным по перемещению: `processInputDirectionChanged` присваивает `Xi/Yi` из пакета, проверка проходимости отмечена TODO. `PlayerBomber.onMoveTick` для собственного игрока целиком закомментирован. Противники используют сообщения движения. При воспроизведении нужно явно выбрать, сохраняем ли такое предсказание или вводим серверную проверку и коррекцию.

## 5. Опорные правила позднего мультиплеера

Это исходные значения из зафиксированного кода, а не доказанные настройки исторического продакшена.

| Правило | Значение и источник |
| --- | --- |
| Координаты | Клетка 40 px; по сети 40000 единиц. В регулярном клиенте поле 17 × 11; Java читает размеры карты из XML. S `DynamicGameMap.java:126`, C `engine/data/Consts.as` |
| Персонажи без бонусов | 1 обычная бомба, дальность 1, скорость 100 px/s; HP 15 у 10000/10001, 20 у 10002; неуязвимость 3000 мс. [S параметры][S-Params], `game/Bombers.java`; [C XML персонажей][C-Bombers] |
| Обычная бомба | Тип 0; ожидание 2000 мс до постановки события в очередь; урон 5; дальность `1 + текущий powerBonus` на момент активации; область урона 1000 мс. [S оружие][S-Weapons], [S бомба][S-Bomb] |
| Динамит | Тип 3; ожидание 2000 мс; урон 15; серверная дальность `5 + текущий powerBonus`; область урона 1500 мс. Сервер присылает power/lifetime клиенту. Локальные значения квеста отличаются — см. ниже. [S динамит][S-Dynamite] |
| Группировка | Сервер раз в 800 мс забирает очередь готовых взрывов и посылает `game.MultiDOAct`. Поэтому задержка взрыва — 2000 мс плюс ожидание группы и очередей, а не ровно 2000 мс. S `BombersGame.java:561–582` |
| Движение сервера | Переочередь через 100 мс, расстояние по фактически прошедшему времени. Проверка `count == 5`, затем сброс в 0 даёт периодическую отправку `M` через 6 вызовов после предыдущей; также есть немедленные `M` на `game.IDC`. Не считать частоту сетевых снимков строго 5 Hz или строго 500 мс. S `BombersGame.java:518–555` |
| Ящики и стены | Серверный `WALL` — клиентский разрушаемый `BOX`; `STRONG_WALL` — клиентский `WALL`. Луч поражает первый ящик и останавливается, прочная стена останавливает луч. Очистка ящиков от обычной бомбы через 1000 мс на обеих сторонах; для динамита есть расхождение. [S бомба][S-Bomb], [S разрушение][S-Destroy], [C клетки][C-MapBlock] |
| Бонусы | Типы 101 число бомб (+1), 102 мощность (+1), 103 скорость, 104 здоровье (+5), 100 предмет, 106 ресурс. Объекты имеют ID. Для скорости и предела лечения есть расхождения |
| Размещение бонусов | Сервер распределяет их при создании карты и включает в стартовый `mapObjects`; стандартные исходные счётчики 8/8/8/4 (бомбы/мощность/скорость/HP), если случайные бонусы не запрещены XML. Это не ранняя генерация бонуса после разрушения ящика. S `DynamicGameMap.java:296–387` |
| Смертельные стены | Начало через 90 секунд, спираль с задержкой 1250 мс между шагами. Не переносить ранние 45 секунд. S `BombersGame.java:37`, `586–645` |
| Лобби и энергия | Готовность стоит 3 энергии; обработчик запроса принимает действие только при `isReady=true`. Задержки перед подготовкой зависят от состава комнаты (5750/2450/625 мс); затем отдельные 3 секунды до старта. S `BombersGame.java:273–417` |
| Цепная реакция | `NormalBomb.destoyEvent` и `NormalDynamite.destoyEvent` пустые. Не добавлять классическую цепную детонацию только по ассоциации с Bomberman: найденный сервер обычную соседнюю бомбу так не активирует |

## 6. Подтверждённые расхождения и неполнота

### F1. Бонус скорости — разные единицы приращения

Сервер: `SpeedBonus.java:35` вызывает `addSpeedAbsolute(0.05)`, который буквально прибавляет к исходным `100.0`. Клиент: `BonusAddSpeed.activateOn` → `CreatureBase.incSpeed` → `Consts.SPEED_MODIFIER = 5`. После первого бонуса получаются **100,05 и 105 px/s**. Серверная формула `millis * speed` в тысячных пикселя подтверждает одинаковые единицы скорости. Это реальное расхождение симуляций, а не перевод px/ms. Источники: [S бонус][S-Speed], [S параметры][S-Params], [C скорость][C-Creature], [C константы][C-Consts].

### F2. Динамит — время освобождения ящика

Серверный `NormalDynamite` задаёт lifetime 1500 мс и передаёт его в `destroyAll`. Клиент использует полученный lifetime для объекта взрыва, но `DynObjectManager.explodeBlock` планирует `stopExplosion` по `ExplosionType.DYNAMITE.timeToLive = 2000`. Состояние ящика меняется на FREE только в `MapBlock.explosionStopped`. Значит, спустя 1500 мс после активации сервер уже открывает клетку, а клиент сохраняет препятствие ещё 500 мс, без учёта сетевой задержки. Источники: [S динамит][S-Dynamite], [S разрушение][S-Destroy], [C объекты][C-Dyn] строки 121–124, [C типы взрывов][C-ExplosionTypes], [C клетка][C-MapBlock].

В квесте `DynamiteBomb` без серверного power использует `5 + owner.bombPower` (базово 6), тогда как сервер — `5 + bonus` (базово 5). В регулярном матче положительный power из сервера заменяет это значение. Разница локального fallback не означает ошибку радиуса сетевого пакета. Источник: [C динамит][C-Dynamite].

### F3. Динамит возвращает серверу обычный заряд

`WeaponsManager.withdrawWeapon` для типа 3 расходует предмет через `useWeapon`, не вызывает `setBomb`. При взрыве `NormalDynamite.java:146` всё равно делает `profile.releaseBomb()`, увеличивая число доступных обычных бомб. Клиентский `DynamiteBomb` такого возврата не делает; `returnBomb()` есть только у `RegularBomb`. Это расхождение учёта: сервер может разрешать дополнительную обычную бомбу, которую клиентский счётчик не показывает. Источники: [S оружие][S-Weapons] строки 42–48, [S динамит][S-Dynamite], [C динамит][C-Dynamite], [C обычная бомба][C-Bomb].

### F4. Луч взрыва за смертельной стеной

В серверных лучах `NormalBomb`/`NormalDynamite` остановка есть для `WALL` и `STRONG_WALL`. `DEATH_WALL` не обрабатывается как преграда: цикл переходит к следующей клетке и может создать урон дальше по лучу. На клиенте `DeathWallBlock extends WallBlock`, чей `canExplosionGoThrough()` возвращает false. При подходящей геометрии отображаемый луч и серверное поражение за стеной расходятся. Это вывод из ветвей исходников; готовый сетевой сценарий не запускался. Источники: [S бомба][S-Bomb] строки 68–147, [C смертельная стена][C-DeathWall], [C прочная стена][C-Wall].

### F5. Лечение около максимума

Сервер делает `min(maxHealth, health + 5)`. Клиентский бонус проверяет только `life < startLife`, затем прибавляет 5; сеттеры HP не ограничивают максимум. Например, для состояния 14/15 получатся 15 у сервера и 19 у клиента. Это потенциально достижимо при нестандартном уроне объектов; базовый урон 5 сам по себе не создаёт такое состояние. Источники: [S параметры][S-Params] строки 159–162, [C бонус лечения][C-Heal], [C HP][C-Creature] строки 120–123, [C игрок][C-Player] строки 315–318.

### F6. Двойная запись `x` в запросе оружия

`GameServer.sendActivateWeapon` дважды вызывает `putInt("x", ...)`, второй раз со значением y, и не пишет ключ `y`. Это дефект формирования пакета. **Для найденной серверной версии он не блокирует оружие:** сервер читает только `game.AW.f.t`, а координаты берёт из `PlayerGameProfile`. Не строить новую схему оружия на ошибочном клиентском payload. Источники: [C запросы][C-Requests] строки 340–346, [S обработчик][S-WeaponHandler], [S матч][S-Game] строки 726–731.

### F7. Отказ запуска миссии не разобран клиентом

При недостатке энергии `InterfaceManager.startMission` отправляет только `status=false`. Клиентский `INT_QUEST_START_RESULT` не читает status и безусловно получает token и новую энергию. Обработка отказа не согласована; точный эффект отсутствующих ключей зависит от SFS API. При успешном завершении сервер присылает объекты наград, но клиент использует наличие ключей bronze/silver/gold и берёт количества из локальных `QuestObject`. Поэтому соответствие XML наград серверному прайс-листу обязательно. Источники: [S миссии][S-Missions] строки 255–281, 319–375; [C миссии][C-Missions] строки 1198–1235.

Серверная проверка результата миссии ограничена: при заявленных медалях проверяет токен, не менее 20 секунд после старта, существование миссии и ранее выданные медали. Симуляцию боя и истинность заявленных медалей он не пересчитывает. `GameModel.tryCreateQuest` с фиктивным ID 666 не отменяет наличия реальных API старта и сдачи результата.

### F8. Объявленные механики не равны реализованным

- В `WeaponsManager.activateWeapon` атомная бомба (1) и бомба-ящик (2) имеют закомментированные вызовы. На клиенте их типы/классы существуют; это не подтверждение работающего позднего мультиплеера с этими предметами.
- Параметры аур сервер копирует и передаёт, но изменение характеристик отмечено TODO. У клиента `BomberBase` соответствующие бонусные геттеры возвращают 0. Нельзя восстанавливать эффекты аур только из названий и иконок.
- Обработчик ready не выполняет снятие готовности при false. Не считать булево поле гарантией поддержки отмены готовности.
- Свободные координаты входящего движения и отключённая коррекция своего игрока описаны в разделе 4. Для нового сетевого режима нужно отдельное решение о доверии к клиенту.

Источники: [S оружие][S-Weapons] строки 55–98, [S параметры][S-Params] строка 80, C `engine/bombers/BomberBase.as:146–175`, S `game/eventHandlers/LobbyUserReadyEventHandler.java`.

## 7. Что даёт ранняя пара

В `Bombers---development` совпадают имена всех 7 запросов и 11 ответов своей пары. Но сервер в основном ретранслирует движение, доверяет присланным `damage/is_dead`, а `ping` и направление взгляда имеют пустые обработчики. Это не полная серверная симуляция поздней игры.

Исторические параметры отличаются: 3 бомбы, мощность 2, HP 3, бонусы с ID 1–4, ускорение ×1,1, смертельные стены после 45 секунд. Обычная бомба имеет ожидание 2 секунды; ранний сервер освобождает ящик через 50 мс, ранний клиент — после своего взрыва. Эти значения нельзя подставлять в позднюю модель с HP 15 и уроном 5.

Точки раннего сервера: `Server/Bombers/src/com/vensella/bombers/BombersGameProcess.java` (регистрация 67–78, доверенный урон 486–508, установка бомб 513–540, разрушение 546–590), `UserGameParams.java`, `dynamicObjects/StandardBomb.java`. Клиент: `Client/Bombers/src/theGame/model/gameServer/GameServer.as`, `bombers/mapInfo/GameSkills.as`.

## 8. Данные и условия запуска, которых пока не хватает

У `Bombers-Server` под Git только 71 Java-файл, `.gitignore` и пустой README. Нет Java-библиотек, конфигурации зоны/расширений SmartFoxServer, DDL/дампа БД, XML карт/цен и воспроизводимого build-манифеста. Импорты требуют SmartFoxServer и spymemcached. SQL-запросы в `dispatcher/DBQueryManager.java` помогают восстановить модель хранения, но не заменяют схему и начальные данные.

`MapManager` загружает внешний `maps.xml` и карты, `PricelistManager` — внешний `pricelist.xml`. Клиент также получает XML/графику/звук по историческим HTTP-адресам. Доступность старых игровых сервисов не проверялась. Источники: [S загрузчик карт][S-MapsLoader], [S цены][S-Prices] строка 349, C `loading/BombersContentLoader.as`.

Локальные `map1.xml` и `map2.xml` в трёх клиентских репозиториях проверены: совпадают размеры 17 × 11, строки клеток и четыре стартовые точки. Обозначения `f/w/b` соответствуют свободной клетке / прочной стене / ящику. Это совпадение доступных образцов, а не проверка полного внешнего списка карт. Сверка всех внешних квестов, цен, наград, конфигураций объектов и визуальных ресурсов остаётся отдельной задачей перед переносом соответствующего контента.

## 9. Как использовать при восстановлении

В качестве начальной спецификации брать позднюю пару на зафиксированных SHA. Для каждой механики сохранять источник, единицы измерения, режим (матч/квест), сторону принятия решения и выбранное поведение при расхождении. Этот аудит не изменяет архивный код и не утверждает, что его ошибки следует сохранить.

Первые проверочные сценарии после выбора нового стека:

1. Поворот, остановка и пересечение границы клетки; round-trip координат px ↔ int/1000; порядок игроков в `M`; клиентская коррекция.
2. Обычная бомба: заряд, ожидание группы, бонус мощности между установкой и взрывом, четыре луча, первый ящик, прочная стена и соседняя бомба без автоматической цепной реакции.
3. Бонус скорости на обеих симуляциях; лечение на неполный квант до максимума; подбор скрытого бонуса после разрушения ящика.
4. Динамит: радиус и lifetime из сервера, момент проходимости ящика, расход предмета и отсутствие добавочного обычного заряда в согласованной модели.
5. ID объектов и отложенная обработка активации до появления объекта; группа взрывов; выбывший игрок; смертельная стена на пути луча; завершение матча.
6. Миссия: успешный старт и отказ по энергии; токен и время результата; повторная награда; совпадение серверных и клиентских наград по данным.

Проверка сейчас выполнена статически: перечислены команды, вручную сопоставлены указанные поля/ветви/таймеры, изучено введение ID в истории сервера и проверены базовые XML карт. Проверка бинарной сериализации SmartFox, сетевых задержек/перестановки сообщений, старой сборки и полноценного игрового цикла ещё не выполнена.

[S-Diff]: https://github.com/Stasyamba/Bombers-Server/compare/46c71b3dd9d31ebf463b0ec658cbbf6069b2608d...b76c63aa6e4ab18d7fbfa73b3f4a64305b36d829
[S-Game]: https://github.com/Stasyamba/Bombers-Server/blob/b76c63aa6e4ab18d7fbfa73b3f4a64305b36d829/src/com/vensella/bombers/game/BombersGame.java
[S-Map]: https://github.com/Stasyamba/Bombers-Server/blob/b76c63aa6e4ab18d7fbfa73b3f4a64305b36d829/src/com/vensella/bombers/game/mapObjects/DynamicGameMap.java
[S-Params]: https://github.com/Stasyamba/Bombers-Server/blob/b76c63aa6e4ab18d7fbfa73b3f4a64305b36d829/src/com/vensella/bombers/game/PlayerGameProfile.java
[S-WeaponHandler]: https://github.com/Stasyamba/Bombers-Server/blob/b76c63aa6e4ab18d7fbfa73b3f4a64305b36d829/src/com/vensella/bombers/game/eventHandlers/GameActivateWeaponEventHandler.java#L13-L17
[S-MoveHandler]: https://github.com/Stasyamba/Bombers-Server/blob/b76c63aa6e4ab18d7fbfa73b3f4a64305b36d829/src/com/vensella/bombers/game/eventHandlers/GameInputDirectionChangedEventHandler.java#L14-L21
[S-Weapons]: https://github.com/Stasyamba/Bombers-Server/blob/b76c63aa6e4ab18d7fbfa73b3f4a64305b36d829/src/com/vensella/bombers/game/WeaponsManager.java
[S-Bomb]: https://github.com/Stasyamba/Bombers-Server/blob/b76c63aa6e4ab18d7fbfa73b3f4a64305b36d829/src/com/vensella/bombers/game/weapons/NormalBomb.java
[S-Dynamite]: https://github.com/Stasyamba/Bombers-Server/blob/b76c63aa6e4ab18d7fbfa73b3f4a64305b36d829/src/com/vensella/bombers/game/weapons/NormalDynamite.java
[S-Destroy]: https://github.com/Stasyamba/Bombers-Server/blob/b76c63aa6e4ab18d7fbfa73b3f4a64305b36d829/src/com/vensella/bombers/game/WeaponActivateEvent.java
[S-Speed]: https://github.com/Stasyamba/Bombers-Server/blob/b76c63aa6e4ab18d7fbfa73b3f4a64305b36d829/src/com/vensella/bombers/game/dynamicObjects/SpeedBonus.java#L30-L46
[S-Missions]: https://github.com/Stasyamba/Bombers-Server/blob/b76c63aa6e4ab18d7fbfa73b3f4a64305b36d829/src/com/vensella/bombers/dispatcher/InterfaceManager.java#L255-L377
[S-Profile]: https://github.com/Stasyamba/Bombers-Server/blob/b76c63aa6e4ab18d7fbfa73b3f4a64305b36d829/src/com/vensella/bombers/dispatcher/PlayerProfile.java
[S-Prices]: https://github.com/Stasyamba/Bombers-Server/blob/b76c63aa6e4ab18d7fbfa73b3f4a64305b36d829/src/com/vensella/bombers/dispatcher/PricelistManager.java
[S-MapsLoader]: https://github.com/Stasyamba/Bombers-Server/blob/b76c63aa6e4ab18d7fbfa73b3f4a64305b36d829/src/com/vensella/bombers/dispatcher/MapManager.java
[C-Requests]: https://github.com/Stasyamba/Bombers-Client-New/blob/e4ac8519f332fec311d887f693e719fd3d595c03/src/engine/model/gameServer/GameServer.as#L295-L346
[C-Objects]: https://github.com/Stasyamba/Bombers-Client-New/blob/e4ac8519f332fec311d887f693e719fd3d595c03/src/engine/model/gameServer/GameServer.as#L1341-L1467
[C-Missions]: https://github.com/Stasyamba/Bombers-Client-New/blob/e4ac8519f332fec311d887f693e719fd3d595c03/src/engine/model/gameServer/GameServer.as#L1198-L1235
[C-Player]: https://github.com/Stasyamba/Bombers-Client-New/blob/e4ac8519f332fec311d887f693e719fd3d595c03/src/engine/bombers/PlayerBomber.as
[C-Regular]: https://github.com/Stasyamba/Bombers-Client-New/blob/e4ac8519f332fec311d887f693e719fd3d595c03/src/engine/games/regular/RegularGame.as
[C-Dyn]: https://github.com/Stasyamba/Bombers-Client-New/blob/e4ac8519f332fec311d887f693e719fd3d595c03/src/engine/model/managers/regular/DynObjectManager.as
[C-QuestDO]: https://github.com/Stasyamba/Bombers-Client-New/blob/e4ac8519f332fec311d887f693e719fd3d595c03/src/engine/model/managers/quest/QuestDOManager.as
[C-QuestExpl]: https://github.com/Stasyamba/Bombers-Client-New/blob/e4ac8519f332fec311d887f693e719fd3d595c03/src/engine/model/managers/quest/QuestExplosionsManager.as
[C-Bombers]: https://github.com/Stasyamba/Bombers-Client-New/blob/e4ac8519f332fec311d887f693e719fd3d595c03/src/engine/data/bombers/bombers.xml
[C-Creature]: https://github.com/Stasyamba/Bombers-Client-New/blob/e4ac8519f332fec311d887f693e719fd3d595c03/src/engine/bombers/CreatureBase.as
[C-Consts]: https://github.com/Stasyamba/Bombers-Client-New/blob/e4ac8519f332fec311d887f693e719fd3d595c03/src/engine/data/Consts.as
[C-MapBlock]: https://github.com/Stasyamba/Bombers-Client-New/blob/e4ac8519f332fec311d887f693e719fd3d595c03/src/engine/maps/mapBlocks/MapBlock.as#L72-L111
[C-ExplosionTypes]: https://github.com/Stasyamba/Bombers-Client-New/blob/e4ac8519f332fec311d887f693e719fd3d595c03/src/engine/model/explosionss/ExplosionType.as#L7-L15
[C-Dynamite]: https://github.com/Stasyamba/Bombers-Client-New/blob/e4ac8519f332fec311d887f693e719fd3d595c03/src/engine/bombss/DynamiteBomb.as
[C-Bomb]: https://github.com/Stasyamba/Bombers-Client-New/blob/e4ac8519f332fec311d887f693e719fd3d595c03/src/engine/bombss/RegularBomb.as
[C-DeathWall]: https://github.com/Stasyamba/Bombers-Client-New/blob/e4ac8519f332fec311d887f693e719fd3d595c03/src/engine/maps/mapBlocks/mapBlockStates/DeathWallBlock.as
[C-Wall]: https://github.com/Stasyamba/Bombers-Client-New/blob/e4ac8519f332fec311d887f693e719fd3d595c03/src/engine/maps/mapBlocks/mapBlockStates/WallBlock.as
[C-Heal]: https://github.com/Stasyamba/Bombers-Client-New/blob/e4ac8519f332fec311d887f693e719fd3d595c03/src/engine/maps/mapObjects/bonuses/BonusHeal.as
[Old-Move]: https://github.com/Stasyamba/Bombers-Client/blob/aec8d65b59c5e2fbc2265d3e67547cbcfbbe446e/src/engine/model/gameServer/GameServer.as#L246-L292
