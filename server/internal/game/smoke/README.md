# Дымовые области

`Start`, `AdvanceTo`, `PublicSnapshot` и `Restore` работают с переданным
логическим временем. Каждая область хранит место появления и абсолютный срок
окончания через 130 секунд; пересекающиеся области завершаются независимо.
Поздний `Start` удаляет уже истёкшие области, а завершённый матч очищает дым.
Возвращаемые состояния и снимки не разделяют изменяемые срезы с входами.

Фазы изображения и совместная сцена дыма/огня подключаются через [World](../world_model.go) и клиент.
Реализация: [smoke.go](smoke.go). Проверенные версии:
приёмка (локальный источник: `../../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/G09/acceptance-1/report.md`),
интеграция (локальный источник: `../../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/G09/integration-1/receipt.json`).
