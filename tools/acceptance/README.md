# Приёмочные отчёты

```sh
python3 tools/acceptance/l02_acceptance_report.py --input evidence.json --format json
python3 tools/acceptance/l02_acceptance_report.py --input evidence.json --format markdown
```

Инструмент проверяет полноту и версии доказательств, объединяет совместимые
гистограммы и сохраняет исходные данные запуска. Для приёмки проверяйте поле
`verdict`: успешно сформированный документ может содержать `FAIL`,
`INCOMPLETE` или `WAITING_DECISION`. Строки команд из входа не исполняются.

Формат: [контракт](../../contracts/acceptance/l02-reporting-v1.md).
Проверенные версии: приёмка (локальный источник: `../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/L02/acceptance-2/report.md`),
интеграция (локальный источник: `../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/L02/integration-1/receipt.json`).
