# Боты: сохранённые результаты и выводы

Сводка23.10.2026 для продолжения работы без повторения закрытых экспериментов.
Это указатель на доказательства, не замена исходным данным и не новая оценка силы.
Исходники лабораторий, champion snapshots и полные доказательства оставлены локально
по решению владельца; эта публикация включает только игру и сводку выводов.
[Текущее состояние](mvp-status.md) отделено от архивной хронологии поиска.

## Что сейчас используется

На4303 установлена `3c2a9a26`: Basic и точные A `a9278619`, B `08a94c92`,
отдельный сервис ботов, явные назначения основной игрой, защита первых пяти
стартов, подписи фактического типа. Активные предметы пока не применяются;
инвентарь и обычная экономика сохраняются.
Версия, запуск и откат (локальный источник: `../../feat-energy-named-pool/.local/energy-named-pool/live-install-3c2a9a26/current.json`).
Установка и инженерные проверки завершены. P3/3200 отложена; статистическая
значимость и иерархия A/B не заявляются.
Пул заменён на306 постоянных профилей с фиксированными именами и фактическими
метками [Bs]/[A]/[B]; исходно300L1+6L4, энергия1 за180 секунд. Новая установка
не обучала модели и не повторяла старую статистическую квалификацию.
[Итог перехода](implementation-reports/energy-named-pool-2026-10-22/README.md).

## Что проверяли и какой результат получили

Проценты ниже — сравнительный счёт мест, **не процент побед**. Отрицательный
результат ограниченной серии не доказывает невозможность подхода вообще.

| Подход / серия | Наблюдавшийся результат | Вывод для следующей работы |
| --- | --- | --- |
| Ручной отбор R1 | 7424 матча; свежая проверка шести лучших дала0/6 пригодных, лучший≈55,00% при пороге58,85% | Не повторять S1/S2 с новым seed ради удачного исхода. Приёмка (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-levels-2026-10-07/m3-r1-outcome-acceptance-oct08.md`) |
| Контекстный выбор C1, A0/A1 | 1152 матча;51,3916% и52,8809%,0/2 пригодных; C2/C3 закрыты | Добавленных признаков/правил выбора в этой серии не хватило. Приёмка (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-levels-2026-10-07/context-c1-outcome-acceptance-81e0dab4.md`) |
| Первый автоматический генетический поиск E1 | 10752 матча,8 полных поколений; свежие финалисты50,6104/51,6846/52,9053%,0/3 | Механизм поиска работает; высокий training score не равен усилению на свежих данных. Приёмка (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-09/e1-outcome-acceptance-00c5fc0d.md`) |
| E2: следующий поиск в том же классе представления | 12416 матчей;50,7568–51,0254%, у каждого финалиста провалена хотя бы одна арена | Не продолжать тот же класс только ради других seeds. Это не доказанный потолок модели или одинаковость действий. Приёмка (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-09/e2-outcome-acceptance-ea96a1a1.md`) |
| E7 | Все три свежих финалиста ниже фиксированного порога среднего;0/3 | Целостность исполнения принята, усиление не прошло отбор. Отдельно изучались выбор родителей и пригодность по аренам, без объявления единственной причины. Приёмка (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-09/e7-outcome-acceptance-bfbbbc8a.md`) |
| E9 | d979cca1 получил59,1553% и прошёл среднее/четыре арены; пригоден1/3, прямые пары не открыты | Получен один полезный кандидат, но не три уровня. Он пришёл из популяции E8; эффект именно новых мутаций не доказан. Приёмка (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-09/e9-outcome-acceptance-d4bbdb0e.md`) |
| E13 | 44288 матчей; A60,5713% и B59,3750% против Basic, но49,2432% и51,1475% против d979; High0/3 | Подходит как источник двух кандидатов против Basic, не как доказательство следующей ступени силы. Не смешивать разные банки. Приёмка (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-11/e13-outcome-acceptance-d3878e0a.md`) |
| E14 | 60672 матча; High0/3, только один финалист прошёл Basic screen | Больше обучающих матчей не дало нужную третью ступень в этой серии; это не общий потолок метода. Приёмка (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-12/e14-outcome-acceptance-d3878e0a.md`) |
| E15 | Остановлен при смене цели:52320 завершённых игр, R3 частичен, один пакет interrupted/UNKNOWN, fresh/pairs0 | Это прерванный поиск, не завершённый отрицательный тест силы. Частичные/неиспользованные данные и полный резерв сохраняются. Receipt (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-12/e15-interrupted-5ed458e6/interruption-receipt.json`) |
| 32 реальных WS-матча выбранных A/B | A0,6796875, B0,6484375; полный инженерный PASS | Проверено исполнение в реальной сетевой связке. Эти числа не заменяют новую статистическую квалификацию. Независимый итог (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-12/advanced-pair-selected-WS32-independent-runtime-5f5ad-v2/report-sol61-xhigh-complete32-5f5ad-v2.md`) |

