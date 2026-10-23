# Где искать внешние ресурсы оригинала

Адреса извлечены из локальных reference 17.09.2026. Это историческая
конфигурация; текущая доступность HTTP-сервера не проверена.

18.09 пользователь разрешил временные заглушки. Для шести дополнительных
предметов они находятся в `web/public/placeholders/items/`, отдельно от
оригиналов; их происхождение указано в [manifest](../web/public/placeholders/items/manifest.json).
Поиск старых файлов не блокирует дальнейшую работу.

## Иконки предметов

Поздний клиент использует базовый адрес
`http://46.182.31.151/eg/items/weapon/`.
Имена сохраняют исходное написание:

```text
baseBomb.png
dinamitBomb.png
minaBomb.png
smokeBomb.png
hamelionPoison.png
healthPackPoison.png
healthPackAdvancedPoison.png
nuclearBomb.png
```

`xrayBomb.png` и `boxBomb.png` также встречаются в закомментированных
объявлениях. Это не подтверждает использование этих предметов.

Источники: [ImagesPrefixes.as](../../reference/Bombers-Client-New/src/components/common/base/server/ImagesPrefixes.as),
[ItemsManager.as](../../reference/Bombers-Client-New/src/components/common/items/ItemsManager.as).

## Структура старого сайта

Все строки ниже дополняются префиксом `http://46.182.31.151`.

| Каталог или файл | Содержимое по коду |
| --- | --- |
| `/eg/items/weapon/` | Бомбы, зелья и аптечки |
| `/eg/items/aurs/` | Ауры, включая `fireAura.png` |
| `/eg/items/quest/`, `/eg/items/collections/` | Квестовые предметы и коллекции |
| `/eg/bombers/` | Изображения героев |
| `/eg/quests/`, `/eg/quests/additional/` | Превью заданий |
| `/eg/location_enter_bg/`, `/sd/previews/` | Изображения локаций |
| `/vp/images/engine/files.xml` | Манифест графики движка |
| `/vp/images/` | Графические файлы по манифесту |
| `/vp/quests/quests.xml` | Перечень заданий; рядом отдельные XML |
| `/vp/bombers/bombers.xml` | Описания героев |
| `/vp/monsters/monsters.xml` | Описания монстров |
| `/bombers/maps/` | Карты, запрашиваемые Java-сервером |
| `/bombers/pricelist/pricelist.xml` | Прайс-лист Java-сервера |

Загрузчик: [BombersContentLoader.as](../../reference/Bombers-Client-New/src/loading/BombersContentLoader.as).
Сервер: [MapManager.java](../../reference/Bombers-Server/src/com/vensella/bombers/dispatcher/MapManager.java),
[PricelistManager.java](../../reference/Bombers-Server/src/com/vensella/bombers/dispatcher/PricelistManager.java).
Локальные образцы манифеста:
[files.xml](../../reference/Bombers-Client-New/src/engine/content/files.xml),
[new_files.xml](../../reference/Bombers-Client-New/src/engine/content/new_files.xml),
[files_backup.xml](../../reference/Bombers-Client-New/src/engine/content/files_backup.xml).

## Следы старого рабочего диска

Конфигурация Flex содержит следующие абсолютные пути Windows:

```text
D:/work/Bombers/BombersInterface/trunk
D:/work/Bombers/BombersInterface/trunk/vyana/bin/vyana.swc
D:/work/Bombers/BombersInterface/trunk/bin/trunk.swc
D:/work/Bombers/BombersInterface/Bombers/bin-debug/Bombers.swf
```

Источники: [trunk_Flex_temp_flex_config.xml](../../reference/Bombers---development/Client/Bombers/trunk_Flex_temp_flex_config.xml),
[Bombers_Flex_temp_flex_config.xml](../../reference/Bombers---development/Client/Bombers/Bombers_Flex_temp_flex_config.xml).
Старая копия `BombersInterface`, исходные PSD/FLA и SWF/SWC — направления
поиска встроенной графики. Бэкап веб-каталогов `eg`, `vp`, `sd`, `bombers`
может содержать внешние ресурсы. Их наличие в бэкапах пока не подтверждено.

Поиск имён перечисленных PNG среди доступных файлов `Work`, `Downloads`
и `Documents` текущего Mac совпадений не дал. Содержимое ZIP/RAR/7z,
старые диски и переименованные файлы этим поиском не проверялись.

## Создание отсутствующих ресурсов — направление MVP от 23.09

Пользователь разрешил качественные новые замены; обязательное совпадение
с утраченными PNG не требуется. Имеющиеся оригиналы сохраняются. Новые
файлы и происхождение должны быть отделены от manifest оригинальных ресурсов.

Практическая рекомендация по проверенным возможностям сервисов:

- [Scenario](https://www.scenario.com/features/generate-images): генерация вариантов по референсам, управление стилем/структурой, последующая доработка. Подходит для пробы одного набора иконок в общем стиле; качество именно для Bombers пока не измерено.
- [Adobe Firefly](https://helpx.adobe.com/firefly/web/work-with-images/generate-images/set-styles-for-image-generation.html): генерация со стилевым референсом; вариант для работы в привычном Adobe-процессе.
- [Krita](https://krita.org/en/features/): ручная доводка рисунка, слоёв и прозрачности. Это редактор, не сервис автоматической генерации.

Рекомендуемый процесс: один пробный предмет → проверка силуэта/цвета на
реальных 48–64 px → доводка прозрачности и деталей → остальные предметы
по утверждённому образцу. Сначала иконки, затем недостающие портреты;
анимацию и полную графическую переработку в эту пробу не включаем.

Первый пробный динамит и точный промпт (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/art-proposals/dynamite-icon-v1.prompt.md`)
созданы встроенным `image_gen`. Это новая иллюстрация; в игру она не установлена.
Сам сервис генерации для всей партии ещё не выбран и подписки не оформлялись.
