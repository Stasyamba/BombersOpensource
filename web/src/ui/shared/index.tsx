import { useId } from 'react'
import type { ActionButtonProps, FeedbackStateProps, PanelProps, TextFieldProps } from './contracts'

export type { ActionButtonProps, FeedbackStateProps, FeedbackKind, PanelProps, TextFieldProps } from './contracts'

function describedBy(...ids: Array<string | undefined>) {
  const values = ids.filter((id): id is string => id !== undefined)
  return values.length === 0 ? undefined : values.join(' ')
}

export function ActionButton({ busy = false, disabled = false, disabledReason, id, label, onPress }: ActionButtonProps) {
  const busyId = `${id}-busy`
  const reasonId = `${id}-reason`
  const unavailable = busy || disabled

  return (
    <div className="ui-action-control">
      <button
        id={id}
        className="ui-action-button"
        type="button"
        disabled={unavailable}
        aria-busy={busy || undefined}
        aria-describedby={describedBy(busy ? busyId : undefined, disabled && disabledReason !== undefined ? reasonId : undefined)}
        onClick={() => {
          if (!unavailable) onPress()
        }}
      >
        {label}
        {busy ? <span id={busyId} className="ui-action-control__busy" aria-hidden="true">Загрузка…</span> : undefined}
      </button>
      {disabled && disabledReason !== undefined ? <span id={reasonId} className="ui-action-control__reason">{disabledReason}</span> : undefined}
    </div>
  )
}

export function TextField({ disabled = false, disabledReason, error, id, label, onValueChange, type = 'text', value }: TextFieldProps) {
  const errorId = `${id}-error`
  const reasonId = `${id}-reason`

  return (
    <div className="ui-field">
      <label className="ui-field__label" htmlFor={id}>{label}</label>
      <input
        id={id}
        className="ui-field__input"
        type={type}
        value={value}
        disabled={disabled}
        aria-invalid={error === undefined ? undefined : true}
        aria-describedby={describedBy(error === undefined ? undefined : errorId, disabled && disabledReason !== undefined ? reasonId : undefined)}
        onChange={(event) => {
          if (!disabled) onValueChange(event.currentTarget.value)
        }}
      />
      {error === undefined ? undefined : <span id={errorId} className="ui-field__message ui-field__message--error">{error}</span>}
      {disabled && disabledReason !== undefined ? <span id={reasonId} className="ui-field__message ui-field__message--reason">{disabledReason}</span> : undefined}
    </div>
  )
}

export function Panel({ children, id, title }: PanelProps) {
  const generatedTitleId = useId()
  const titleId = id === undefined ? generatedTitleId : `${id}-title`

  return (
    <section id={id} className="ui-panel" aria-labelledby={title === undefined ? undefined : titleId}>
      {title === undefined ? undefined : <h2 id={titleId} className="ui-panel__title">{title}</h2>}
      <div className="ui-panel__content">{children}</div>
    </section>
  )
}

export function FeedbackState({ action, id, kind, message, title }: FeedbackStateProps) {
  const role = kind === 'error' ? 'alert' : 'status'

  return (
    <section id={id} className={`ui-feedback ui-feedback--${kind}`} role={role}>
      <h2 className="ui-feedback__title">{title}</h2>
      <p className="ui-feedback__message">{message}</p>
      {action === undefined ? undefined : <ActionButton id={`${id}-action`} label={action.label} onPress={action.onPress} />}
    </section>
  )
}
