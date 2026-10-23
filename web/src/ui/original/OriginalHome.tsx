import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { itemNames, pendingContent, type Catalog } from '../../PlayableContent'
import { ProfileProgressPanel, type ResultProfile } from '../../PlayableResults'
import { energyDuration, remainingEnergyMS, type EnergyRecovery } from './energy'
import { currentSoundEnabled, setSoundEnabled, soundChange } from './sound'
import './original.css'
import { HeroLayers, currentHeroColor } from './HeroLayers'

const asset = (path: string) => `/original/${path}`
type HomeProfile = ResultProfile & { energy_recovery?: EnergyRecovery }
type Modal = 'profile' | 'gear' | 'help' | null
const locations = [
  ['field', 240, 249], ['mine', 0, 270], ['castle', 477, 247], ['sea', 664, 221],
  ['snowpeak', 355, 120], ['ufo', 194, 124], ['rocket', 623, 25], ['lostsatelite', 372, 0], ['moon', 124, 10],
] as const

export function SoundControl({ compact = false }: { compact?: boolean }) {
  const [enabled, update] = useState(currentSoundEnabled)
  useEffect(() => { const read = () => update(currentSoundEnabled()); window.addEventListener(soundChange, read); return () => window.removeEventListener(soundChange, read) }, [])
  return <button type="button" className={`original-sound ${compact ? 'original-sound-compact' : ''}`} aria-label="Звуковые эффекты" aria-pressed={enabled}
    title={enabled ? 'Выключить звук' : 'Включить звук'} onClick={() => setSoundEnabled(!enabled)}>
    <svg viewBox="0 0 24 24" aria-hidden="true" width="24" height="24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round"><path d="M11 4 6 8H3v8h3l5 4Z"/>{enabled?<><path d="M15 8a6 6 0 0 1 0 8"/><path d="M18 4a11 11 0 0 1 0 16"/></>:<path d="m16 9 5 6m0-6-5 6"/>}</svg>
    {!compact && <span>Звук {enabled ? 'включён' : 'выключен'}</span>}
  </button>
}

function useRecovery(recovery?: EnergyRecovery) {
  const [elapsed, setElapsed] = useState(0)
  useEffect(() => {
    setElapsed(0)
    if (!recovery || recovery.next_unit_in_ms === null) return
    const at = performance.now()
    const timer = window.setInterval(() => setElapsed(performance.now() - at), 250)
    return () => clearInterval(timer)
  }, [recovery])
  return { next: recovery ? remainingEnergyMS(recovery.next_unit_in_ms, elapsed) : null,
    enough: recovery ? remainingEnergyMS(recovery.enough_for_entry_in_ms, elapsed) : null }
}

function EnergyDetails({ profile, price }: { profile: HomeProfile; price: number }) {
  const recovery = profile.energy_recovery
  const time = useRecovery(recovery)
  return <section className="original-energy-details" aria-label="Энергия и восстановление">
    <h2>Энергия</h2><p className="original-energy-total"><b>{profile.energy}</b>{recovery && <> / {recovery.free_cap}</>} <img src={asset('pageworld/toppanel/energy/energySign.png')} alt="" /></p>
    {recovery ? <>
      <p>Доступно: <b>{recovery.available_units}</b>. {recovery.reserved_units > 0 && <>Зарезервировано для боя: <b>{recovery.reserved_units}</b>.</>}</p>
      <p>{recovery.next_unit_in_ms === null ? 'Запас заполнен. Бесплатное восстановление возобновится после расхода.'
        : time.next === 0 ? 'Проверяем пополнение на сервере…' : <>Следующая +1 через <output>{energyDuration(time.next!)}</output>.</>}</p>
      <p>Восстановление: +1 за {Math.round(recovery.refill_interval_ms / 60_000)} мин, до {recovery.free_cap}. Купленная энергия может превышать этот предел.</p>
      {recovery.available_units < price && <p className="energy-shortage">Для входа нужно {price}, сейчас {recovery.available_units}. {time.enough === 0 ? 'Проверяем пополнение…' : <>Достаточно энергии будет через <output>{energyDuration(time.enough!)}</output>.</>}</p>}
    </> : <p>Точный срок восстановления пока неизвестен. Обновляем данные сервера.</p>}
    <p>Вход в матч — {price} энергии. До старта резерв возвращается при выходе; после старта участие оплачено.</p>
  </section>
}