Остальные принятые серии также сохранены отдельно:
E3 (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-09/e3-outcome-acceptance-5f59f6d5.md`),
E3s (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-09/e3s-outcome-acceptance-5f59f6d5.md`),
E4 (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-09/e4-outcome-acceptance-6c5bdd24.md`),
E5 (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-09/e5-outcome-acceptance-9ea1af97.md`),
E6 (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-09/e6-outcome-acceptance-2d1a34b5.md`),
E8 (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-09/e8-outcome-acceptance-614ed3bc.md`),
E10 (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-11/e10-outcome-acceptance-f275ccd5.md`),
E11 (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-11/e11-outcome-acceptance-f275ccd5.md`),
E12 (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-11/e12-outcome-acceptance-d3878e0a.md`).
Наличие PASS у аудита означает подтверждённую целостность указанного результата;
оно не превращает NO-GO по силе в успешную модель.

## Архитектурные и инженерные выводы

- **Точное прогнозирование будущего мира не выбрано целевым подходом.** По D-81
  пользователь предпочёл адаптивный выбор следующего действия и общие параметры,
  чтобы уменьшить зависимость от изменений таймингов. Это принятое направление,
  а не экспериментальное доказательство бесполезности любого планирования.
  Принятый план (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/specs/tech/adaptive-bot-plan-2026-09-30.md`).
- **Быстрый стенд сохранён как полезный инструмент.** Лучший измеренный режим D85
  дал≈19312 полных матчей/час на локальном Mac.100000+/час не достигнуты; ускорение
  typed и масштабирование workers нельзя перемножать как измеренный результат.
  Нативная скорость не переносится автоматически на другой режим записи/runner.
  D85 и границы измерения (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/fast-bot-screen-2026-10-07/README.md`).
- **Тестовая и установленная игра имеют разные правила.** В ordinary-семействе,
  включая текущую3c2a, динамит
  использует2с/fixed5, в принятом экспериментальном5f — pulse2..2.8с/5+power;
  есть различия D24. Нельзя устанавливать весь5f ради моделей или переименовать
  правила в одинаковые. Применён отдельный совместимый адаптер.
  [Контракт интеграции](../specs/tech/ordinary-bot-integration-2026-10-15.md).
- **Номер клиента не равен физическому месту.** В WS32 понадобилась явная привязка
  logical→physical и упорядоченный допуск. Ошибку стенда отделяли от исходов бота;
  успешные матчи не повторяли. Исправление (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-12/advanced-pair-WS32-mapping-plan-acceptance.md`).
- **Остановка сервиса не равна выходу бота.** Реальный restart обнаружил forfeit
  всех ботов из-за общего cleanup. Исправление разделяет graceful shutdown,
  явную отмену и истечение lease; фактические assignment/model IDs сохраняются.
  Финальное ревью интеграции (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-12/ordinary-integration-final-review-oct15.md`).
- **Ник — часть идентичности клиента.** Тип бота добавлен отдельным полем и только
  при отображении. Ready/retry берут подтверждённый сохранённый snapshot, а не
  новое предполагаемое назначение. В UI проверены inherited CSS и обрезание
  подписи границей арены. D-86 (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-runs/bot-evolution-2026-10-12/bot-type-labels-final-review-oct15.md`).

## Как пользоваться архивом

Небольшие итоговые отчёты остаются в дереве. Промежуточные отчёты, отменённые
планы и старые raw/model/config snapshots сохранены в проверяемом приватном
архиве вне активной копии. Карта архива23.10 (локальный источник: `../../archive/workspace-cleanup-20261023/INDEX.md#archive-guide`)
даёт поиск исходного пути и чтение одного файла без распаковки всего архива.
Если старый duplicate-alias16.10 указывает на уже убранный docs-путь, найти
этот точный путь в manifest архива23.10. Историю ветки можно восстановить
по прежнему имени из ранее сохранённых archive refs/bundle.
[Карта архива, правила восстановления и текущие рабочие копии](workspace-maintenance.md).
Приватные env, дампы и полный Git backup не публикуются вместе с этим индексом.

Перед новым экспериментом прочитать соответствующий итог и его ограничения,
выбрать конкретное изменённое предположение, сохранить точные модель/правила/
настройки runner. Не повторять закрытую серию только потому, что старый процесс,
worktree или ветка больше не отображаются в обычном списке.
