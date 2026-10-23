# Энергия180 и новый пул306 — установлено

Установлено22.10.2026 на <http://127.0.0.1:4303/>, итоговая сверка23.10.
Точная версия `3c2a9a26e7dea4e77f3f0a3f5fa51ba077640f36`, schema14,
ветка `feat/energy-named-pool`, чистая рабочая копия `../feat-energy-named-pool/`.
App и отдельный bots работают и healthy; координатор повторно проверил
точные образы и HTTP200 после прерывания. Обязательной незавершённой работы нет.

- Текущие образы, запуск и откат (локальный источник: `../../../../feat-energy-named-pool/.local/energy-named-pool/live-install-3c2a9a26/current.json`).
- Установочный receipt (локальный источник: `../../../../feat-energy-named-pool/.local/energy-named-pool/live-install-3c2a9a26/installation-receipt.json`).
- [Независимое Sol6.1/xhigh review — SOURCE/RUNTIME/INSTALL PASS](independent-review.md).
- Проверки стенда и ограничения (локальный источник: `../../../../feat-energy-named-pool/.local/energy-named-pool/runtime-verification.json`).

## Результат

Энергия восстанавливается по1 за180 секунд. Стоимость входа3, бесплатный
предел40, покупной избыток и level-up пополнение сохранены. Старые полные
интервалы начислены, оставшаяся доля времени перенесена однократно.

Старые24 бота исключены из назначений, их строки с NULL slot оставлены ради
исторических ссылок. Созданы306 новых постоянных профилей: по100 уровня1 и
по2 уровня4 каждого типа Basic/A/B. Закреплённые имена содержат редкий капс;
суффиксы [Bs]/[A]/[B] показывают фактическое назначение. В первых5 стартах
nominal A/B по-прежнему могут играть как Basic и показывают [Bs]. Повторный
запуск сохраняет имена и наигранное состояние, не выдаёт starter повторно.
Модели, порядок подбора, динамит и применение предметов ботами не менялись.

## Проверки

Автор GPT-6.1 Sol/high; независимый reviewer GPT-6.1 Sol/xhigh.
Opus пропущен явным решением пользователя. Два замечания code review исправлены:
полный bootstrap до admission даже без BotsURL и запрет fallback build/pull
при отсутствии pinned image. Runtime owner fencing принят отдельно.

Go compile/vet, адресные unit, полный race-набор с переносом неизменённого
покрытия и Web122/122/typecheck — PASS. Финальный smoothness gate на3c2a:
24/24 шага,2 Chrome-сценария, restart/archive/replay — PASS.
Реальные PostgreSQL lifecycle/idle/collision/partial/retry, потеря ответа после
durable COMMIT и точный no-op при повторе — PASS.

На изолированном стенде пройдены обычные UI quick в Полях и Замке с отдельным
cmd/bots, фактическими Bs/A/B и уровнями1/4. Проверены exact195b/schema14
rollback/read60/Ready/cancel и forward180 с сохранением всех306 played-профилей,
кошельков, предметов и прежней истории. Дубликатов profile.created нет.
Первоначальный FAIL дополнительного fresh-probe сохранён: harness ошибочно
требовал4 игроков вместо допустимого fallback3. Frozen evidence доказывает
корректные3 участника и nominal A→actual Basic; новой серии ради PASS не было.

## Установочная сохранность и финальная проба

До QA подтверждены103 прежних human-профиля: identity/XP/wallet/items/characters
и participant hashes совпадают. Завершённые71 матча сохранены. Общий matches
hash изменился только из-за двух старых пустых preparing без активных участников:
штатный PriorGeneration отменил их. Реконструкция ровно4 lifecycle полей
восстановила исходный hash; это `DIFF_EXPECTED_RECOVERY`, не ложный hash equality.
Для всех127 прежних energy rows проверен точный перенос60→180; затем отдельно
проверены306 starter rows. Manifest mismatch0, retirement marker1, transition1.

На установленной4303 новый QA-профиль прошёл обычный quick с3 реальными
двигающимися Basic, видимыми [Bs] и публичным interval180000. Ресурсы/уровни
ему вручную не выдавались; s1/s2 и другие существующие human-профили не
использовались. Матч завершился22.10 в18:29:17Z; резервы и назначения освобождены.
Его обычные награды/бот-прогресс отделены от установочной проверки сохранности.

Финальный read23.10T09:00Z:434 профиля,104 human,306 активных bot-slots и24
архивных bot-строки; по102 nominal типа,6 замковых профилей допущены по уровню
и энергии. Running matches/reserves/active assignments0. Client/server3c2a9a26e7de.
Только собственные тестовые runtime/PG остановлены; proxy завершён. Артефакты,
образы, live DB/telemetry volumes и защищённые preview сохранены.

## Эксплуатация

Пакет `../feat-energy-named-pool/.local/energy-named-pool/live-install-packet-3c2a9a26/`:
`start.sh`, `stop.sh`, `inspect.sh`, `rollback-195b.sh`, `forward.sh`.
Откат требует остановленной idle игры, полной306 и текущей revision из inspect;
helper сначала переводит энергию180→60 на текущей БД14. Старые wrappers420/195b,
schema-down и восстановление старого dump не использовать.
Временный exact195b/pool24 не включает замковых ботов; forward возвращает306
с сохранённым прогрессом.10 прежних lint findings остаются в неизменённом
baseline, новых lint findings0; это отражено в runtime receipt.

Прежние auto-review отказы Docker закрыты прямым разрешением пользователя
остановить игру и выполнить манипуляции. В Anthropic документы не отправлялись.
