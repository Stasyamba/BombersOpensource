import { createUUID } from '../ui/uuid'
import { useEffect, useRef, useState } from 'react'
import { rememberLocation, selectedLocation } from './locationSelection'

export type QuickSearch = {
  search_id: string
  status: 'searching' | 'starting' | 'playing' | 'failed'
  started_at: string
  elapsed_ms: number
  error: string | null
  location_code?: string
}
type Pending = { nickname: string; id: string; startedAt: number; observed: boolean; uncertain: boolean; error: string; locationCode: string }
type API = <T>(path: string, init?: RequestInit) => Promise<T>
const storageKey = 'bombers-quick-search'

const newSearchID = createUUID

function restored(): Pending | null {
  try {
    const value = JSON.parse(sessionStorage.getItem(storageKey) ?? 'null') as Pending | null
    if (value && typeof value.nickname === 'string' && typeof value.id === 'string' && Number.isFinite(value.startedAt)) {
      // Before multi-location search, an attempt always explicitly requested fields.
      return { ...value, locationCode: typeof value.locationCode === 'string' ? value.locationCode : 'fields', observed: false, uncertain: true, error: '' }
    }
  } catch { /* The server remains authoritative if local storage is unavailable. */ }
  return null
}

// A lost response keeps the same attempt ID. Only an explicit new search gets a new ID.
export function useQuickSearch({ nickname, search, phase, online, api, refresh }: {
  nickname?: string; search?: QuickSearch | null; phase?: string; online: boolean; api: API; refresh: () => Promise<void>
}) {
  const [pending, setPending] = useState<Pending | null>(restored)
  const [locationChoice, setLocationChoice] = useState<{ nickname: string; code: string } | null>(null)
  const [operation, setOperation] = useState<'start' | 'cancel' | null>(null)
  const operationRef = useRef(false)
  const [dismissed, setDismissed] = useState('')
  const [error, setError] = useState('')
  const local = pending?.nickname === nickname ? pending : null
  const server = search && search.search_id !== dismissed ? search : null
  const entered = phase === 'playing' || phase === 'countdown' || phase === 'result'
  const locationCode = nickname && locationChoice?.nickname === nickname ? locationChoice.code : selectedLocation(nickname ?? '')
  const selectLocation = (code: string) => {
    if (!nickname) return
    setLocationChoice({ nickname, code })
    rememberLocation(nickname, code)
  }

  useEffect(() => {
    try {
      if (pending) sessionStorage.setItem(storageKey, JSON.stringify(pending))
      else sessionStorage.removeItem(storageKey)
    } catch { /* Reload recovery can still use /api/state. */ }
  }, [pending])

  useEffect(() => {
    if (!nickname) return
    if (entered) { setPending(null); setError(''); return }
    if (server) {
      setPending(current => current?.nickname === nickname && current.id === server.search_id && current.observed
        ? current
        : { nickname, id: server.search_id, startedAt: Date.now() - server.elapsed_ms, observed: true, uncertain: false, error: '', locationCode: current?.id === server.search_id ? current.locationCode : server.location_code || selectedLocation(nickname) })
    } else if (local?.observed && !operation) {
      setPending(null); setError('')
    }
  }, [nickname, server?.search_id, server?.status, server?.location_code, entered, local?.observed, operation])

  const submit = async (attempt: Pending) => {
    if (operationRef.current || !online) return false
    operationRef.current = true; setOperation('start'); setError(''); setDismissed(''); setPending(attempt)
    try {
      await api('/api/rooms/quick', { method: 'POST', body: JSON.stringify({ ...(attempt.locationCode ? { location_code: attempt.locationCode } : {}), search_id: attempt.id }) })
      await refresh()
      return true
    } catch (cause) {
      const status = typeof cause === 'object' && cause && 'status' in cause ? Number(cause.status) : 0
      const uncertain = status === 0 || status >= 500 || status === 429
      setPending(current => current?.id === attempt.id ? { ...current, uncertain, error: cause instanceof Error ? cause.message : 'Не удалось начать поиск.' } : current)
      await refresh()
      return false
    } finally { operationRef.current = false; setOperation(null) }
  }
  const start = (locationCode?: string) => {
    if (!nickname || operationRef.current || server?.status === 'searching' || server?.status === 'starting') return Promise.resolve(false)
    const chosen = locationCode || local?.locationCode || (locationChoice?.nickname === nickname ? locationChoice.code : selectedLocation(nickname))
    const attempt = local?.uncertain ? local : { nickname, id: newSearchID(), startedAt: Date.now(), observed: false, uncertain: false, error: '', locationCode: chosen }
    return submit(attempt)
  }
  const cancel = async () => {
    const id = server?.search_id ?? local?.id
    if (!id || operationRef.current || !online) return
    operationRef.current = true; setOperation('cancel'); setError('')
    try {
      await api('/api/rooms/quick/cancel', { method: 'POST', body: JSON.stringify({ search_id: id }) })
      setDismissed(id); setPending(null)
      await refresh()
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : 'Не удалось отменить поиск. Повтори попытку.')
      await refresh()
    } finally { operationRef.current = false; setOperation(null) }
  }
  return {
    // Keep the dialog mounted until cancellation refresh finishes. The opener
    // stays disabled while busy, so closing earlier loses keyboard focus.
    visible: !entered && (!!(server || local) || operation === 'cancel'),
    startedAt: local?.startedAt ?? Date.now() - (server?.elapsed_ms ?? 0),
    busy: operation !== null,
    cancelling: operation === 'cancel',
    failed: server?.status === 'failed' || !!local?.error && !local.uncertain,
    uncertain: !server && !!local?.uncertain,
    error: error || server?.error || local?.error || '',
    start, cancel, locationCode, selectLocation,
  }
}
