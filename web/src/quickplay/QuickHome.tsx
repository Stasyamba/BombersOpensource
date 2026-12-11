import { Brand, locationPoster } from '../ui/arena/Brand'
import { createUUID } from '../ui/uuid'
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { HomeAudioShortcuts } from '../ui/original/AudioControls'
import { HeroLayers, currentHeroColor } from '../ui/original/HeroLayers'
import { ShopGuidance } from './ShopGuidance'
import {ItemIcon} from '../ui/original/ItemIcon'
import { pendingContent, usesLabel, type Catalog } from '../PlayableContent'
import { ProfileProgressPanel, type ResultProfile } from '../PlayableResults'
import { itemCombatUses } from '../itemPricing'
import { EnergyAvailability, EnergyShortage } from '../ui/gentle/EnergyAvailability'
import type { EnergyRecovery } from '../ui/original/energy'

type Props = {
  profile: ResultProfile & { energy_recovery?: EnergyRecovery }
  catalog: Catalog | null
  inRoom: boolean
  initialView?: 'world' | 'rooms'
  roomTitle?: string
  roomLocation?: string
  locationCode: string
  onLocationChange: (code: string) => void
  price: number
  busy: boolean
  banner: ReactNode
  error: string
  content: ReactNode
  notifications?: ReactNode
  rooms: (createRequest: number, locationCode: string, onLocationChange: (code: string) => void) => ReactNode
  onQuick: (locationCode: string) => Promise<boolean>
  onHelp: () => void
  onCharacter: (code: string, operationID: string) => Promise<void>
  onShopStage: (phase: 'intro' | 'offer', state: 1 | 2) => Promise<void>
  guidanceBlocked?: boolean
  inviteNotice?: ReactNode
}

