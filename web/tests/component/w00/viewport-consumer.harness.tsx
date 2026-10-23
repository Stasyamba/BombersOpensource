import { createRoot } from 'react-dom/client'
import { ActionButton, FeedbackState, Panel } from '../../../src/ui/shared'
import '../../../src/ui/theme/foundation.css'

const root = createRoot(document.querySelector('#root')!)

root.render(
  <main style={{ boxSizing: 'border-box', padding: '4px' }}>
    <Panel title="Вход в матч">
      <ActionButton id="viewport-primary-action" label="Войти" onPress={() => undefined} />
      <FeedbackState
        id="viewport-refusal"
        kind="error"
        title="Недостаточно энергии"
        message="Нужно 3 энергии для входа в матч."
      />
    </Panel>
  </main>,
)
