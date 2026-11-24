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
Проверенные версии: приёмка,
интеграция.
