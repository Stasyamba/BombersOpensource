import { EnergyAvailability } from './ui/gentle/EnergyAvailability'
import type { EnergyRecovery } from './ui/original/energy'
import { participantName } from './ui/participantName'
import { useEffect, useState, type FormEvent } from 'react'
import { HeroLayers } from './ui/original/HeroLayers'
import { arenaLabel } from './ui/original/locations'
import type { Catalog } from './PlayableContent'
import { RoomInvitation } from './RoomInvitation'

export type Room = { id: string; kind?: 'quick' | 'friend'; short_code: string; title: string; location_code: string; private: boolean; capacity: number; started: boolean; member_count: number; arena_code: string }
export type Member = { bot_type?: string; nickname: string; ready: boolean; character_code: string; level: number; color: string; color_code?: string }
type Mutate = (path: string, body: object) => Promise<unknown>

// Interpolate only the visible timer; the server alone changes match phase.
export function useRemaining(milliseconds?: number | null) {
  const [remaining, setRemaining] = useState(milliseconds ?? null)
  useEffect(() => {
    setRemaining(milliseconds ?? null)
    if (milliseconds == null) return
    const started = performance.now()
    const timer = window.setInterval(() => setRemaining(Math.max(0, milliseconds - (performance.now() - started))), 100)
    return () => window.clearInterval(timer)
  }, [milliseconds])
  return remaining
}

