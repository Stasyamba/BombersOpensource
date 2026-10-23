# Отображение соперников

`createSnapshotBuffer`, `ingestSnapshot`, `renderOpponent` и
`reconfigureSnapshotBuffer` работают с независимыми снимками и временем в
микросекундах. Путь хранит отдельные осевые сегменты. Экстраполяция ограничена,
а восстановление и смена буфера сохраняют достигнутое время отображения.
Результаты содержат исходные данные о нехватке снимков и коррекциях для W09.

Все параметры передаются вызывающим кодом для опытов L01. Компонентная
приёмка не выбирает производственный буфер и не доказывает плавность браузера.
Контракт: [фикстуры](../../../../tests/fixtures/W06/README.md).
Проверенные версии: приёмка (локальный источник: `../../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/W06/acceptance-2/report.md`),
интеграция (локальный источник: `../../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/W06/integration-1/receipt.json`).
