import type { SavedResult } from '../PlayableResults'

export type NotificationView = 'unread' | 'history'
export type PersistentNotification = {
  id: string; profile_version: string; created_at: string; read_at?: string | null;
  type: 'purchase' | 'match_finished' | 'match_canceled' | 'unavailable';
  purchase?: { kind: string; code: string; changes: { currency: string; delta: number }[] | null };
  result?: Pick<SavedResult, 'match_id' | 'state' | 'xp' | 'gold' | 'level_awards' | 'entry_energy' | 'energy_refunded' | 'gold_survival' | 'milestone_crystals' | 'survival_carry_us_before' | 'survival_carry_us_after'> & {
    outcome?: string; place_from?: number; place_to?: number; ended_at: string;
    resources?: { kind: string; amount: number }[];
  };
}
export type NotificationPage = { notifications: PersistentNotification[]; next_cursor: string | null; has_more: boolean; has_unread: boolean; profile_version: string }
const versions = /^\d{1,19}$/
const eventTypes = new Set(['purchase', 'match_finished', 'match_canceled', 'unavailable'])

export function notificationLabel(labels: Record<string,string>, code: string, fallback: string): string {
  return Object.hasOwn(labels,code) ? labels[code] : fallback
}

/** A page replaces the previous page; retries never append duplicate records. */
export function notificationPage(value: unknown): NotificationPage {
  if (!value || typeof value !== 'object') throw new Error('Не удалось прочитать уведомления.')
  const page = value as NotificationPage
  if (!Array.isArray(page.notifications) || page.notifications.length > 50 || typeof page.has_more !== 'boolean' || typeof page.has_unread !== 'boolean' || typeof page.profile_version !== 'string' || !versions.test(page.profile_version) || (page.next_cursor !== null && (typeof page.next_cursor !== 'string' || page.next_cursor.length > 512)) || (page.has_more && !page.next_cursor)) throw new Error('Не удалось прочитать страницу уведомлений.')
  const seen = new Set<string>()
  const notifications = page.notifications.filter(event => {
    if (!event || typeof event.id !== 'string' || event.id.length > 64 || !event.id || typeof event.profile_version !== 'string' || !versions.test(event.profile_version) || typeof event.created_at !== 'string' || !eventTypes.has(event.type)) throw new Error('Получено неизвестное уведомление.')
    if (seen.has(event.id)) return false
    seen.add(event.id)
    return true
  })
  return { ...page, notifications }
}

export function notificationQuery(view: NotificationView, cursor: string | null, open: boolean): string {
  const query = new URLSearchParams({ view: open ? view : 'unread', limit: open ? '20' : '1' })
  if (open && cursor) query.set('after', cursor)
  return `/api/notifications?${query}`
}

export function notificationDelta(value: number): string {
  if (!Number.isSafeInteger(value)) return '—'
  return `${value > 0 ? '+' : value < 0 ? '−' : ''}${Math.abs(value).toLocaleString('ru-RU')}`
}

export function unreadIDs(page: NotificationPage | null): string[] {
  return page?.notifications.filter(event => !event.read_at).map(event => event.id) ?? []
}
