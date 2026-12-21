import { Brand } from './ui/arena/Brand'
import { QuickHome } from './quickplay/QuickHome'
import { useQuickEntry } from './quickplay/useQuickEntry'
import { ControlsIntro, QuickEntryButton } from './quickplay/QuickEntry'
import './quickplay/quick-loop.css'
import { participantName, participantTypeSuffix } from './ui/participantName'
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type FormEvent } from 'react'
import { RoomBrowser, RoomPreparation, useRemaining, type Room, type Member } from './PlayableRooms'
import { readRoomInvitation } from './RoomInvitation'
import { InputControls } from './input/InputControls'
import { PlayableContent, itemNames, type Catalog, type ContentProfile } from './PlayableContent'
import { ResultsScreen, RewardDetails, type SavedResult, type ProfileProgress } from './PlayableResults'
import { type Direction } from './game/movement/model'
import { PlayableMotionRuntime, type MotionFrame, type MotionRender } from './game/runtime/playableMotion'
import { PlayableTelemetry, type ConfigurationSample, type InputTiming } from './telemetry/playable/collector'
import { renderedPositions } from './telemetry/playable/dom'
import { POLICY_ID, SCHEMA_ID, type TelemetryConfig } from './telemetry/playable/types'
import type { EnergyRecovery } from './ui/original/energy'
import { playSound as sound, prepareExplosionSounds, playExplosion, stopExplosionSounds } from './ui/original/sound'
import { battleMusicMatch } from './ui/original/battleMusic'
import { useGameAudio } from './ui/original/useGameAudio'
import { explosionCues } from './ui/original/explosionCues'
import { battleCues, freshBattlePair } from './ui/original/battleCues'
import { PickupSoundCues } from './ui/original/pickupCues'
import { OriginalBattle } from './ui/original/OriginalBattle'
import { ItemIcon } from './ui/original/ItemIcon'
import { HeroLayers } from './ui/original/HeroLayers'
import { ArtModeContext, artworkBackground, artworkReady, artworkSource, prepareArtwork, type ArtMode } from './ui/original/artAssets'
import { arenaTheme } from './ui/original/locations'
import { NotificationCenter } from './notifications/NotificationCenter'
import { mvpPresentation } from './ui/presentation'
import { useQuickSearch, type QuickSearch } from './quickplay/useQuickSearch'
import { QuickSearchDialog } from './quickplay/QuickSearchDialog'
import type { Distribution } from './distribution/types'
import { providerRequest } from './distribution/wire'
import { useCrystalCheckout } from './distribution/useCrystalCheckout'
import { decodeSnapshot, sendBounded, reconnectDelay, WireError, WIRE_VERSION, retryAfterDelay, type Snapshot } from './network/playableTransport'

type Profile = ContentProfile & { version?: string; nickname: string; energy: number; energy_recovery?: EnergyRecovery; ready: boolean; gold: number; experience: number; level: number; progress?: ProfileProgress }
type InvitationPreview = { title: string; short_code: string; location_code: string }
type Lobby = { match_id?: string; protocol_version?: number; profile: Profile; phase: string; price: number; players: Member[]; room: Room | null; room_invite_token?: string; rooms: Room[]; quick_search?: QuickSearch | null; auto_ready_remaining_ms?: number | null; countdown_remaining_ms?: number | null; preview?: Snapshot | null; message: string; last_result?: SavedResult | null; arena_code: string; arena_locked: boolean }
class HttpError extends Error { constructor(readonly status: number, message: string, readonly code?: string) { super(message) } }
const retryAfterByRoute = new Map<string, { until: number; error: HttpError }>()
const tabContextKey = 'bombers-playable-tab-context'
const tabContext = (() => {
  let value = sessionStorage.getItem(tabContextKey)
  if (!value) {
    value = crypto.randomUUID?.() ?? Array.from(crypto.getRandomValues(new Uint8Array(16)), byte => byte.toString(16).padStart(2, '0')).join('')
    sessionStorage.setItem(tabContextKey, value)
  }
  return `/c/${value}`
})()
const bonusIcon = (bonus?: string) => ({ capacity: { file: '101', label: 'Дополнительная бомба' }, power: { file: '102', label: 'Сила взрыва' }, speed: { file: '103', label: 'Скорость' }, heal: { file: '104', label: 'Аптечка' }, gold: { file: '106.1', label: 'Золото' } }[bonus ?? ''])
const motionFrames = new WeakMap<Snapshot, MotionFrame>()
const motionFrame = (frame: Snapshot): MotionFrame => {
  let result = motionFrames.get(frame)
  if (!result) {
    result = { matchID: frame.match_id, sequence: frame.sequence, atUS: frame.at_us,
      server_epoch_id: frame.server_epoch_id, produced_at_ms: frame.produced_at_ms,
      tiles: frame.tiles.map(({ x, y, kind }) => ({ x, y, kind })), bombs: frame.bombs.map(({ x, y }) => ({ x, y })),
      players: frame.players.map(({ name, x, y, speed, cursor, held, alive, carry, path, path_complete, applied_cursor, applied_at_us }) =>
        ({ name, x, y, speed, cursor, held, alive, carry, path, path_complete, applied_cursor, applied_at_us })) }
    motionFrames.set(frame, result)
  }
  return result
}
const isDirection = (value?: string): value is Direction => value === 'up' || value === 'down' || value === 'left' || value === 'right'
const arenaColumns = 17, arenaRows = 11
const positionStyle = (x: number, y: number) => ({ left: `${(x + .5) / arenaColumns * 100}%`, top: `${(y + .5) / arenaRows * 100}%` })

