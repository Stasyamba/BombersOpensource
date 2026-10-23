# Независимая приёмка пункта 10: границы транспорта и перегрузка

## Вердикт

**PASS** для действующего playable-среза на точном исходнике
`e65414fcc426268b44e2fdf41633b80faa47698c`.

Открытых blocker, major или minor findings в проверенном объёме нет. Два
material-дефекта, найденных в ходе независимой проверки, исправлены до
финального прогона и закрыты адресными регрессиями:

1. Счётчик заменённых snapshot мог завышать drops при гонке потребителя с
   producer. `b256ffd` считает drop только после фактической замены и проверяет
   сохранение 100000 публикаций.
2. Web-декодер принимал конечные, но непредставимые координаты вроде `1e308`,
   после чего масштабирование приводило к `Infinity` и `BigInt RangeError`.
   `e65414f` ограничивает координаты пределами арены до масштабирования;
   unit/Ajv и native Chrome проверяют отказ с контролируемым закрытием `4002` и
   восстановление.

Это принимает NET-09/NET-10/NET-11 и защитные HTTP/WS/slow-client/overload
границы только для фактически подключённого playable runtime. Вердикт не
объявляет принятыми прежние полные карточки F05/F06/S02/W03 или D12 и не
подтверждает production capacity/SLO либо устойчивость к произвольному
публичному DoS.

## Независимое исполнение

- Real PostgreSQL + race, адресные transport/concurrent-countdown проверки:
  7 leaf PASS, 0 FAIL, 0 SKIP.
- Go unit/race по playable/session/cmd playable/load: 118 leaf PASS,
  0 FAIL, 0 SKIP.
- `go vet`: PASS, пустой вывод.
- Web transport unit: 37/37 PASS.
- TypeScript typecheck: PASS.
- Native system Chrome transport: 4/4 expected, 0 unexpected/skipped/flaky,
  0 global errors.
- Native system Chrome short-disconnect recovery: 1/1 expected,
  0 unexpected/skipped/flaky, 0 global errors.

Go/PG были исполнены на `b256ffd717c051806ef36e8fc975529b2a06a4ff`.
`git diff --exit-code b256ffd..e65414f -- server` пуст: финальный commit меняет
только snapshot contract/spec/Web decoder и его проверки, поэтому server-side
результат применим к финальному исходнику byte-for-byte. Web/Chrome исполнены
непосредственно на `e65414f`.

Durable index и raw evidence:

- `docs/implementation-reports/lean-pvp/transport-2026-09-18/independent/index.json`
- `independent/postgres-b256ffd.jsonl`
- `independent/go-unit-b256ffd.jsonl`
- `independent/go-vet-b256ffd.log`
- `independent/web-unit-e65414f.log`
- `independent/typecheck-e65414f.log`
- `independent/transport/results.json`, `transport.log`, `transport/artifacts/**`
- `independent/recovery/results.json`, `recovery.log`, `recovery/artifacts/**`

Зафиксированные SHA-256 основных независимых raw:

- PostgreSQL: `262969a891681ec9ea5280071115d446e22a6d3bf1354886e4a06cbd48b3da0d`
- Go unit/race: `ddff332292c531a3ce951b68a34914a0640ab68b769391e274b1d415ddd9d909`
- Web unit: `2725f7496518eeb8ba99b8dbfa4a84014457ae65873cda8c9b29a42dac0a9119`
- Typecheck: `9572b65ae4a04ca86a0405c1b4742f8b5bcec1f52911721f2f9e1ad8caf77e0b`
- Chrome transport results: `2914f51028a7b207af60c15414f1a62c91f953afee0dda81dbfecde12cf04449`
- Chrome recovery results: `daea60b1e8fb4950ad447f3760ba19868cb7db03fda1b798b9617b5bb48cc76e`

## Визуальная проверка

Просмотрены в исходном разрешении все шесть PNG из финального независимого
Chrome-прогона. Четыре transport-состояния отображаются без crash/overflow:
бой после восстановления output buffer, Home после восстановления HTTP,
явный запрет управления и кнопка «Обновить игру» при несовместимой WS-версии,
тот же явный исход при несовместимой HTTP-версии до upgrade. Два recovery-
состояния показывают ожидаемые «Нет связи…» и «Управление открыто в другой
вкладке…»; последний сохранённый мир остаётся видимым offline, а дублирующая
вкладка не получает управление.

## Полный gate и чистота

Финальный smoothness gate имеет `status: PASS` на `e65414f`, пустой source
diff SHA-256 `e3b0c442…b855`, 120/120 client unit, race/vet PASS, 2/2 Chrome,
3/3 trace replay, сохранение архива через restart и clean cleanup. Receipt сам
явно фиксирует `production_slo_acceptance: false`.

Независимый detached checkout после удаления временного `web/node_modules`
symlink стоит точно на `e65414f` и имеет пустой `git status --porcelain`.
Основной checkout также стоит на `e65414f`; единственное незакоммиченное
состояние там — ожидаемый untracked каталог финальных implementation reports,
который содержит перечисленные durable evidence.

Ранние setup/sandbox failures и прогоны до исправлений сохранены отдельно как
диагностика и не используются как acceptance evidence.
