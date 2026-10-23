# Предсказание своего героя

`createOwnHeroPrediction`, `applyOwnHeroInput`, `advanceOwnHeroPrediction` и
`reconcileOwnHero` работают с логическими микросекундами, курсорами ввода и
версиями мира. Вычисление движения и допустимой коррекции передаётся через
`OwnHeroPredictionAdapter`; результаты не разделяют изменяемые данные с ним
или с входными снимками.

Историческое сравнение сохраняет сырую ошибку на соответствующем времени и
курсоре. После подтверждения повторяется оставшийся ввод; изображение
корректируется к полученной текущей позиции. Частоты, сетевой формат
подтверждения и окончательная политика сглаживания выбираются через L01.

Контракт: [фикстуры](../../../../tests/fixtures/W05/CONTRACT.md).
Проверенные версии: приёмка (локальный источник: `../../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/W05/acceptance-2/report.md`),
интеграция (локальный источник: `../../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/W05/integration-1/receipt.json`).
