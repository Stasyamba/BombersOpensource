import { createUUID } from '../ui/uuid'
import { useEffect, useRef, useState } from 'react'

export type ReleaseRequest = { room_id: string; match_id: string; release_id: string }
type Intent = { location: string; play: boolean; release?: ReleaseRequest }
type Options = {
  nickname?: string; acknowledged: boolean; eligible: boolean; reason: string;
  api: <T>(path: string, init?: RequestInit) => Promise<T>;
  start: (location: string) => Promise<boolean>; onReleased: (matchID: string) => Promise<void>;
  onAcknowledged: (at: string) => void;
}
const releaseKey = (nickname: string) => `bombers-quick-release:${nickname}`
function savedRelease(nickname?: string): ReleaseRequest | undefined {
  try { const value = JSON.parse(sessionStorage.getItem(releaseKey(nickname ?? '')) ?? 'null'); return value?.room_id && value?.match_id && value?.release_id ? value : undefined } catch { return undefined }
}
export function useQuickEntry(options: Options) {
  const latest = useRef(options); latest.current = options
  const [intro, setIntro] = useState<'play' | 'manual' | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const active = useRef(false)
  const epoch = useRef(0)
  const intent = useRef<Intent | undefined>(undefined)
  const acknowledged = useRef(options.acknowledged)
  const account = useRef(options.nickname)
  if (account.current !== options.nickname) { account.current = options.nickname; acknowledged.current = options.acknowledged; epoch.current++; intent.current = undefined }
  else if (options.acknowledged) acknowledged.current = true
  useEffect(() => () => { epoch.current++ }, [])

  const perform = async (value: Intent) => {
    if (active.current) return
    const current = latest.current
    if (value.play && !current.eligible) { setError(current.reason); return }
    active.current = true; setBusy(true); setError('')
    const version = ++epoch.current
    try {
      const release = value.release ?? savedRelease(current.nickname)
      if (release) {
        sessionStorage.setItem(releaseKey(current.nickname!), JSON.stringify(release))
        await current.api('/api/rooms/quick/release', { method: 'POST', body: JSON.stringify(release) })
        sessionStorage.removeItem(releaseKey(current.nickname!))
        if (version !== epoch.current) return
        await current.onReleased(release.match_id)
      }
      if (version === epoch.current && value.play) await latest.current.start(value.location)
    } catch (cause) { if (version === epoch.current) setError(cause instanceof Error ? cause.message : 'Не удалось завершить выход. Проверь результат повтором.') }
    finally { active.current = false; setBusy(false) }
  }
  const enter = (location: string, release?: Omit<ReleaseRequest, 'release_id'>, play = true) => {
    if (active.current || intro) return
    if (play && !latest.current.eligible) { setError(latest.current.reason); return }
    const previous = savedRelease(latest.current.nickname)
    const request = release ? previous?.room_id === release.room_id && previous.match_id === release.match_id ? previous : { ...release, release_id: createUUID() } : previous
    const value = { location, release: request, play }
    intent.current = value; setError('')
    if (play && !acknowledged.current) setIntro('play')
    else void perform(value)
  }
  const confirm = async () => {
    if (active.current || !intro) return
    const current = latest.current
    if (intro === 'play' && !current.eligible) { setError(current.reason); return }
    active.current = true; setBusy(true); setError('')
    const version = ++epoch.current
    const wantsPlay = intro === 'play'
    try {
      const response = await current.api<{ controls_intro_ack: string }>('/api/profile/controls-intro', { method: 'POST', body: '{}' })
      // A canceled Play may still acknowledge the durable hint, never search.
      if (account.current === current.nickname && response.controls_intro_ack) {
        acknowledged.current = true; current.onAcknowledged(response.controls_intro_ack)
      }
      if (version !== epoch.current) return
      setIntro(null)
      const value = intent.current
      active.current = false
      if (wantsPlay && value) await perform(value)
    } catch (cause) { if (version === epoch.current) setError(cause instanceof Error ? cause.message : 'Подтверждение пока не получено. Повтори проверку.') }
    finally { active.current = false; setBusy(false) }
  }
  const close = () => { epoch.current++; intent.current = undefined; setIntro(null); setError('') }
  return { intro, busy, error, enter, confirm, close, help: () => { if (!active.current) { intent.current = undefined; setError(''); setIntro('manual') } } }
}