export function RoomBrowser({ rooms, mutate, refresh, onQuick, createRequest = 0, catalog, locationCode = 'fields', onLocationChange, playerLevel = 1 }: { rooms: Room[]; mutate: Mutate; refresh: () => Promise<void>; onQuick: (locationCode: string) => Promise<boolean>; createRequest?: number; catalog?: Catalog | null; locationCode?: string; onLocationChange?: (code: string) => void; playerLevel?: number }) {
  const locations = catalog?.locations?.length ? catalog.locations : [{ code: 'fields', name: 'Поля', required_level: 1 }]
  const eligible = locations.filter(value => playerLevel >= (value.required_level ?? 1))
  const location = eligible.find(value => value.code === locationCode) ?? eligible[0] ?? locations[0]
  const visibleRooms = rooms.filter(room => room.location_code === location?.code)
  const [creating, setCreating] = useState(false)
  useEffect(() => { if (createRequest > 0) setCreating(true) }, [createRequest])
  const [title, setTitle] = useState('')
  const [privateRoom, setPrivateRoom] = useState(false)
  const [password, setPassword] = useState('')
  const [joining, setJoining] = useState<Room | null>(null)
  const [joinPassword, setJoinPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const execute = async (path: string, body: object) => {
    if (busy) return
    setBusy(true); setError('')
    try { await mutate(path, body); await refresh() }
    catch (error) { setError(error instanceof Error ? error.message : 'Не удалось войти в комнату.') }
    finally { setBusy(false) }
  }
  const create = (event: FormEvent) => {
    event.preventDefault()
    void execute('/api/rooms/create', { title, location_code: location.code, private: privateRoom, password: privateRoom ? password : '', capacity: 4 })
  }
  const join = (room: Room) => {
    setError('')
    if (room.private) { setJoining(room); setJoinPassword('') }
    else void execute('/api/rooms/join', { room_id: room.id, password: '' })
  }
  return <section className="room-browser" aria-label="Список комнат">
    <aside className="arena-room-sidebar"><div className="room-actions"><button className="arena-room-quick" disabled={busy} onClick={() => void onQuick(location.code)}>Быстрая игра</button><button className="secondary quick-primary" aria-expanded={creating} disabled={busy} onClick={() => { setCreating(!creating); setJoining(null); setError('') }}>Создать комнату</button></div>
    {locations.length > 1 && <label className="room-location">Локация <select aria-label="Локация" value={location.code} disabled={busy} onChange={event => { onLocationChange?.(event.target.value); setJoining(null); setJoinPassword(''); setError('') }}>{locations.map(value => <option key={value.code} value={value.code} disabled={playerLevel < value.required_level}>{value.name}{playerLevel < value.required_level ? ` · с ${value.required_level}-го уровня` : ''}</option>)}</select></label>}
    <img className="arena-room-preview" src={`/ui/location-previews/${location.code}.png`} alt={`Арена: ${location.name}`}/><p className="content-note">Локация: {location.name} · 2–4 игрока · 3 энергии за матч</p></aside><div className="arena-room-content">
    {creating && <form className="room-create" aria-label="Создание комнаты" onSubmit={create}><h2>Создать комнату</h2>
      <label htmlFor="room-title">Название комнаты</label><input id="room-title" value={title} onChange={event => setTitle(event.target.value)} placeholder="Комната с коротким кодом" disabled={busy} autoFocus />
      <small>До 40 символов. Можно оставить пустым.</small>
      <label className="room-checkbox"><input type="checkbox" checked={privateRoom} onChange={event => setPrivateRoom(event.target.checked)} disabled={busy} />Вход по паролю</label>
      {privateRoom && <><label htmlFor="room-password">Пароль комнаты</label><input id="room-password" type="password" autoComplete="new-password" value={password} onChange={event => setPassword(event.target.value)} required disabled={busy} /><small>От 4 до 64 символов. Регистр и пробелы имеют значение.</small></>}
      <div className="room-actions"><button className="quick-primary" disabled={busy}>{busy ? 'Создаём…' : 'Создать и войти'}</button><button type="button" disabled={busy} onClick={()=>{setCreating(false);setError('')}}>Отмена</button></div>
    </form>}
    {joining && <form className="room-join" aria-label="Вход по паролю" onSubmit={event => { event.preventDefault(); void execute('/api/rooms/join', { room_id: joining.id, password: joinPassword }) }}>
      <strong>{joining.title} <small>#{joining.short_code}</small></strong><label htmlFor="join-password">Пароль для входа</label><input id="join-password" type="password" autoComplete="current-password" value={joinPassword} onChange={event => setJoinPassword(event.target.value)} disabled={busy} required autoFocus />
      <div className="room-actions"><button disabled={busy}>Войти в комнату</button><button type="button" className="secondary" disabled={busy} onClick={() => setJoining(null)}>Отмена</button></div>
    </form>}
    {error && <p className="error" role="alert">{error}</p>}
    <div className="room-list-heading"><h2>Комнаты</h2><span>{visibleRooms.length}</span></div>
    {visibleRooms.length === 0 ? <p className="room-empty">Пока нет комнат. Создай комнату для друзей или начни быструю игру — она сама подберёт соперников.</p> : <ul className="room-list">{visibleRooms.map(room => <li key={room.id} data-room-id={room.id}>
      <div className="room-title"><b>{room.title}</b><small>#{room.short_code} · {arenaLabel(room.arena_code, catalog)} · {room.private ? 'По паролю' : 'Открытая'}</small></div>
      <div className="room-occupancy"><b>{room.member_count}/{room.capacity}</b><small>{room.started ? 'Идёт матч' : room.member_count >= room.capacity ? 'Мест нет' : 'Ожидает игроков'}</small></div>
      <button className="secondary" disabled={busy || room.started || room.member_count >= room.capacity} onClick={() => join(room)} aria-label={`Войти: ${room.title}, ${room.short_code}`}>Войти</button>
    </li>)}</ul>}
  </div></section>
}

export function RoomPreparation({ room, players, ownName, ready, price, message, autoReadyMS, busy, energy, recovery, inviteToken, onReady, onLeave }: { room: Room; players: Member[]; ownName: string; ready: boolean; price: number; message: string; autoReadyMS?: number | null; busy: boolean; energy?:number; recovery?:EnergyRecovery; inviteToken?: string; onReady: () => void; onLeave: () => void }) {
  const remaining = useRemaining(autoReadyMS)
  const [invite, setInvite] = useState(false)
  const canInvite = !!inviteToken && !room.started && room.kind !== 'quick'
  useEffect(() => {
    if (!canInvite || players.length >= room.capacity) setInvite(false)
  }, [canInvite, players.length, room.capacity, room.id])
  return <section className="lobby-card room-preparation" aria-label="Подготовка матча">
    <div className="price">Готовность <strong>{price} энергии</strong></div><p role="status">{message}</p>
    <div className="slots">{Array.from({ length: room.capacity }, (_, i) => {
      const player = players[i]
      return <div className={`slot ${player?.ready ? 'slot-ready' : ''}`} key={player?.nickname ?? i} data-member={player?.nickname}>
        {player ? <><div className="slot-portrait" aria-hidden="true"><HeroLayers character={player.character_code} colorCode={player.color_code} /></div><div><b><i className="member-marker" style={{ backgroundColor: player.color }} aria-hidden="true" />{participantName(player.nickname,player.bot_type)}{player.nickname === ownName ? ' · ты' : ''}</b><span>{player.ready ? 'Готов' : 'Выбирает комплект'}</span><small>Уровень {player.level}</small></div></> : <button type="button" className="room-slot-invite" disabled={!canInvite}
          onClick={() => setInvite(true)}>
          <span className="room-slot-plus" aria-hidden="true">+</span><b>Пригласить</b><small>Свободное место</small>
        </button>}
      </div>
    })}</div>
    {invite && canInvite && players.length < room.capacity && <RoomInvitation room={room} token={inviteToken} onClose={() => setInvite(false)} />}
    {remaining !== null && !ready && <p className="auto-ready" role="timer">Автоготовность через {Math.ceil(remaining / 1000)} с</p>}
    {ready && <p className="content-note">3 энергии зарезервированы. Выход до старта вернёт резерв.</p>}
    {energy!==undefined&&<EnergyAvailability energy={energy} recovery={recovery} price={price}/>}<div className="room-actions"><button onClick={onReady} disabled={ready || busy || !ready&&(recovery?.available_units??energy??price)<price}>{ready ? 'Готовность принята' : 'Готов'}</button><button className="secondary" onClick={onLeave} disabled={busy}>Выйти из комнаты</button></div>
  </section>
}
