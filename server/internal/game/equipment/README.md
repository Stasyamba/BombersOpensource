# Комплект и личные предметы

`StartMatch`, `Select`, `Use` и `Advance` возвращают независимое состояние
комплекта на матч. История действий принадлежит паре match/owner; повтор
возвращает прежний результат без нового расхода. Аптечки используют правила
G06, хамелеон действует 15 секунд, динамит создаёт отдельный подготовленный
эффект. Непредставимый срок отклоняется атомарно через `ErrInvalidAction`.

Мины и дым передаются своим модулям; общий порядок событий и постоянное
хранение подключаются отдельно. Реализация находится в [equipment.go](equipment.go).
Контракт и проверенные версии: приёмка (локальный источник: `../../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/G07/acceptance-2/report.md`),
интеграция (локальный источник: `../../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/G07/integration-1/receipt.json`).