export function QuickHome(props: Props) {
  const { profile, catalog, price, busy } = props
  const [view,setView] = useState<'home'|'friends'>(props.inRoom || props.initialView === 'rooms' ? 'friends' : 'home')
  const [modal,setModal] = useState<'heroes'|'gear'|'profile'|null>(()=>pendingContent(profile.nickname)?'gear':null)
  const [heroBusy,setHeroBusy] = useState(false), [heroError,setHeroError] = useState('')
  const [pendingHero,setPendingHero] = useState<{code:string;operation:string}>()
  const dialog = useRef<HTMLDialogElement>(null), title = useRef<HTMLHeadingElement>(null)
  const carousel = useRef<HTMLDivElement>(null)
  const opener = useRef<HTMLElement|null>(null)
  const [browsedCode,setBrowsedCode]=useState(props.locationCode)
  const browsing=useRef(props.locationCode),lastSelection=useRef(props.locationCode)
  const scrollTarget=useRef<number|null>(null)
  const locations = catalog?.locations ?? []
  const selected = locations.find(value=>value.code===props.locationCode)
  const browsedIndex = locations.findIndex(value=>value.code===browsedCode)
  const equipped=catalog?.items.find(item=>item.code===profile.selected_item_code&&profile.owned_items.some(owned=>owned.code===item.code&&owned.uses>0))
  const equippedUses=equipped ? itemCombatUses(equipped, profile.owned_items.find(item=>item.code===equipped.code)?.uses??0) : 0
  const character = catalog?.characters.find(value=>value.code===profile.character_code)
  const reason = !selected ? 'Каталог локаций загружается…' : profile.level < selected.required_level ? `Откроется с ${selected.required_level}-го уровня.` : ''
  useLayoutEffect(()=>{window.scrollTo(0,0)},[])
  useEffect(()=>{ if(props.inRoom)setView('friends') },[props.inRoom])
  useEffect(()=>{ const element=dialog.current;if(!element)return;if(modal){element.showModal();title.current?.focus()}else{element.close();if(opener.current?.isConnected)opener.current.focus()} },[modal])
  const scrollToLocation=(code:string,animate:boolean)=>{
    const el=carousel.current,card=Array.from(el?.querySelectorAll<HTMLElement>('[data-location-code]')??[]).find(value=>value.dataset.locationCode===code)
    if(el&&card){
      const left=Math.min(el.scrollWidth-el.clientWidth,Math.max(0,card.offsetLeft-el.offsetLeft-(el.clientWidth-card.clientWidth)/2))
      scrollTarget.current=left
      el.scrollTo({left,behavior:animate&&!matchMedia('(prefers-reduced-motion: reduce)').matches?'smooth':'auto'})
    }
  }
  const browse=(code:string)=>{browsing.current=code;setBrowsedCode(code);scrollToLocation(code,true)}
  useLayoutEffect(()=>{
    const changed=lastSelection.current!==props.locationCode;lastSelection.current=props.locationCode
    if(changed&&browsing.current===props.locationCode)return // Local intent already animates toward this card.
    if(changed){browsing.current=props.locationCode;setBrowsedCode(props.locationCode)}
    scrollToLocation(browsing.current,changed)
  },[props.locationCode,locations.length,view])
  const observeBrowse=()=>{
    const el=carousel.current;if(!el)return
    // A canceled native animation may emit scrollend after a newer key intent.
    // Only its final target can replace that intent; direct gestures opt out.
    if(scrollTarget.current!==null&&Math.abs(el.scrollLeft-scrollTarget.current)>2)return
    scrollTarget.current=null
    const center=el.getBoundingClientRect().left+el.clientWidth/2
    const card=Array.from(el.querySelectorAll<HTMLElement>('[data-location-code]')).sort((a,b)=>Math.abs(a.getBoundingClientRect().left+a.clientWidth/2-center)-Math.abs(b.getBoundingClientRect().left+b.clientWidth/2-center))[0]
    if(card?.dataset.locationCode){browsing.current=card.dataset.locationCode;setBrowsedCode(card.dataset.locationCode)}
  }
  const selectLocation=(code:string)=>{const location=locations.find(value=>value.code===code);if(!location)return;browse(code);if(profile.level>=location.required_level)props.onLocationChange(code)}
  const open = (value:NonNullable<typeof modal>)=>{opener.current=document.activeElement as HTMLElement|null;setModal(value)}
  const choose = async(code:string)=>{
    if(heroBusy)return
    const request=pendingHero??{code,operation:createUUID()};setPendingHero(request);setHeroBusy(true);setHeroError('')
    try{await props.onCharacter(request.code,request.operation);setPendingHero(undefined);setModal(null)}
    catch(cause){setHeroError(cause instanceof Error?cause.message:'Выбор пока не подтверждён. Повтори проверку.')}
    finally{setHeroBusy(false)}
  }
  const shift = (delta:number,focus=false)=>{const index=locations.findIndex(value=>value.code===browsing.current),next=locations[index+delta];if(next){browse(next.code);if(focus)Array.from(carousel.current?.querySelectorAll<HTMLElement>('[data-location-code]')??[]).find(card=>card.dataset.locationCode===next.code)?.focus({preventScroll:true})}}
  const available=profile.energy_recovery?.available_units??profile.energy
  const notice=props.error?<p className="error" role="alert">{props.error}</p>:props.banner|| (reason?<p className="quick-entry-message" role="status">{reason}</p>:available<price?<EnergyShortage available={available} recovery={profile.energy_recovery} price={price}/>:busy?<p role="status">Дождись завершения текущего действия.</p>:null)
  return <main className="original-home quick-home menu-polish app-frame" data-home-view={view}>
    <header className="quick-header"><Brand/>{view==='friends'&&<div><button aria-label="Открыть профиль" onClick={()=>open('profile')}><span className="profile-name">{profile.nickname}</span><span> · {profile.level} уровень</span><span aria-hidden="true">⌄</span></button></div>}</header>
    {props.inviteNotice}
    {view!=='home'&&<>{props.banner}{props.error&&<p className="error" role="alert">{props.error}</p>}</>}
    {view==='home'?<>
      <h1 className="battle-sr">Главная</h1>
      <section className="home-launch-pair" aria-label="Начать игру">
        <button data-quick-entry className="quick-primary home-launch-action" aria-label={`Быстрая игра · ${price} энергии`}
          aria-describedby="home-energy-balance" disabled={busy || available < price || !!reason}
          onClick={()=>void props.onQuick(props.locationCode)}>
          <span className="home-launch-label">Быстрая игра</span>
          <span className="home-quick-energy"><span className="home-quick-price"><span aria-hidden="true">ϟ</span> {price} энергии</span>
            <small id="home-energy-balance">Запас {available} / {profile.energy_recovery?.free_cap ?? 40}</small></span>
        </button>
        <button className="quick-primary home-launch-action" onClick={()=>setView('friends')}>Играть с друзьями <span aria-hidden="true">→</span></button>
      </section>
      <div className="quick-home-status" aria-label={notice ? 'Статус входа' : undefined} tabIndex={notice ? 0 : undefined}>{notice}</div>
      <div className="quick-home-layout"><section><header className="arena-section-heading"><h2>Локация</h2><div className="quick-carousel-nav"><button aria-label="Предыдущая локация" disabled={browsedIndex<=0} onClick={()=>shift(-1)}>←</button><button aria-label="Следующая локация" disabled={browsedIndex<0||browsedIndex>=locations.length-1} onClick={()=>shift(1)}>→</button></div></header><div className="quick-carousel" aria-label="Локации" ref={carousel} tabIndex={0} onScrollEnd={observeBrowse} onPointerDown={()=>{scrollTarget.current=null}} onWheel={()=>{scrollTarget.current=null}} onKeyDown={event=>{if(event.key==='ArrowLeft'||event.key==='ArrowRight'){event.preventDefault();shift(event.key==='ArrowLeft'?-1:1,true)}}}>
        {locations.map(location=><button key={location.code} data-location-code={location.code} aria-label={`${location.name}${profile.level<location.required_level?`, откроется с ${location.required_level}-го уровня`:location.code===props.locationCode?', выбрано':''}`} data-browsed={location.code===browsedCode} aria-pressed={location.code===props.locationCode} aria-disabled={profile.level<location.required_level||undefined} className="quick-location-card" onMouseDown={event=>event.preventDefault()} onClick={event=>{event.currentTarget.focus({preventScroll:true});selectLocation(location.code)}}><span className="location-preview"><img className="arena-location-poster" src={locationPoster(location.code)} alt="" />{profile.level<location.required_level&&<span className="location-lock" aria-label="Локация закрыта"><svg viewBox="0 0 24 24" width="28" height="28" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="2"><rect x="5" y="10" width="14" height="11" rx="2"/><path d="M8 10V7a4 4 0 0 1 8 0v3"/></svg></span>}<span className="arena-location-caption"><span><h3>{location.name}</h3><span>{profile.level<location.required_level?`Откроется с ${location.required_level}-го уровня`:`${catalog?.maps.filter(map=>(map.location_code??map.code.split('-')[0])===location.code).length??0} арены`}</span></span><img className="arena-location-map" src={`/ui/location-previews/${location.code}.png`} alt="Сетка арены"/></span>{location.code===props.locationCode&&<span className="arena-location-selected">✓ Выбрано</span>}</span><span className="location-selection" aria-hidden="true"/></button>)}
      </div></section>
      <section className="quick-hero">
        <header className="arena-section-heading"><h2>Твой герой</h2></header>
        <div className="home-gear">
          <div className="arena-hero-stand">
            <span className="quick-hero-art"><HeroLayers character={profile.character_code} colorCode={currentHeroColor(profile,profile.character_code)} /></span>
            <div className="home-hero-summary"><h3>{character?.name??profile.character_code}</h3>
              <button className="home-profile-link" aria-label="Открыть профиль" onClick={()=>open('profile')}><span className="profile-name">{profile.nickname}</span> · {profile.level} ур.</button>
              <button className="home-change-hero" onClick={()=>open('heroes')}>Сменить героя</button>
            </div>
          </div>
          <button className="home-item" aria-label={`Предмет на матч: ${equipped?.name??'Без предмета'}. ${equipped?usesLabel(equippedUses)+'. ':''}Открыть магазин`} onClick={()=>open('gear')}>
            {equipped?<ItemIcon code={equipped.code}/>:<span className="home-item-none" aria-hidden="true">—</span>}
            <span><small>Предмет на матч</small><b>{equipped?.name??'Без предмета'}</b>{equipped&&<small>{usesLabel(equippedUses)}</small>}</span>
            <span className="home-item-arrow" aria-hidden="true">→</span>
          </button>
        </div>
      </section></div>
    </>:<section className="quick-friends"><header><h1>{props.inRoom?props.roomTitle:'С друзьями'}</h1>{!props.inRoom&&<button onClick={()=>setView('home')}>На главную</button>}</header>{props.rooms(0,props.locationCode,props.onLocationChange)}<button onClick={()=>open('gear')}>Комплект и магазин</button></section>}
    <footer className="home-footer">
      <nav className="quick-secondary" aria-label="Разделы игры"><button onClick={()=>open('gear')}>Магазин</button><button onClick={props.onHelp}>Как играть</button>{props.notifications}</nav>
      {view==='home'&&<HomeAudioShortcuts/>}
    </footer>
    <dialog className={`original-dialog quick-dialog menu-polish${modal==='gear'?' shop-dialog app-wide-dialog':modal==='heroes'?' arena-heroes-dialog':''}`} ref={dialog} aria-labelledby="quick-home-dialog" onCancel={()=>setModal(null)}><header><h2 id="quick-home-dialog" ref={title} tabIndex={-1}>{modal==='heroes'?'Выбрать героя':modal==='gear'?'Магазин':'Профиль'}</h2><button aria-label="Закрыть окно" onClick={()=>setModal(null)}>×</button></header>
      {modal==='heroes'?<><div className="quick-hero-options">{catalog?.characters.filter(value=>profile.owned_characters.includes(value.code)).map(value=><button key={value.code} aria-pressed={value.code===profile.character_code} disabled={heroBusy||!!pendingHero&&pendingHero.code!==value.code||value.code===profile.character_code} onClick={()=>void choose(value.code)}><span className="quick-hero-art"><HeroLayers character={value.code} colorCode={currentHeroColor(profile,value.code)} /></span><strong>{value.name}</strong><span>{value.code===profile.character_code?'Выбран':'Выбрать'}</span></button>)}</div><p>Это твои герои. Покупка не нужна.</p>{heroError&&<p role="alert" className="error">{heroError}</p>}{pendingHero&&<button disabled={heroBusy} onClick={()=>void choose(pendingHero.code)}>Проверить выбор</button>}</>:modal==='gear'?props.content:modal==='profile'?<><div className="arena-profile-heading"><span className="quick-hero-art"><HeroLayers character={profile.character_code} colorCode={currentHeroColor(profile,profile.character_code)}/></span><div><h2>{profile.nickname}</h2><p>{character?.name??profile.character_code}</p></div></div><div className="arena-profile-resources"><span><b>{profile.energy}</b>энергии</span><span><b>{profile.gold}</b>золота</span><span><b>{profile.crystals}</b>кристаллов</span></div><EnergyAvailability energy={profile.energy} recovery={profile.energy_recovery} price={price}/><ProfileProgressPanel profile={profile} levels={catalog?.levels}/></>:null}
    </dialog>
    {view==='home'&&!modal&&!busy&&!props.guidanceBlocked&&!props.inRoom&&!pendingContent(profile.nickname)&&catalog&&<ShopGuidance key={profile.profile_id??profile.nickname} profile={profile} catalog={catalog} acknowledge={props.onShopStage} onShop={()=>open('gear')}/> }
  </main>
}
