import type { ReactNode } from 'react'

export type ActionButtonProps = {
  id: string
  label: string
  onPress: () => void
  disabled?: boolean
  disabledReason?: string
  busy?: boolean
}

export type TextFieldProps = {
  id: string
  label: string
  value: string
  onValueChange: (value: string) => void
  error?: string
  disabled?: boolean
  disabledReason?: string
  type?: 'text' | 'password'
}

export type PanelProps = {
  children: ReactNode
  id?: string
  title?: string
}

export type FeedbackKind = 'error' | 'loading' | 'empty'

export type FeedbackStateProps = {
  id: string
  kind: FeedbackKind
  title: string
  message: string
  action?: { label: string; onPress: () => void }
}