async function api<T>(path: string, init?: RequestInit): Promise<T> {
  const route = `${init?.method ?? 'GET'} ${path.split('?')[0]}`
  const paused = retryAfterByRoute.get(route)
  if (paused && paused.until > Date.now()) throw paused.error
  retryAfterByRoute.delete(route)
  const timeout = new AbortController()
  const timer = window.setTimeout(() => timeout.abort(), 10_000)
  try {
    const response = await fetch(`${tabContext}${path}`, { ...init, signal: init?.signal ? AbortSignal.any([init.signal, timeout.signal]) : timeout.signal, credentials: 'same-origin', headers: { 'Content-Type': 'application/json', ...init?.headers } })
    const body = await response.json().catch(() => {
      if (!response.ok) return { error: 'Сервер временно недоступен.' }
      throw new Error('Не удалось прочитать ответ сервера.')
    }) as T & { error?: string; code?: string }
    if (!response.ok) {
      const error = new HttpError(response.status, body.error ?? 'Сервер недоступен.', body.code)
      if (response.status === 429 || response.status === 503) {
        if (retryAfterByRoute.size >= 32) retryAfterByRoute.delete(retryAfterByRoute.keys().next().value!)
        retryAfterByRoute.set(route, { until: Date.now() + retryAfterDelay(response.headers.get('Retry-After')), error })
      }
      throw error
    }
    return body
  } catch (error) {
    if (timeout.signal.aborted && !init?.signal?.aborted) throw new HttpError(0, 'Сервер не ответил вовремя. Проверь результат перед повтором действия.')
    throw error
  } finally { window.clearTimeout(timer) }
}
export function PlayableApp({ distribution }: { distribution: Distribution }) {
  const matchArtwork = useRef(new Map<string, ArtMode>())
  useEffect(() => { void prepareArtwork() }, [])
  const previousLobbyPhase = useRef<string | undefined>(undefined)
  const [nickname, setNickname] = useState('')
  const [loginBusy, setLoginBusy] = useState(false)
  const loginInFlight = useRef(false)
  const [pendingInvite, setPendingInvite] = useState(readRoomInvitation)
  const [inviteError, setInviteError] = useState('')
  const [invitePreview, setInvitePreview] = useState<InvitationPreview>()
  const [invitePreviewError, setInvitePreviewError] = useState('')
  const [invitePreviewRetry, retryInvitePreview] = useState(0)
  const inviteRequest = useRef<string | null>(null)
  const inviteGeneration = useRef(0)
  const [lobby, setLobby] = useState<Lobby | null>(null)
  const [resultTarget, setResultTarget] = useState('')
  const [addressedResult, setAddressedResult] = useState<SavedResult | null>(null)
  const releasedMatches = useRef({nickname:'', ids:new Set<string>()})
  const [homeView, setHomeView] = useState<'world' | 'rooms'>('world')
  const [battlePanelOpen, setBattlePanelOpen] = useState(false)
  const [frame, setFrame] = useState<Snapshot | null>(null)
  const [error, setError] = useState('')
  const [actionError, setActionError] = useState('')
  const [roomBusy, setRoomBusy] = useState(false)
  const [dismissedResult, setDismissedResult] = useState(() => sessionStorage.getItem('bombers-dismissed-result') ?? '')
  const countdown = useRemaining(lobby?.countdown_remaining_ms)
  const [notice, setNotice] = useState('')
  const [catalog, setCatalog] = useState<Catalog | null>(null)
  const actionCursor = useRef(0)
  const accountEpoch=useRef(0)
  const selectedItem = useRef('small-medkit')
  const pendingSelection = useRef(0)
  const controls = useRef<HTMLElement>(null)
  const socket = useRef<WebSocket | null>(null)
  const previous = useRef<Snapshot | null>(null)
  const pickupSoundCues = useRef(new PickupSoundCues())
  const motion = useRef<PlayableMotionRuntime | null>(null)
  const telemetry = useRef<PlayableTelemetry | null>(null)
  const telemetryConfig = useRef<ConfigurationSample | null>(null)
  const retiredTelemetry = useRef<PlayableTelemetry[]>([])
  const arena = useRef<HTMLDivElement>(null)
  const heroElements = useRef(new Map<string, HTMLDivElement>())
  const inputTiming = useRef<InputTiming | undefined>(undefined)
  const finishTelemetry = useCallback(() => {
    if (telemetry.current) {
      telemetry.current.finish()
      retiredTelemetry.current = retiredTelemetry.current.filter(value => !value.isClosed)
      retiredTelemetry.current.push(telemetry.current)
      while (retiredTelemetry.current.length > 2) retiredTelemetry.current.shift()?.close()
      telemetry.current = null
    }
  }, [])
  const latestFrame = useRef<Snapshot | null>(null)
  const facing = useRef(new Map<string, Direction>())
  const resultSoundMatch = useRef('')
  const refreshSequence = useRef(0)
  const refreshRequest = useRef<AbortController | null>(null)
  const hadSession = useRef(false)
  const controlConfirmed = useRef(false)
  const incompatibleWire = useRef(false)
  const reconnectAttempts = useRef(0)
  const desiredDirection = useRef<Direction | null>(null)
  const [online, setOnline] = useState(navigator.onLine)
  const [httpUnavailable, setHTTPUnavailable] = useState(false)
  const [connection, setConnection] = useState<'connecting' | 'connected' | 'reconnecting' | 'conflict' | 'incompatible'>('connecting')
  useGameAudio(battleMusicMatch(lobby?.phase, lobby?.match_id, frame, online, connection))
  const [motionRender, setMotionRender] = useState<MotionRender>()
  const quickShortcut = useRef<(event:KeyboardEvent)=>void>(()=>{})
  const [socketEpoch, setSocketEpoch] = useState(0)

  const sendCommand = useCallback((value: object, channel = socket.current): boolean => {
    if (!channel || socket.current !== channel || !controlConfirmed.current || !navigator.onLine) return false
    if (sendBounded(channel,value)) return true
    controlConfirmed.current = false; latestFrame.current = null
    motion.current?.reset(); setMotionRender(undefined); setConnection('reconnecting')
    channel.close(4001,'outbound buffer unavailable')
    return false
  }, [])

  const endSession = useCallback(() => {
    ++accountEpoch.current
    ++inviteGeneration.current
    inviteRequest.current = null
    setInviteError('')
    finishTelemetry()
    ++refreshSequence.current; refreshRequest.current?.abort(); refreshRequest.current = null
    const ws = socket.current; socket.current = null; ws?.close()
    controlConfirmed.current = false; latestFrame.current = null; previous.current = null
    motion.current?.reset(); setMotionRender(undefined)
    if (hadSession.current) setNotice('Сессия завершена. Войди снова, чтобы увидеть сохранённый итог.')
    hadSession.current = false; incompatibleWire.current = false; reconnectAttempts.current = 0
    setResultTarget(''); setAddressedResult(null); setLobby(null); setFrame(null); setError(''); setHTTPUnavailable(false); setConnection('connecting')
  }, [])
  const refresh = useCallback(async (replace = true) => {
    if (distribution.auth.kind === 'provider' && !hadSession.current) return
    if (loginInFlight.current || !navigator.onLine || (!replace && refreshRequest.current)) return
    refreshRequest.current?.abort()
    const request = new AbortController()
    refreshRequest.current = request
    const sequence = ++refreshSequence.current
    try {
      const state = await api<Lobby>('/api/state', { signal: request.signal })
      if (sequence !== refreshSequence.current) return
      if (state.protocol_version !== undefined && state.protocol_version !== WIRE_VERSION) {
        incompatibleWire.current = true; controlConfirmed.current = false; latestFrame.current = null
        motion.current?.reset(); setMotionRender(undefined); setConnection('incompatible')
        socket.current?.close(4406,'unsupported protocol')
        setError(''); setHTTPUnavailable(false)
        return
      }
      hadSession.current = true
      setLobby(current=>current?.profile.nickname===state.profile.nickname?{...state,profile:{...state.profile,controls_intro_ack:state.profile.controls_intro_ack??current.profile.controls_intro_ack,shop_intro_state:Math.max(state.profile.shop_intro_state??0,current.profile.shop_intro_state??0),shop_offer_state:Math.max(state.profile.shop_offer_state??0,current.profile.shop_offer_state??0)}}:state); setError(''); setHTTPUnavailable(false)
    } catch (e) {
      if (sequence !== refreshSequence.current || request.signal.aborted) return
      if (e instanceof HttpError && e.status === 401) {
        endSession()
        return
      }
      setHTTPUnavailable(true)
      setError(e instanceof Error ? e.message : 'Ошибка соединения')
    } finally {
      if (refreshRequest.current === request) refreshRequest.current = null
    }
  }, [distribution.auth.kind, endSession])
  const clearInvitation = useCallback(() => {
    ++inviteGeneration.current
    inviteRequest.current = null
    setPendingInvite(null)
    setInviteError('')
    setInvitePreview(undefined)
    setInvitePreviewError('')
    if (readRoomInvitation() !== null) {
      const url = new URL(window.location.href)
      url.hash = ''
      history.replaceState(history.state, '', url)
    }
  }, [])
  useEffect(() => {
    const read = () => {
      ++inviteGeneration.current
      inviteRequest.current = null
      setInviteError('')
      setInvitePreview(undefined)
      setInvitePreviewError('')
      setPendingInvite(readRoomInvitation())
    }
    window.addEventListener('hashchange', read)
    return () => window.removeEventListener('hashchange', read)
  }, [])
  useEffect(() => {
    if (lobby || pendingInvite === null || !online) return
    setInvitePreviewError('')
    if (!/^[A-Za-z0-9_-]{43}$/.test(pendingInvite)) {
      setInvitePreviewError('Ссылка на комнату недействительна.')
      return
    }
    const request = new AbortController()
    void api<InvitationPreview>('/api/rooms/invitation', {
      method: 'POST',
      body: JSON.stringify({ invite_token: pendingInvite }),
      signal: request.signal,
    }).then(preview => { if (!request.signal.aborted) setInvitePreview(preview) }).catch(e => {
      if (request.signal.aborted) return
      setInvitePreviewError(e instanceof HttpError && e.status === 404
        ? 'Комната закрыта или ссылка недействительна.'
        : e instanceof Error ? e.message : 'Не удалось открыть приглашение.')
    })
    return () => request.abort()
  }, [!!lobby, online, pendingInvite, invitePreviewRetry])
  const inviteProfile = lobby?.profile.profile_id ?? lobby?.profile.nickname
  const authoritativeLobbyReady = !!lobby && hadSession.current
  const inviteJoined = pendingInvite !== null && lobby?.room_invite_token === pendingInvite
  useEffect(() => {
    if (readRoomInvitation() !== pendingInvite) return
    if (inviteJoined) {
      const profile = lobby?.profile
      if (inviteRequest.current === pendingInvite && profile) {
        // An old personal result is still saved, but should not obscure an admitted room.
        sessionStorage.removeItem(`bombers-result-target:${profile.nickname}`)
        sessionStorage.removeItem(`bombers-result-origin:${profile.profile_id ?? profile.nickname}`)
        setResultTarget('')
        setAddressedResult(null)
      }
      setHomeView('rooms')
      clearInvitation()
      return
    }
    if (pendingInvite === null || !inviteProfile || !authoritativeLobbyReady || !online || httpUnavailable ||
      connection === 'incompatible' || connection === 'conflict' || roomBusy ||
      inviteError || inviteRequest.current === pendingInvite) return
    if (!/^[A-Za-z0-9_-]{43}$/.test(pendingInvite)) {
      setInviteError('Ссылка на комнату недействительна.')
      return
    }
    const generation = inviteGeneration.current
    inviteRequest.current = pendingInvite
    const join = async () => {
      try {
        await api('/api/rooms/join', { method: 'POST', body: JSON.stringify({ invite_token: pendingInvite }) })
        if (generation === inviteGeneration.current) await refresh()
      } catch (e) {
        if (generation !== inviteGeneration.current) return
        inviteRequest.current = null
        if (e instanceof HttpError && e.status === 401) {
          endSession()
          return
        }
        if (e instanceof HttpError && e.status === 404) {
          setInviteError('Комната закрыта или ссылка недействительна.')
          return
        }
        setInviteError(e instanceof Error ? e.message : 'Не удалось войти в комнату.')
      }
    }
    void join()
  }, [authoritativeLobbyReady, clearInvitation, connection, endSession, httpUnavailable, inviteError, inviteJoined, inviteProfile, lobby?.profile.nickname, lobby?.profile.profile_id, online, pendingInvite, refresh, roomBusy])
  const quick = useQuickSearch({ nickname: lobby?.profile.nickname, search: lobby?.quick_search, phase: lobby?.phase,
    online: online && connection !== 'incompatible' && connection !== 'conflict', api, refresh })
  const profileName = lobby?.profile.nickname ?? ''
  if (releasedMatches.current.nickname !== profileName) {
    let values:string[]=[]
    try { values=JSON.parse(sessionStorage.getItem(`bombers-released-matches:${profileName}`)??'[]') } catch { /* empty local receipt list */ }
    releasedMatches.current={nickname:profileName,ids:new Set(values)}
  }
  const selectedLocation = catalog?.locations?.find(value=>value.code===quick.locationCode)
  const locationAvailable=(code:string)=>!!catalog?.locations?.some(value=>value.code===code&&(lobby?.profile.level??0)>=value.required_level)
  const selectQuickLocation=(code:string)=>{if(locationAvailable(code))quick.selectLocation(code)}
  const enterQuick=(code:string)=>{if(!locationAvailable(code))return false;entry.enter(code);return true}
  const entryAvailable = lobby?.profile.energy_recovery?.available_units ?? lobby?.profile.energy ?? 0
  const entryReason = !online || httpUnavailable || connection==='incompatible' || connection==='conflict' || lobby?.phase==='playing'&&connection!=='connected' ? 'После восстановления связи можно продолжить.'
    : !selectedLocation ? 'Каталог локаций загружается…'
    : (lobby?.profile.level??0)<selectedLocation.required_level ? `Локация откроется с ${selectedLocation.required_level}-го уровня.`
    : entryAvailable<(lobby?.price??3) ? `Для матча нужно ${lobby?.price??3} энергии, доступно ${entryAvailable}.` : ''
  const leaveSpectatedMatch = (matchID:string) => {
    releasedMatches.current.ids.add(matchID)
    sessionStorage.setItem(`bombers-released-matches:${profileName}`,JSON.stringify([...releasedMatches.current.ids]))
    sessionStorage.removeItem(`bombers-result-target:${profileName}`)
    setResultTarget('');setAddressedResult(null);setHomeView('world')
  }
  const entry = useQuickEntry({ nickname:profileName,acknowledged:!!lobby?.profile.controls_intro_ack,
    eligible:!entryReason&&!quick.busy&&!quick.visible&&!roomBusy, reason:entryReason||'Дождись завершения текущего действия.',api,start:quick.start,
    onAcknowledged:at=>setLobby(current=>current?{...current,profile:{...current.profile,controls_intro_ack:current.profile.controls_intro_ack??at}}:current),
    onReleased:async matchID=>{
      leaveSpectatedMatch(matchID)
      setLobby(current=>current?{...current,phase:'rooms',room:null,match_id:'',players:[],profile:{...current.profile,ready:false}}:current)
      const old=socket.current;socket.current=null;old?.close()
      controlConfirmed.current=false;latestFrame.current=null;previous.current=null;setFrame(null);motion.current?.reset();setMotionRender(undefined)
      await refresh()
    },
  })
  const targetMatch = resultTarget || (profileName ? sessionStorage.getItem(`bombers-result-target:${profileName}`) ?? '' : '')
  const resultOriginKey = `bombers-result-origin:${lobby?.profile.profile_id ?? profileName}`
  let focusedKind = ''
  let targetStarted = false
  try {
    const saved = JSON.parse(sessionStorage.getItem(resultOriginKey) ?? 'null')
    if (saved?.match_id === targetMatch) {
      targetStarted = saved.started === true
      if (saved.kind === 'quick' || saved.kind === 'friend') focusedKind = saved.kind
    }
  } catch { /* An unknown origin never offers quick replay. */ }
  // Preview and older targets can recover a confirmed result after a gap.
  // Only an observed start warrants waiting for a result that is still absent.
  const focusedMatch = targetStarted || lobby?.last_result?.match_id === targetMatch ? targetMatch : ''
  useEffect(() => {
    const matchID = lobby?.match_id
    const phase = lobby?.phase
    if (!matchID || (phase !== 'playing' && phase !== 'countdown') || releasedMatches.current.ids.has(matchID)) return
    setResultTarget(matchID)
    sessionStorage.setItem(`bombers-result-target:${profileName}`, matchID)
    sessionStorage.setItem(resultOriginKey, JSON.stringify({ match_id: matchID, kind: lobby.room?.kind, started: phase === 'playing' }))
  }, [lobby?.match_id, lobby?.phase, lobby?.room?.kind, profileName, resultOriginKey])
  useEffect(()=>{
    if(!focusedMatch||!profileName||quick.visible||['playing','countdown','gathering'].includes(lobby?.phase??''))return
    let canceled=false;let timer:ReturnType<typeof setTimeout>|undefined
    const request=new AbortController()
    const read=async()=>{try{const result=await api<SavedResult>(`/api/results/${focusedMatch}`,{signal:request.signal});if(!canceled&&result.match_id===focusedMatch)setAddressedResult(result)}catch{if(!canceled)timer=setTimeout(()=>void read(),1000)}}
    void read();return()=>{canceled=true;request.abort();clearTimeout(timer)}
  },[focusedMatch,profileName,lobby?.phase,quick.visible])
  useEffect(() => { void refresh() }, [refresh])
  useEffect(() => {
    telemetryConfig.current = null
    if (!lobby?.profile.nickname) return
    const request = new AbortController()
    const read = async () => {
      const sentMS = performance.now()
      try {
        const config = await api<TelemetryConfig>('/api/telemetry/v1/config', { signal: request.signal })
        const receivedMS = performance.now()
        if (!request.signal.aborted && config.enabled && config.schema_id === SCHEMA_ID && config.policy_id === POLICY_ID)
          telemetryConfig.current = { config, sentMS, receivedMS }
      } catch { /* Missing collection stays visible as missing server coverage, never a good window. */ }
    }
    void read()
    const timer = window.setInterval(() => void read(), 30_000)
    return () => { request.abort(); window.clearInterval(timer) }
  }, [lobby?.profile.nickname])
  useEffect(() => {
    const capture = (event: Event) => {
      const handlerMS = performance.now()
      const timestamp = event.timeStamp > handlerMS + 1000 ? event.timeStamp - performance.timeOrigin : event.timeStamp
      inputTiming.current = { eventMS: timestamp, handlerMS, kind: event instanceof KeyboardEvent ? 'keyboard' : event instanceof PointerEvent && event.pointerType === 'touch' ? 'touch' : 'pointer' }
    }
    const events = ['keydown', 'keyup', 'pointerdown', 'pointerup', 'pointermove', 'pointercancel']
    for (const kind of events) window.addEventListener(kind, capture, true)
    const visibility = () => telemetry.current?.visibility(document.visibilityState === 'visible', performance.now())
    const transition = (event: Event) => { inputTiming.current = undefined; telemetry.current?.lifecycle(event.type as 'blur' | 'resize' | 'orientationchange') }
    const pagehide = () => finishTelemetry()
    const manual = () => telemetry.current?.manual()
    document.addEventListener('visibilitychange', visibility)
    window.addEventListener('pagehide', pagehide)
    window.addEventListener('bombers:trace', manual)
    for (const kind of ['blur', 'resize', 'orientationchange']) window.addEventListener(kind, transition, true)
    return () => {
      for (const kind of events) window.removeEventListener(kind, capture, true)
      document.removeEventListener('visibilitychange', visibility)
      window.removeEventListener('pagehide', pagehide); window.removeEventListener('bombers:trace', manual)
      for (const kind of ['blur', 'resize', 'orientationchange']) window.removeEventListener(kind, transition, true)
      stopExplosionSounds()
      telemetry.current?.close(); retiredTelemetry.current.forEach(value => value.close())
    }
  }, [finishTelemetry])
  useLayoutEffect(() => {
    const collector = telemetry.current
    if (!motionRender || !collector || !arena.current || document.visibilityState !== 'visible') return
    const start = performance.now()
    const actual = renderedPositions(arena.current, heroElements.current)
    collector.recordCost(performance.now() - start)
    collector.arenaVisibility(actual.visible, performance.now())
    collector.commit(motionRender, actual.positions, performance.now(), actual.viewport)
    motion.current?.commit(motionRender)
    collector.flushFrameCost()
  }, [motionRender])
  useEffect(() => {
    const offline = () => {
      setOnline(false); controlConfirmed.current = false; latestFrame.current = null
      telemetry.current?.connection(false, performance.now())
      motion.current?.reset(); setMotionRender(undefined); socket.current?.close()
    }
    const onlineAgain = () => { setOnline(true); void refresh(); setSocketEpoch(value => value + 1) }
    window.addEventListener('offline', offline); window.addEventListener('online', onlineAgain)
    return () => { window.removeEventListener('offline', offline); window.removeEventListener('online', onlineAgain); refreshRequest.current?.abort() }
  }, [refresh])
  useEffect(() => { setActionError('') }, [lobby?.room?.id])
  const lobbyPhase = lobby?.phase
  useEffect(() => {
    if (lobbyPhase && lobbyPhase !== 'playing' && connection === 'conflict') {
      setConnection(current => current === 'conflict' ? 'connecting' : current)
    }
  }, [lobbyPhase, connection])
  useEffect(() => {
    const oldPhase = previousLobbyPhase.current
    previousLobbyPhase.current = lobby?.phase
    if (lobby?.phase === 'playing' || lobby?.phase === 'countdown') window.scrollTo(0, 0)
    if (lobby?.phase !== 'playing') { finishTelemetry(); setFrame(null); previous.current = null; facing.current.clear(); motion.current?.reset(); setMotionRender(undefined) }
    if (lobby?.phase === 'playing') { stopExplosionSounds(); if (oldPhase) sound('ready-tick') }
  }, [lobby?.phase])
  useEffect(() => {
    if (!lobby || catalog || !online) return
    const request = new AbortController()
    let retry: number | undefined
    const read = async () => {
      try { setCatalog(await api<Catalog>('/api/catalog', { signal: request.signal })) }
      catch { if (!request.signal.aborted) retry = window.setTimeout(() => void read(), 1500) }
    }
    void read()
    return () => { request.abort(); window.clearTimeout(retry) }
  }, [!!lobby, catalog, online])
  useEffect(() => {
    if (!lobby && !httpUnavailable) return
    const timer = window.setInterval(() => void refresh(false), 750)
    return () => clearInterval(timer)
  }, [lobby?.phase, httpUnavailable, refresh])
  useEffect(() => {
    if (!lobby || lobby.phase !== 'playing' || socket.current || !online || incompatibleWire.current) return
    prepareExplosionSounds(); stopExplosionSounds()
    const ownName = lobby.profile.nickname
    const protocol = location.protocol === 'https:' ? 'wss:' : 'ws:'
    const ws = new WebSocket(`${protocol}//${location.host}${tabContext}/ws?v=${WIRE_VERSION}`)
    socket.current = ws
    controlConfirmed.current = false
    setConnection(previous.current ? 'reconnecting' : 'connecting')
    let disposed = false
    let firstSnapshot = true
    let receivedSinceHeartbeat = false
    let reconnect: number | undefined
    ws.onmessage = event => {
      if (disposed || socket.current !== ws) return
      let next: Snapshot
      try { next = decodeSnapshot(event.data) } catch (error) {
        controlConfirmed.current = false
        if (error instanceof WireError && error.kind === 'version') {
          incompatibleWire.current = true; setConnection('incompatible'); ws.close(4406,'unsupported protocol')
        } else { setConnection('reconnecting'); ws.close(4002,'invalid snapshot') }
        return
      }
      if(lobby?.match_id && next.match_id!==lobby.match_id)return
      const accepted = previous.current
      if (!firstSnapshot && accepted?.match_id === next.match_id && (next.sequence <= accepted.sequence || next.at_us < accepted.at_us)) return
      reconnectAttempts.current = 0
      receivedSinceHeartbeat = true
      const resuming = firstSnapshot
      const before = previous.current
      if (firstSnapshot || next.match_id !== before?.match_id) {
        pendingSelection.current = 0
        selectedItem.current = next.equipment?.selected ?? 'small-medkit'
        if (next.match_id !== before?.match_id) actionCursor.current = 0
        firstSnapshot = false
      }
      if (before && before.server_epoch_id !== next.server_epoch_id) stopExplosionSounds()
      for (const kind of explosionCues(before, next, resuming)) playExplosion(kind)
      for (const cue of battleCues(before, next, ownName, lobby.profile.profile_id, resuming)) sound(cue)
      for (const cue of pickupSoundCues.current.observe(next, lobby.profile.profile_id ?? ownName, resuming)) sound(cue)
      const observedAt = performance.now()
      if (next.phase === 'playing' && telemetryConfig.current && (!telemetry.current || telemetry.current.matchID !== next.match_id)) {
        finishTelemetry()
        telemetry.current = new PlayableTelemetry({ base: tabContext, ownName, frame: motionFrame(next), configuration: telemetryConfig.current })
      }
      if (next.phase === 'playing') telemetry.current?.snapshot(motionFrame(next), observedAt)
      else finishTelemetry()
      if (!motion.current || resuming || next.match_id !== before?.match_id) {
        motion.current = new PlayableMotionRuntime(ownName, telemetry.current?.observeMotion)
        facing.current.clear()
      }
      motion.current.setObserver(telemetry.current?.observeMotion)
      for (const player of next.players) {
        const direction = player.held.at(-1)
        if (!facing.current.has(player.name) || player.name !== ownName) {
          facing.current.set(player.name, isDirection(direction) ? direction : facing.current.get(player.name) ?? 'down')
        }
      }
      actionCursor.current = Math.max(actionCursor.current, next.equipment?.action.cursor ?? 0)
      if (resuming) pendingSelection.current = next.equipment.action.cursor
      if ((next.equipment?.action.cursor ?? 0) >= pendingSelection.current) selectedItem.current = next.equipment?.selected ?? 'small-medkit'
      previous.current = next; latestFrame.current = next
      setFrame(next); setMotionRender(motion.current.ingest(motionFrame(next), observedAt))
      if (telemetry.current?.needsCheckpoint(observedAt)) {
        const start = performance.now()
        telemetry.current.checkpoint(motion.current.checkpoint(), observedAt)
        telemetry.current.recordCost(performance.now() - start)
      }
      if (resuming) telemetry.current?.connection(true, observedAt)
      controlConfirmed.current = true; setConnection('connected')
      if (resuming) {
        const own = next.players.find(player => player.name === ownName)
        // Reconcile the physical direction after a gap. One-shot actions are never replayed.
        if (own?.alive && next.phase === 'playing') {
          const desired = desiredDirection.current
          const moves = own.held.filter(isDirection).filter(direction => direction !== desired).map(direction => ({ direction, pressed: false }))
          if (desired && !own.held.includes(desired)) moves.push({ direction: desired, pressed: true })
          for (const move of moves) {
            const local = motion.current.input(move, motionFrame(next), performance.now())
            if (local) {
              telemetry.current?.input(local.cursor, move, undefined, performance.now())
              if (!sendCommand({ type: 'move', ...move, cursor: local.cursor },ws)) break
            }
          }
        }
      }
      if (next.phase === 'result' && resultSoundMatch.current !== next.match_id) {
        resultSoundMatch.current = next.match_id
        if (freshBattlePair(before, next, resuming)) sound(next.winner === ownName ? 'victory' : 'defeat')
      }
    }
    ws.onclose = event => {
      if (disposed || socket.current !== ws) return
      telemetry.current?.connection(false, performance.now())
      socket.current = null; latestFrame.current = null
      controlConfirmed.current = false
      motion.current?.reset(); setMotionRender(undefined)
      if (event.code === 4401) { endSession(); return }
      if (event.code === 4409) { setConnection('conflict'); return }
      if (event.code === 4406 || incompatibleWire.current) { incompatibleWire.current = true; setConnection('incompatible'); return }
      setConnection('reconnecting')
      void refresh(false)
      reconnect = window.setTimeout(() => setSocketEpoch(value => value + 1), reconnectDelay(reconnectAttempts.current++))
    }
    const heartbeat = window.setInterval(() => {
      if (ws.readyState !== WebSocket.OPEN) return
      if (!receivedSinceHeartbeat) { controlConfirmed.current = false; setConnection('reconnecting'); ws.close(); return }
      receivedSinceHeartbeat = false
      sendCommand({ type: 'heartbeat' },ws)
    }, 5000)
    return () => {
      disposed = true; window.clearInterval(heartbeat); window.clearTimeout(reconnect)
      ws.close()
      if (socket.current === ws) socket.current = null
      controlConfirmed.current = false; latestFrame.current = null; motion.current?.reset(); setMotionRender(undefined)
    }
  }, [lobby?.phase, lobby?.match_id, lobby?.profile.nickname, socketEpoch, refresh, endSession, online, sendCommand])
  useEffect(() => {
    if (!frame || !motion.current) return
    let id = 0
    const render = (rafMS: number) => {
      const now = performance.now()
      telemetry.current?.tick(now, rafMS)
      const current = latestFrame.current
      if (current && motion.current) {
        const rendered = motion.current.render(motionFrame(current), now)
        telemetry.current?.modelFrame(rendered)
        setMotionRender(rendered)
      }
      id = requestAnimationFrame(render)
    }
    id = requestAnimationFrame(render)
    return () => cancelAnimationFrame(id)
  }, [frame?.match_id])
  const confirmedFrame = frame && (!lobby?.match_id || lobby.match_id === frame.match_id) ? frame : null
  const eliminated = confirmedFrame?.players.some(player => player.name === profileName && !player.alive) === true
  const battleInputStopped = eliminated || confirmedFrame?.phase === 'result'
  const quickSpectating = lobby?.room?.kind === 'quick' && lobby.phase === 'playing' && confirmedFrame?.phase === 'playing' && eliminated
  useEffect(() => {
    if (!controls.current || lobby?.phase !== 'playing' || battlePanelOpen || battleInputStopped) return
    const ownName = lobby.profile.nickname
    const send = sendCommand
    const move = (direction: Direction, pressed: boolean) => {
      const current = latestFrame.current
      if (!controlConfirmed.current || !navigator.onLine || current?.phase !== 'playing' || !motion.current || !current.players.some(player => player.name === ownName && player.alive)) return
      const now = performance.now()
      const local = motion.current.input({ direction, pressed }, motionFrame(current), now)
      if (local) {
        const timing = inputTiming.current && now - inputTiming.current.handlerMS < 50 ? inputTiming.current : undefined
        telemetry.current?.input(local.cursor, { direction, pressed }, timing, now)
        send({ type: 'move', direction, pressed, cursor: local.cursor })
      } else telemetry.current?.rejectedInput()
    }
    const input = new InputControls({
      targets: { controls: controls.current, keyboard: window, lifecycle: window, visibility: document },
      onDirectionChange: direction => {
        if (desiredDirection.current !== null) move(desiredDirection.current, false)
        if (direction !== null) { move(direction, true); facing.current.set(ownName, direction) }
        desiredDirection.current = direction
      },
      onAction: action => {
        const current = latestFrame.current
        if (!controlConfirmed.current || !navigator.onLine || current?.phase !== 'playing' || !current.players.find(player => player.name === ownName)?.alive) return
        if (action === 'bomb') send({ type: 'bomb', cursor: ++actionCursor.current })
        else if (action === 'next-item') return
        else if(current.equipment.selected&&(current.equipment.items??[]).some(item=>item.code===current.equipment.selected&&item.uses>0)){send({type:'use_item',item:current.equipment.selected,cursor:++actionCursor.current})}
      },
    })
    return () => { input.dispose(); desiredDirection.current = null }
  }, [lobby?.phase, lobby?.profile.nickname, battlePanelOpen, battleInputStopped, sendCommand])

  quickShortcut.current=(event:KeyboardEvent)=>{
      if(event.key!=='Enter'||event.repeat||event.isComposing||event.altKey||event.ctrlKey||event.metaKey||event.shiftKey||document.querySelector('dialog[open]')||!(event.target instanceof Element)||event.target.closest('input,textarea,select,button,a,summary,[contenteditable]:not([contenteditable="false"])'))return
      if(!quickSpectating || !lobby?.room || !confirmedFrame || entry.busy || quick.busy || quick.visible || roomBusy || entryReason)return
      event.preventDefault();entry.enter(quick.locationCode,{room_id:lobby.room.id,match_id:confirmedFrame.match_id})
  }
  useEffect(()=>{const listener=(event:KeyboardEvent)=>quickShortcut.current(event);window.addEventListener('keydown',listener);return()=>window.removeEventListener('keydown',listener)},[])
  const sessionEpoch = accountEpoch.current
  const profileID = lobby?.profile.profile_id
  const checkout = useCrystalCheckout({
    adapter: distribution.payments,
    provider: distribution.paymentsProvider,
    owner: profileID ? `${sessionEpoch}:${profileID}` : undefined,
    online: online && !httpUnavailable && connection !== 'incompatible',
    isCurrentSession: () => hadSession.current && accountEpoch.current === sessionEpoch,
    api,
    refresh,
  })

  const login = async (event: FormEvent) => {
    event.preventDefault()
    if (incompatibleWire.current || loginInFlight.current) return
    ++accountEpoch.current
    loginInFlight.current = true
    setLoginBusy(true)
    ++refreshSequence.current; refreshRequest.current?.abort(); refreshRequest.current = null
    try {
      let profile: Profile
      if (distribution.auth.kind === 'nickname') {
        profile = await api<Profile>('/api/login', { method: 'POST', body: JSON.stringify({ nickname }) })
      } else {
        const proof = await distribution.auth.requestProof()
        if (proof === null) return
        profile = await api<Profile>('/api/login/provider', providerRequest(distribution.authProvider, proof))
      }
      loginInFlight.current = false
      hadSession.current = true; setHTTPUnavailable(false); setConnection('connecting')
      setHomeView('world')
      if (pendingInvite === null) setLobby({ profile, phase: 'rooms', price: 3, players: [], room: null, rooms: [], message: '', arena_code: 'fields-1', arena_locked: false }); setNotice('')
      await refresh()
    } catch (e) {
      if (distribution.auth.kind === 'nickname') {
        setError(e instanceof HttpError && e.status === 400 ? 'Имя: 2–24 символа — латиница, кириллица, цифры, пробел, дефис или _.' : e instanceof Error ? e.message : 'Ошибка входа')
      } else {
        setError('Вход через площадку не подтверждён. Можно попробовать снова.')
      }
    } finally {
      loginInFlight.current = false
      setLoginBusy(false)
    }
  }
  const roomAction = async (path: string, body: object = {}, onAccepted?: () => void) => {
    if (roomBusy || !online || connection === 'conflict') return false
    setRoomBusy(true); setActionError('')
    try { await api(path, { method: 'POST', body: JSON.stringify(body) }); onAccepted?.(); sound('ui-click'); await refresh(); return true }
    catch (e) { setActionError(e instanceof Error ? e.message : 'Действие не выполнено.'); return false }
    finally { setRoomBusy(false) }
  }
  const toggleReady = () => void roomAction('/api/ready')
  const closeResults = () => {
    setHomeView(lobby?.room?.kind==='friend'?'rooms':'world')
    const matchID = focusedMatch || lobby?.last_result?.match_id || ''
    sessionStorage.removeItem(`bombers-result-target:${profileName}`);sessionStorage.removeItem(resultOriginKey);setResultTarget('');setAddressedResult(null)
    sessionStorage.setItem('bombers-dismissed-result', matchID)
    setDismissedResult(matchID)
    setActionError('')
    window.scrollTo(0, 0)
  }
  const replayResult = async () => {
    if(focusedKind!=='quick'){closeResults();return}
    closeResults();setHomeView('world');entry.enter(quick.locationCode)
  }

  const releaseCurrent = (play:boolean)=>{
    if(quickSpectating&&lobby?.room&&confirmedFrame)entry.enter(quick.locationCode,{room_id:lobby.room.id,match_id:confirmedFrame.match_id},play)
  }
  const leaveRoom = () => {
    if (!online || connection === 'conflict') return
    const inBattle = lobby?.phase === 'playing'
    if(quickSpectating){releaseCurrent(false);return}
    const leftMatch = inBattle && eliminated && lobby.room?.kind === 'friend' && confirmedFrame?.phase === 'playing' ? confirmedFrame.match_id : undefined
    void roomAction('/api/rooms/leave', { forfeit: inBattle,room_id:lobby?.room?.id,match_id:confirmedFrame?.match_id||lobby?.match_id||undefined },
      leftMatch ? () => leaveSpectatedMatch(leftMatch) : undefined)
  }
    const connectionNotice = !online
    ? 'Нет связи. Отключение не ставит матч на паузу. Действия недоступны до подключения.'
    : connection === 'incompatible'
      ? 'Версия игры изменилась. Обнови страницу, чтобы продолжить.'
    : connection === 'conflict' && lobby?.phase === 'playing'
      ? 'Управление открыто в другой вкладке. Закрой её и подключись здесь.'
      : lobby?.phase === 'playing' && connection !== 'connected'
        ? 'Восстанавливаем связь с матчем. На поле последнее полученное состояние. Ожидаем ответ сервера.'
        : httpUnavailable ? 'Сервер временно недоступен. Повторяем подключение; профиль сохранён.' : ''
  const connectionBanner = connectionNotice && <div className="connection-banner" role="status" aria-label="Состояние соединения"><span>{connectionNotice}</span>{connection === 'incompatible' && <button className="secondary" onClick={() => window.location.reload()}>Обновить игру</button>}{online && connection === 'conflict' && <button className="secondary" onClick={() => setSocketEpoch(value => value + 1)}>Подключиться здесь</button>}</div>
  const inviteBanner = pendingInvite !== null && !inviteJoined && <section className="invite-entry-status" aria-label="Приглашение в комнату">
    {inviteError ? <p role="alert">{inviteError}</p> : <p role="status">Входим в комнату по приглашению…</p>}
    {inviteError && <button type="button" onClick={() => setInviteError('')}>Повторить</button>}
    {(inviteError || !inviteRequest.current) && <button type="button" onClick={clearInvitation}>Закрыть приглашение</button>}
  </section>
  if (!lobby) return <main className="login original-login menu-polish app-frame"><div className="login-layout"><section className="login-card">
    <Brand/><h1>Вход в игру</h1>{pendingInvite !== null ? <div className="invite-login-context">
      {invitePreviewError ? <><p role="alert">{invitePreviewError}</p>
        <button type="button" onClick={() => retryInvitePreview(value => value + 1)}>Проверить ссылку</button></>
        : <><p>Тебя пригласили сыграть с друзьями.</p>{invitePreview
          ? <p><b>{invitePreview.title}</b><br /><small>#{invitePreview.short_code} · {invitePreview.location_code === 'castle' ? 'Замок' : 'Поля'}</small></p>
          : <p role="status">{online ? 'Ищем комнату…' : 'Проверим ссылку, когда восстановится связь.'}</p>}</>}
      <button type="button" onClick={clearInvitation}>На главную</button>
    </div> : <p className="arena-login-note">2–4 игрока · каждый за себя</p>}
    {notice && <p role="status">{notice}</p>}
    {connectionBanner}
    {(pendingInvite === null || invitePreview) && (distribution.auth.kind === 'nickname' ? <form onSubmit={login}><label htmlFor="nick">Имя игрока</label><input id="nick" value={nickname} onChange={event => setNickname(event.currentTarget.value)} minLength={2} maxLength={24} autoComplete="nickname" aria-describedby={error?'nickname-hint nickname-error':'nickname-hint'} autoFocus /><p id="nickname-hint" className="field-hint">2–24 символа. Твой прогресс сохраняется под этим именем.</p>{error && <p id="nickname-error" className="error" role="alert">{error}</p>}<button disabled={loginBusy || connection === 'incompatible'}>{loginBusy ? 'Входим…' : pendingInvite !== null ? 'Войти в комнату' : 'Войти'}</button></form>
      : distribution.auth.available?.() === false
      ? <p role="status">Вход через площадку недоступен.</p>
      : <form onSubmit={login}>
        {error && <p className="error" role="alert">{error}</p>}
        <button disabled={loginBusy || !online || connection === 'incompatible'}>
          {loginBusy ? 'Входим…' : distribution.auth.label}
        </button>
      </form>)}
  </section><figure className="login-preview"><img src="/ui/arena/fields.webp" alt="Джо и робот на арене среди стен, ящиков и бомб."/></figure></div></main>
  const activeResult = focusedMatch ? (lobby.last_result?.match_id===focusedMatch?lobby.last_result:addressedResult?.match_id===focusedMatch?addressedResult:null) : null
  const canViewResults = !entry.busy && !quick.visible && activeResult && !releasedMatches.current.ids.has(activeResult.match_id) && activeResult.participants !== undefined && !lobby.profile.ready &&
    lobby.auto_ready_remaining_ms == null && lobby.phase !== 'playing' && lobby.phase !== 'countdown' && lobby.phase !== 'gathering'
  const notifications = mvpPresentation.notifications ? <NotificationCenter key={lobby.profile.nickname} api={api} online={online} catalog={catalog} profileVersion={lobby.profile.version} refresh={refresh} /> : null
  const intro = entry.intro && <ControlsIntro first={entry.intro==='play'} busy={entry.busy} error={entry.error} onConfirm={()=>void entry.confirm()} onClose={entry.close}/>
  if (canViewResults && activeResult && dismissedResult !== activeResult.match_id) return <>{connectionBanner}{inviteBanner}<ResultsScreen result={activeResult} profile={lobby.profile} catalog={catalog} quick={focusedKind==='quick'} inRoom={!!lobby.room && lobby.room.kind === 'friend'} price={lobby.price} busy={roomBusy || entry.busy || quick.busy || !online || connection === 'incompatible' || lobby.room?.kind === 'quick'} error={entry.error || error || actionError} onPrepare={closeResults} onReplay={() => void replayResult()} notifications={notifications} />{intro}</>
  if(focusedMatch&&!activeResult&&!quick.visible&&!entry.busy&&!['playing','countdown','gathering'].includes(lobby.phase))return <main className="quick-results menu-polish app-frame">{inviteBanner}<h1>Сохраняем результат</h1><p role="status">Ждём подтверждения наград.</p>{connectionBanner}<button onClick={closeResults}>На главную</button></main>
  if (lobby.phase !== 'playing' && lobby.phase !== 'result' && lobby.phase !== 'countdown') return <><QuickHome key={profileName} guidanceBlocked={!!entry.intro || pendingInvite !== null}
    profile={lobby.profile} catalog={catalog} inRoom={!!lobby.room && lobby.room.kind !== 'quick'} initialView={homeView} roomTitle={lobby.room?.title} roomLocation={lobby.room?.kind === 'friend' ? lobby.room.location_code : undefined} locationCode={quick.locationCode} onLocationChange={selectQuickLocation} price={lobby.price} busy={roomBusy || entry.busy || quick.busy || quick.visible || !online || httpUnavailable || connection === 'incompatible'}
    banner={connectionBanner} inviteNotice={inviteBanner} error={entry.error || actionError || error} onQuick={async location=>enterQuick(location)} onHelp={entry.help} onCharacter={async(code,operationID)=>{await api('/api/character',{method:'POST',body:JSON.stringify({character_code:code,operation_id:operationID})});await refresh()}}
    onShopStage={async(phase,state)=>{const owner=lobby.profile.profile_id,epoch=accountEpoch.current;const saved=await api<{state:number}>('/api/profile/shop-onboarding',{method:'POST',body:JSON.stringify({phase,state})});if(saved.state!==1&&saved.state!==2)throw new Error('Ответ не подтверждён');if(epoch!==accountEpoch.current)throw new Error('Сессия изменилась');setLobby(current=>current&&current.profile.profile_id===owner?{...current,profile:{...current.profile,[phase==='intro'?'shop_intro_state':'shop_offer_state']:Math.max(current.profile[phase==='intro'?'shop_intro_state':'shop_offer_state']??0,saved.state)}}:current)}}
    notifications={notifications}

    rooms={(createRequest, locationCode, onLocationChange) => lobby.room && lobby.room.kind !== 'quick' ? <RoomPreparation key={lobby.room.id} room={lobby.room} inviteToken={lobby.room_invite_token} players={lobby.players} ownName={lobby.profile.nickname} ready={lobby.profile.ready} energy={lobby.profile.energy} recovery={lobby.profile.energy_recovery} price={lobby.price} message={lobby.message} autoReadyMS={lobby.auto_ready_remaining_ms} busy={roomBusy || connection === 'incompatible'} onReady={toggleReady} onLeave={leaveRoom} /> : <RoomBrowser playerLevel={lobby.profile.level} catalog={catalog} locationCode={locationCode} onLocationChange={onLocationChange} createRequest={createRequest} rooms={lobby.rooms} onQuick={async location=>enterQuick(location)} mutate={(path, body) => api(path, { method: 'POST', body: JSON.stringify(body) })} refresh={refresh} />}
    content={catalog && <PlayableContent catalog={catalog} profile={lobby.profile} checkout={checkout} arenaCode={lobby.arena_code} locked={lobby.arena_locked} ready={lobby.profile.ready} inRoom={!!lobby.room} mutate={(path, body) => api(path, { method: 'POST', body: JSON.stringify(body) })} refresh={refresh} />}
  />{quick.visible && <QuickSearchDialog {...quick} online={online && !httpUnavailable && connection !== 'incompatible' && connection !== 'conflict'} onCancel={() => void quick.cancel()} onRetry={() => void quick.start()} />}{intro}</>
  const preparing = lobby.phase === 'countdown'
  const displayFrame = preparing ? lobby.preview : confirmedFrame
  const artMatchID = displayFrame?.match_id ?? lobby.match_id
  if (artMatchID && !matchArtwork.current.has(artMatchID))
    matchArtwork.current.set(artMatchID, artworkReady() ? 'hd' : 'legacy')
  const matchArtMode = artMatchID ? matchArtwork.current.get(artMatchID)! : 'legacy'
  const theme = arenaTheme(displayFrame?.arena_code ?? lobby.arena_code, catalog)
  const arenaArtwork = {
    backgroundImage: artworkBackground(`world.${theme}.ground`, matchArtMode),
    '--art-wall': artworkBackground(`world.${theme}.wall`, matchArtMode),
    '--art-crate': artworkBackground(`world.${theme}.crate`, matchArtMode),
  } as CSSProperties
  const own = displayFrame?.players.find(player => player.name === lobby.profile.nickname)
  const saved = lobby.last_result?.match_id === displayFrame?.match_id ? lobby.last_result : undefined
  const canAct = online && connection === 'connected' && !!own?.alive && displayFrame?.phase === 'playing'
  const canControl = canAct && !battlePanelOpen
  return <main className={`game original-game app-frame ${preparing ? 'game-preparing' : ''}`} data-phase={lobby.phase} data-connection={online ? connection : 'offline'} ref={controls}>{inviteError && inviteBanner}
    <ArtModeContext.Provider value={matchArtMode}><OriginalBattle frame={displayFrame} profile={lobby.profile} catalog={catalog} preparing={preparing} countdown={countdown} canControl={canControl}
      requeue={quickSpectating?<section className="quick-spectator">{!entryReason&&!entry.busy&&!quick.busy&&!roomBusy&&<p className="quick-enter-prompt">Enter — начать новый матч.</p>}<p>Итоговые награды начисляются после завершения боя.</p><QuickEntryButton energy={lobby.profile.energy} recovery={lobby.profile.energy_recovery} price={lobby.price} busy={entry.busy||quick.busy||quick.visible||roomBusy} reason={entryAvailable<lobby.price?undefined:entryReason} label="Новый матч" onPlay={()=>releaseCurrent(true)}/>{entry.error&&<p role="alert" className="error">{entry.error}</p>}</section>:undefined} onPanelChange={setBattlePanelOpen} onLeave={leaveRoom} busy={roomBusy || !online || connection === 'conflict'} warning={connectionBanner} error={entry.error || actionError || error}
      arena={<div className={`arena arena-${theme}`} data-art-mode={matchArtMode} data-art-ready={artworkReady()} style={arenaArtwork} aria-label="Игровая арена" ref={arena}>
      <div className="tiles">{displayFrame?.tiles.map(tile => { const icon = bonusIcon(tile.bonus); return <i key={`${tile.x}-${tile.y}`} className={`tile tile-${tile.kind}`} title={icon?.label}>{icon && <><img src={artworkSource(`world.bonus.${tile.bonus}`, matchArtMode)} alt={`Бонус: ${icon.label}`} />{tile.bonus === 'gold' && matchArtMode === 'hd' && <b className="bonus-quantity">1</b>}</>}</i> })}</div>
      {displayFrame?.fires.map((fire, index) => <i className={`fire fire-${fire.sprite}`} data-sprite={fire.sprite} key={`${fire.x}-${fire.y}-${index}`} style={{ left: `${fire.x / arenaColumns * 100}%`, top: `${fire.y / arenaRows * 100}%`, backgroundImage: artworkBackground(`world.fire.${fire.sprite}`, matchArtMode) }} />)}
      {displayFrame?.bombs.map((bomb, index) => <i className={`bomb ${bomb.kind === 'dynamite' ? 'dynamite' : ''}`} data-kind={bomb.kind} key={`${bomb.x}-${bomb.y}-${index}`} style={{ ...positionStyle(bomb.x, bomb.y), backgroundImage: artworkBackground(bomb.kind === 'dynamite' ? 'world.dynamite' : 'world.bomb', matchArtMode) }} />)}
      {displayFrame?.mines?.map((mine, index) => <i className="mine" key={index} style={{ ...positionStyle(mine.x, mine.y), opacity: mine.opacity, backgroundImage: artworkBackground('world.mine', matchArtMode) }} />)}
      {displayFrame?.players.map(player => {
        const projected = preparing ? undefined : player.name === lobby.profile.nickname ? motionRender?.own : motionRender?.opponents.get(player.name)
        const direction = facing.current.get(player.name) ?? 'down'
        const invulnerable = player.alive && displayFrame.phase === 'playing' && player.invulnerable_until_us > displayFrame.at_us
        const health = player.alive ? player.health : 0
        const botSuffix = participantTypeSuffix(player.bot_type)
        const botNameStyle = botSuffix ? {
          left: player.x < 1 ? '2px' : player.x > arenaColumns - 2 ? 'auto' : undefined,
          right: player.x > arenaColumns - 2 ? '2px' : player.x < 1 ? 'auto' : undefined,
          top: player.y < 1 ? 'calc(100% + 2px)' : undefined,
          bottom: player.y < 1 ? 'auto' : undefined,
        } : undefined
        return <div className={`hero ${player.alive ? '' : 'hero-dead'} ${player.camouflage ? 'hero-camouflage' : ''} ${invulnerable ? 'hero-invulnerable' : ''}`} data-invulnerable={invulnerable} aria-label={`${participantName(player.name,player.bot_type)}, здоровье ${health}${invulnerable ? ', временная неуязвимость' : ''}`} data-character={player.character} data-direction={direction} key={player.name} ref={node => { if (node) heroElements.current.set(player.name, node); else heroElements.current.delete(player.name) }} style={positionStyle(projected?.x ?? player.x, projected?.y ?? player.y)}>
          <div className="hero-sprite" aria-hidden="true"><HeroLayers character={player.character} colorCode={player.color_code} direction={direction} /></div><b className={botSuffix?'hero-bot-name':undefined} title={participantName(player.name,player.bot_type)} style={botNameStyle}>{botSuffix?<><span className="hero-name-prefix">{player.name}</span><span className="hero-type-suffix">{botSuffix}</span></>:player.name}</b><span>{health}</span>
        </div>
      })}
      {displayFrame?.smoke?.map(cloud => {
        const age = Math.max(0, (displayFrame.at_us - cloud.starts_at_us) / 1e6)
        const size = age < 10 ? 2.375 * (1 + age / 10) : 4.75 * (1 + .2 * Math.min(110, age - 10) / 110)
        const opacity = age < 10 ? 1 : age < 120 ? 1 - .05 * (age - 10) / 110 : .95 * Math.max(0, 1 - (age - 120) / 10)
        return <i className="smoke-cloud" key={cloud.id} style={{ ...positionStyle(cloud.x, cloud.y), width: `${size / 17 * 100}%`, height: `${size * 93 / 95 / 11 * 100}%`, opacity, backgroundImage: artworkBackground('world.smoke', matchArtMode) }} />
      })}
      {displayFrame?.phase === 'result' && <div className="result"><h2>{displayFrame.winner ? `${participantName(displayFrame.winner,displayFrame.players.find(player=>player.name===displayFrame.winner)?.bot_type)} побеждает` : 'Никто не выжил'}</h2>{saved ? <RewardDetails result={saved} /> : <p>Результат сохраняется…</p>}<p>Готовим подтверждённый итог…</p></div>}
    </div>}
      touch={<div className="touch" aria-label="Сенсорное управление">
      <button data-direction="up" data-input-direction="up" aria-label="Вверх" disabled={!canControl}>↑</button>
      <button data-direction="left" data-input-direction="left" aria-label="Влево" disabled={!canControl}>←</button>
      <button data-action="bomb" data-input-action="bomb" aria-label="Бомба" disabled={!canControl}><img src={artworkSource('world.bomb', matchArtMode)} alt="" /></button>
      <button data-direction="right" data-input-direction="right" aria-label="Вправо" disabled={!canControl}>→</button>
      <button data-direction="down" data-input-direction="down" aria-label="Вниз" disabled={!canControl}>↓</button>
    </div>}

    /></ArtModeContext.Provider>{intro}
  </main>
}
