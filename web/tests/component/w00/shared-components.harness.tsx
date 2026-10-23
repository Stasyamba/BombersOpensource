import { useState } from 'react'
import { createRoot } from 'react-dom/client'
import { ActionButton, FeedbackState, Panel, TextField } from '../../../src/ui/shared'
import '../../../src/ui/theme/foundation.css'

const root = createRoot(document.querySelector('#root')!)

function W00Harness() {
  const [events, setEvents] = useState<string[]>([])
  const [controlEvents, setControlEvents] = useState<string[]>([])
  const record = (event: string) => setEvents((previous) => [...previous, event])
  const recordControl = (event: string) => setControlEvents((previous) => [...previous, event])

  return (
    <main id="w00-harness">
      <button
        id="adapter-positive-control"
        type="button"
        onClick={() => recordControl('click')}
        onPointerDown={(event) => recordControl(`pointer:${event.pointerType}`)}
        onPointerUp={(event) => recordControl(`pointerup:${event.pointerType}`)}
      >
        Проверка адаптера
      </button>
      <div id="adapter-tab-positive-control">
        <button id="adapter-tab-start" type="button">Начало Tab</button>
        <button id="adapter-tab-disabled" type="button" disabled>Пропустить</button>
        <button id="adapter-tab-next" type="button">Следующий Tab</button>
      </div>
      <div id="adapter-viewport-positive-control" style={{ position: 'relative' }}>
        <button id="adapter-viewport-action" type="button" style={{ minHeight: '44px', minWidth: '44px' }}>Действие</button>
        <p id="adapter-viewport-refusal">Причина отказа остаётся доступной.</p>
      </div>
      <div id="adapter-style-positive-control" aria-hidden="true">
        <div data-motion-calibration="valid">Enabled action</div>
        <div data-motion-calibration="valid">Disabled action</div>
        <div data-motion-calibration="valid">Busy action</div>
        <div data-motion-calibration="valid">Error field</div>
        <div data-motion-calibration="valid">Disabled field</div>
        <div data-motion-calibration="valid">Panel</div>
        <div data-motion-calibration="valid">Error feedback</div>
        <div data-motion-calibration="valid">Feedback action</div>
        <div data-motion-calibration="valid">Loading feedback</div>
        <div data-motion-calibration="valid">Empty feedback</div>
        <div id="adapter-motion-too-slow">Slow motion</div>
        <div id="adapter-motion-forbidden-property">Forbidden motion property</div>
        <div id="adapter-motion-mismatched-valid">Cyclic valid motion lists</div>
        <div id="adapter-motion-mismatched-forbidden">Cyclic forbidden motion lists</div>
        <div id="adapter-motion-retained">Retained reduced motion</div>
        <div id="adapter-border-visible">Visible border</div>
        <div id="adapter-border-none">No border</div>
        <div id="adapter-border-zero">Zero border</div>
      </div>
      <Panel id="profile-panel" title="Вход">
        <TextField
          id="nickname"
          label="Ник"
          value="Бомбер"
          error="Ник уже занят"
          onValueChange={(value) => record(`value:${value}`)}
        />
        <ActionButton
          id="primary-action"
          label="Войти"
          onPress={() => record('primary')}
        />
        <ActionButton
          id="disabled-action"
          label="Играть"
          disabled
          disabledReason="Недостаточно энергии: нужно 3"
          onPress={() => record('disabled')}
        />
        <ActionButton
          id="busy-action"
          label="Найти матч"
          busy
          onPress={() => record('busy')}
        />
        <TextField
          id="disabled-nickname"
          label="Ник заблокирован"
          value="Бомбер"
          type="password"
          disabled
          disabledReason="Ник нельзя менять во время поиска матча"
          onValueChange={(value) => record(`disabled-value:${value}`)}
        />
      </Panel>
      <FeedbackState
        id="refusal"
        kind="error"
        title="Недостаточно энергии"
        message="Нужно 3 энергии для входа в матч."
        action={{ label: 'Вернуться', onPress: () => record('recover') }}
      />
      <FeedbackState
        id="loading"
        kind="loading"
        title="Ищем комнату"
        message="Обновляем доступные комнаты."
      />
      <FeedbackState
        id="empty"
        kind="empty"
        title="Нет свободных комнат"
        message="Создайте комнату или обновите список."
      />
      <output id="w00-events">{JSON.stringify(events)}</output>
      <output id="w00-control-events">{JSON.stringify(controlEvents)}</output>
    </main>
  )
}

root.render(<W00Harness />)