export function TopPanel({ profile, catalog, onProfile, onGear }: { profile: HomeProfile; catalog: Catalog | null; onProfile: () => void; onGear: () => void }) {
  const current = catalog?.levels?.find(value => value.number === profile.level)
  const next = catalog?.levels?.find(value => value.number === profile.level + 1)
  const experience = current && next ? Math.max(0, Math.min(1, (profile.experience-current.required_xp)/(next.required_xp-current.required_xp))) : 0
  const recovery = profile.energy_recovery
  return <header className="original-topbar" aria-label="Ресурсы профиля">
    <button className="original-experience" onClick={onProfile} aria-label={`Профиль: уровень ${profile.level}, ${profile.experience} опыта`}>
      <span className="original-star"><img src={asset('pageworld/toppanel/expirance/star.png')} alt="" /><b>{profile.level}</b></span>
      <span className="original-meter"><i className="original-xp-fill" style={{ width: `${experience*100}%` }} /></span>
    </button>
    <button className="original-energy" onClick={onProfile} aria-label={`Энергия: ${profile.energy}. Восстановление`}>
      <span>{profile.energy}</span><img src={asset('pageworld/toppanel/energy/energySign.png')} alt="" />
      <span className="original-meter"><i className="original-energy-fill" style={{ width: `${recovery ? Math.min(1, profile.energy/recovery.free_cap)*100 : 0}%` }} /></span>
    </button>
    <SoundControl compact />
    <div className="original-currencies">
      <button onClick={onGear} className="original-crystals" aria-label={`Кристаллы: ${profile.crystals}. Ресурсы`}><span>{profile.crystals}</span><img src={asset('pageworld/toppanel/resources/crystallsButtonBg.png')} alt="" /></button>
      <button onClick={onGear} className="original-gold" aria-label={`Золото: ${profile.gold}. Ресурсы`}><span>{profile.gold}</span><img src={asset('pageworld/toppanel/resources/goldButtonBg.png')} alt="" /></button>
    </div>
  </header>
}

