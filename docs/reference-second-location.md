# Вторая локация позднего оригинала

Проверено 23.09.2026 по `Bombers-Client-New@e4ac8519f332fec311d887f693e719fd3d595c03`.
Вторая локация в перечислении и менеджере доступных локаций — **CASTLE**,
игровое название **«Подземелья замка»**.

- [LocationType.as](../../reference/Bombers-Client-New/src/components/common/worlds/locations/LocationType.as): Поля имеют ID 0, Замок — ID 1.
- [LocationManager.as](../../reference/Bombers-Client-New/src/components/common/worlds/locations/LocationManager.as): после Полей добавлен Замок; правила уровня 4 и beta находятся в комментарии TODO, а текущий список ограничений пуст.
- [LocationViewManager.as](../../reference/Bombers-Client-New/src/components/common/worlds/locations/LocationViewManager.as): CASTLE сопоставлено названию «Подземелья замка». Порядок записей описаний отличается от менеджера доступа и сам по себе не задаёт прохождение.

Это подтверждение по сохранившемуся позднему клиенту, не проверка состояния
исторического production-сервера. Java-сервер загружал карты отдельно через
[MapManager.java](../../reference/Bombers-Server/src/com/vensella/bombers/dispatcher/MapManager.java).
Наличие названия/превью не доказывает, что у нас есть точные исторические арены.

24.09.2026 пользователь выбрал «Подземелья замка» второй локацией MVP —
[D-47](../specs/decisions.md). Для неё создаются две новые планировки на
существующих правилах, одна открытая с островками стен по D-46. Название
согласовано; сетки и ресурсы ещё проектируются. Старые TODO об ограничениях
не переносятся автоматически.