export function OriginalHome({ profile, catalog, inRoom, initialView = 'world', roomTitle, roomLocation, locationCode, onLocationChange, price, busy, banner, error, summary, rooms, content, onQuick, notifications }: {
  profile: HomeProfile; catalog: Catalog | null; inRoom: boolean; roomTitle?: string; roomLocation?: string; price: number; busy: boolean;
  locationCode: string; onLocationChange: (code: string) => void;
  initialView?: 'world' | 'rooms'; notifications?: ReactNode;
  banner: ReactNode; error: string; summary: ReactNode; rooms: (createRequest: number, locationCode: string, onLocationChange: (code: string) => void) => ReactNode; content: ReactNode; onQuick: (locationCode: string) => Promise<boolean>;
}) {
  const [view, setView] = useState<'world' | 'rooms'>(inRoom ? 'rooms' : initialView)
  const [modal, setModal] = useState<Modal>(() => pendingContent(profile.nickname) ? 'gear' : null)
  const [createRequest, requestCreate] = useState(0)
  useEffect(() => { if (roomLocation) onLocationChange(roomLocation) }, [roomLocation])
  const activeLocationCode = catalog?.locations?.some(value => value.code === locationCode && profile.level >= value.required_level) === false ? 'fields' : locationCode
  const [scale, setScale] = useState(1)
  const holder = useRef<HTMLDivElement>(null)
  const dialog = useRef<HTMLDialogElement>(null)
  const modalHeading = useRef<HTMLHeadingElement>(null)
  const roomsHeading = useRef<HTMLHeadingElement>(null)
  const fieldsButton = useRef<HTMLButtonElement>(null)
  const inRoomBefore = useRef(inRoom)
  const opener = useRef<HTMLElement | null>(null)
  useLayoutEffect(() => {
    const element = holder.current
    if (!element) return
    const update = () => setScale(Math.min(1, element.clientWidth/808))
    update(); const observer = new ResizeObserver(update); observer.observe(element)
    return () => observer.disconnect()
  }, [])
  useEffect(() => {
    if (inRoom !== inRoomBefore.current) {
      setView('rooms'); requestCreate(0); setModal(null); inRoomBefore.current = inRoom
    }
  }, [inRoom])
  useEffect(() => {
    if (view === 'rooms') roomsHeading.current?.focus()
    else fieldsButton.current?.focus({ preventScroll: true })
  }, [view, inRoom])
  useEffect(() => {
    const element = dialog.current
    if (!element) return
    if (modal) {
      if (!element.open) element.showModal()
      modalHeading.current?.focus()
    } else if (element.open) { element.close(); opener.current?.focus() }
  }, [modal])
  const open = (kind: Exclude<Modal, null>) => { opener.current = document.activeElement as HTMLElement | null; setModal(kind) }
  const browse = (create = false, location = activeLocationCode) => { onLocationChange(location); setView('rooms'); if (create) requestCreate(value => value+1) }
  const available = profile.energy_recovery?.available_units
  const insufficient = available !== undefined && available < price
  const quick = () => { if (insufficient) open('profile'); else void onQuick(activeLocationCode) }
  const selected = catalog?.characters.find(value => value.code === profile.character_code)?.name ?? profile.character_code

  return <main className="original-home">
    {!modal && banner}
    <div className="original-scene-holder" ref={holder} hidden={view !== 'world'} style={{ height: 526*scale }}>
      <div className="original-scene" style={{ transform: `scale(${scale})` }}>
        <TopPanel profile={profile} catalog={catalog} onProfile={() => open('profile')} onGear={() => open('gear')} />
        <div className="original-world" aria-label="Карта мира">
          <img className="original-world-background" src={asset('pageworld/worlds/worldBg.jpg')} alt="Карта мира Bombasters." draggable={false} />
          {locations.map(([name,x,y]) => {
            const code = name === 'field' ? 'fields' : name
            const entry = catalog?.locations?.find(value => value.code === code) ?? (code === 'fields' ? { code, name:'Поля', required_level:1 } : undefined)
            if (!entry || (code !== 'fields' && code !== 'castle')) return <img key={name} className="original-location original-closed-location" style={{ left:x, top:y }} src={asset(`pageworld/worlds/locations/${name}Location.png`)} alt="" aria-hidden="true" draggable={false} />
            const locked = profile.level < entry.required_level
            const label = locked ? `${entry.name} — с ${entry.required_level}-го уровня` : `${entry.name} — список комнат`
            return <button key={name} ref={code === activeLocationCode ? fieldsButton : undefined} className={`original-location original-fields ${name === 'castle' ? 'original-castle' : ''}`} style={{ left:x, top:y }} aria-label={label} title={label} disabled={locked} onClick={() => browse(false, code)}>
              <img src={asset(`pageworld/worlds/locations/${name}Location.png`)} alt="" draggable={false} /><img className="location-over" src={asset(`pageworld/worlds/locations/${name}LocationOver.png`)} alt="" draggable={false} /><span>{locked ? <>С {entry.required_level}-го уровня</> : name === 'field' ? 'Минные поля' : entry.name}</span>
            </button>
          })}
        </div>
        <div className="original-bottom-bar">
          <button className="original-backpack" onClick={() => open('gear')} aria-label="Рюкзак: комплект и покупки">Рюкзак</button>
          <div className="original-featured-stock" aria-label="Мой комплект">{profile.owned_items.filter(item => item.uses > 0).slice(0,3).map(item => <span key={item.code}>{itemNames[item.code] ?? item.code} ×{item.uses}</span>)}</div>
          <div className="original-play"><span>{price}<img src={asset('pageworld/toppanel/energy/energySign.png')} alt="энергии" /></span><button aria-label="Быстрая игра" aria-describedby={insufficient ? 'home-energy-hint' : undefined} disabled={busy} onClick={quick}>Играть</button></div>
        </div>
      </div>
    </div>
    <section className="original-room-page" hidden={view !== 'rooms'} aria-label="Комнаты и подготовка">
      <header><h1 tabIndex={-1} ref={roomsHeading}>{inRoom ? roomTitle : 'Игровые комнаты'}</h1>{!inRoom && <button className="original-text-button" onClick={() => setView('world')}>На карту</button>}</header>
      {rooms(createRequest, activeLocationCode, onLocationChange)}
      <button className="original-text-button" onClick={() => open('gear')}>Комплект и магазин</button>
    </section>
    <footer className="original-profile-strip">
      <button className="original-player-summary profile" onClick={() => open('profile')} aria-label="Открыть профиль">
        <span className="original-avatar"><HeroLayers character={profile.character_code} colorCode={currentHeroColor(profile, profile.character_code)} /></span>
        <span><b>{profile.nickname}</b><span>{selected} · уровень {profile.level} · {profile.energy} энергии</span></span>
      </button>
      <p className="original-premium">{profile.crystals} <span>кристаллов</span></p>
      <nav aria-label="Разделы игры"><button onClick={() => browse()}>Комнаты</button>{!inRoom && view === 'world' && <button onClick={() => browse(true)}>Создать комнату</button>}<button onClick={() => open('help')}>Как играть</button>{notifications}</nav>
      <div className="original-mobile-actions"><button onClick={() => open('gear')}>Рюкзак</button><button disabled={busy} onClick={quick}>Играть</button><SoundControl /></div>
      {insufficient && <p id="home-energy-hint" className="energy-shortage">Для входа нужно {price} энергии, доступно {available}. <button onClick={() => open('profile')}>Время восстановления</button></p>}
      {error && <p className="error" role="alert">{error}</p>}
      {summary}
    </footer>
    <dialog className={`original-dialog ${modal === 'gear' ? 'original-inventory-dialog' : ''}`} ref={dialog} aria-labelledby="original-dialog-title" onCancel={() => setModal(null)} onClose={() => setModal(null)}>
      <header><h1 id="original-dialog-title" tabIndex={-1} ref={modalHeading}>{modal === 'gear' ? 'Рюкзак и магазин' : modal === 'help' ? 'Как играть' : 'Профиль'}</h1><button className="original-close" aria-label="Закрыть окно" onClick={() => setModal(null)} /></header>
      {modal && banner}
      <section hidden={modal !== 'gear'}>{content || <p>Загружаем комплект…</p>}</section>
      <section hidden={modal !== 'profile'}>
        <h2>{profile.nickname}</h2><p>{selected} · {profile.gold} золота · {profile.crystals} кристаллов</p>
        <ProfileProgressPanel profile={profile} levels={catalog?.levels} />
        <EnergyDetails profile={profile} price={price} />
        <button className="original-text-button" onClick={() => setModal('gear')}>Комплект и пополнение энергии</button>
      </section>
      <section className="original-help" hidden={modal !== 'help'}>
        <h2>Управление</h2><dl><dt>WASD или стрелки</dt><dd>Двигаться и поворачивать.</dd><dt>Пробел</dt><dd>Поставить обычную бомбу.</dd><dt>Z</dt><dd>Выбрать следующий доступный предмет.</dd><dt>X</dt><dd>Применить выбранный предмет.</dd></dl>
        <h2>Первый бой</h2>
        <p>У нового профиля Джо и R2-D3, 40 энергии, 0 золота и 0 кристаллов. Зомби можно купить с 3-го уровня.</p>
        <p>Выбери локацию в «Комнатах»: Поля доступны сразу, Подземелья замка — с 4-го уровня. «Быстрая игра» ищет матч только в выбранной локации и запускает его без кнопки «Готов». Здесь каждый сам за себя: цель — 4 участника, после ожидания матч может начаться с 2–3.</p>
        <p>Побеждает последний выживший. Бомбы опасны и для своего героя. Разрушай ящики: в некоторых скрыты бонусы. Со временем арена сжимается смертельной спиралью.</p>
        <p>Для игры с друзьями создай приватную комнату. Ботов там нет; каждый участник выбирает комплект и нажимает «Готов».</p>
        <p>Вход стоит {price} энергии. До начала боя резерв возвращается при отмене поиска или выходе из комнаты. После старта выход живым означает поражение и не возвращает энергию.</p>
        <h2>Награды и снаряжение</h2>
        <p>Подбирай золото на арене. За каждые 20 секунд жизни в нормально завершённых боях добавляется 1 золото. Неоплаченный остаток времени переносится на следующие такие бои. После обычной гибели можно выйти из наблюдения. Право на награду за время и зачёт быстрого матча сохраняется, если общий бой завершится нормально. Начисление — после его окончания. Выход живым, техническое поражение и отмена не дают золото за время и не меняют прежний остаток.</p>
        <p>Опыт за места: 20 / 10 / 5 / 2. Если последние игроки погибли одновременно, каждый из них получает 2 опыта за обычное поражение. Выход живым, техническое поражение и отмена не дают опыта.</p>
        <p>Покупка дополнительного применения увеличивает запас предмета в каждом новом матче. В бою применения расходуются, к следующему матчу запас восстанавливается. Первое применение каждого предмета стоит дешевле. Второе заметно дороже; от второго к третьему и далее цена растёт в 5 раз. Точные цены первого и второго показаны в магазине. Обычные бомбы доступны бесплатно.</p>
        <p>За 100 нормально завершённых быстрых матчей один раз даётся 1 кристалл. Матчи с ботами учитываются; приватные, выход живым, техническое поражение и отмена — нет. Кристаллы можно обменять на золото или энергию.</p>
        <p>Просмотр расцветок бесплатный. Каждая смена цвета, включая возврат к исходному, стоит 1 кристалл и не меняет характеристики. Реальные платежи пока не подключены.</p>
        <p>На сенсорном экране доступны кнопки направлений, бомбы и предметов. Все важные сигналы видны и без звука.</p><SoundControl />
      </section>
    </dialog>
  </main>
}
