import { participantName,participantTypeSuffix } from '../participantName'
import { useEffect,useRef,useState,type ReactNode } from 'react'
import { itemNames,type Catalog } from '../../PlayableContent'
import { ProfileProgressPanel,type ResultProfile } from '../../PlayableResults'
import { AudioControls } from './AudioControls'
import { PickupTimeline,spiralLabel,speedRank,type PickupTotals,type SpiralState } from './battleHud'
import { ItemIcon } from './ItemIcon'
import { HeroLayers } from './HeroLayers'
import { useArtworkSource } from './artAssets'
import { battleItemView } from '../gentle/battleItem'
import './battle.css'

function DirectionPair({vertical=false,enabled}:{vertical?:boolean;enabled:boolean}){
 const values=vertical?[['up','↑','Вверх'],['down','↓','Вниз']]:[['left','←','Влево'],['right','→','Вправо']]
 return <div className={vertical?'arena-direction-vertical':'arena-direction-horizontal'} data-input-direction-pair={vertical?'vertical':'horizontal'}>{values.map(([direction,glyph,label])=><button key={direction} data-direction={direction} data-input-direction={direction} aria-label={label} aria-pressed={false} disabled={!enabled}>{glyph}</button>)}</div>
}

export type BattlePlayer={bot_type?:string;name:string;health:number;max_health:number;charges:number;capacity:number;ordinary_power_cells?:number;level?:number;speed:number;alive:boolean;camouflage:boolean;invulnerable_until_us:number;character:string;color:string;color_code?:string}
type BattleFrame={match_id:string;sequence:number;at_us:number;phase:string;players:BattlePlayer[];spiral?:SpiralState;pickup_totals?:PickupTotals;equipment?:{selected:string;items:{code:string;uses:number;total:number}[]|null;action:{error?:string}}}
type Panel='profile'|'player'|'leave'|null
function stateText(player:BattlePlayer,atUS:number){return!player.alive?'Погиб':[player.invulnerable_until_us>atUS&&'Неуязвим',player.camouflage&&'Хамелеон'].filter(Boolean).join(' · ')||'В бою'}
export function OriginalBattle({requeue,frame,profile,catalog,preparing,countdown,canControl,arena,touch,warning,error,busy,onLeave,onPanelChange}:{
 requeue?:ReactNode;frame:BattleFrame|null|undefined;profile:ResultProfile;catalog:Catalog|null;preparing:boolean;countdown:number|null;canControl:boolean;
 arena:ReactNode;touch:ReactNode;warning:ReactNode;error:string;busy:boolean;onLeave:()=>void;onPanelChange:(open:boolean)=>void
}){
 const bombImage=useArtworkSource('world.bomb')
 const powerIcon=useArtworkSource('world.bonus.power')
 const speedIcon=useArtworkSource('world.bonus.speed')
 const lootIcon=useArtworkSource('world.bonus.gold')
 const [panel,setPanel]=useState<Panel>(null),[inspected,setInspected]=useState<string>(),[pickup,setPickup]=useState('')
 const dialog=useRef<HTMLDialogElement>(null),title=useRef<HTMLHeadingElement>(null),opener=useRef<HTMLElement|null>(null),timeline=useRef(new PickupTimeline()),pickupTimer=useRef<ReturnType<typeof setTimeout>|undefined>(undefined)
 const own=frame?.players.find(player=>player.name===profile.nickname),slot=battleItemView(frame?.equipment),spiral=spiralLabel(frame?.at_us,frame?.spiral,frame?.phase)
 const dead=own?.alive===false
 const spectating=dead&&frame?.phase==='playing'
 const activePlayers=frame?.players.filter(player=>player.alive).length??0
 const status=preparing?'До старта':frame?.phase==='result'?'Бой окончен':own?(own.alive?stateText(own,frame?.at_us??0):'Наблюдение'):'Ожидаем состояние'
 const open=(value:Panel,name?:string)=>{if(!panel)opener.current=document.activeElement as HTMLElement|null;setInspected(name);setPanel(value);onPanelChange(value!==null)}
 const close=()=>{setPanel(null);onPanelChange(false)}
 const requestLeave=()=>{if(!preparing&&frame?.phase!=='result'&&(!own||own.alive))open('leave');else onLeave()}
 useEffect(()=>{const el=dialog.current;if(!el)return;if(panel){if(!el.open)el.showModal();title.current?.focus()}else if(el.open){el.close();opener.current?.isConnected&&opener.current.focus({preventScroll:true})}},[panel])
 useEffect(()=>{if(!frame)return;const message=timeline.current.observe(frame);if(!message)return;setPickup(message);clearTimeout(pickupTimer.current);pickupTimer.current=setTimeout(()=>setPickup(''),3000)},[frame])
 useEffect(()=>{setPickup('');setPanel(null);onPanelChange(false);return()=>{clearTimeout(pickupTimer.current);onPanelChange(false)}},[frame?.match_id,onPanelChange])
 const showTouch=canControl&&!panel
 const inspectedPlayer=frame?.players.find(player=>player.name===inspected)
 const label=slot.kind==='waiting'?'Ожидаем предметы':slot.kind==='empty'?'Нет предмета':slot.kind==='unselected'?'Нет предмета':itemNames[slot.code!]??'Предмет'
 return <>
  <div className="arena-battle-layout" data-controlled={showTouch} data-dead={dead} data-spectating={spectating} data-panel={!!panel}>
  <aside className="arena-direction-left" aria-label="Движение вверх и вниз">{showTouch&&<DirectionPair vertical enabled={canControl}/>}</aside>
  <div className="battle-board">
   <div className="battle-field">{arena}{!frame&&<div className="arena-waiting-frame" role="status">Ожидаем состояние арены…</div>}{preparing&&<div className="classic-countdown" role="status"><span>Приготовься к бою</span><strong role="timer">{countdown==null||countdown<=0?'Старт…':Math.ceil(countdown/1000)}</strong><small>Управление включится после сигнала.</small></div>}</div>
   <section className="battle-toolbar" aria-label="Показатели и действия героя">
    <div className="arena-keyboard-hint"><span>Движение</span><div className="battle-direction-keys"><kbd>WASD</kbd><span aria-hidden="true">/</span><kbd>↑ ← ↓ →</kbd></div></div>
    <div className="battle-stat" data-hud="health"><div className="battle-stat-value"><span aria-hidden="true">♥</span><b>{dead?0:own?.health??'—'}/{own?.max_health??'—'}</b></div><small>Здоровье</small></div>
    <button className="battle-bomb" data-hud="bombs" data-native-space data-input-action="bomb" disabled={!canControl||!own?.charges} aria-label="Бомба" aria-description={`${own?.charges??'—'}/${own?.capacity??'—'}`}><b><img src={bombImage} alt=""/><span className="battle-control-caption">Бомба</span>{own?.charges??'—'}/{own?.capacity??'—'}</b><kbd className="keyboard-guidance">Пробел</kbd><small className="touch-guidance">Бомба</small></button>
    <div className="battle-item" data-item-state={slot.kind}>{slot.code?<ItemIcon code={slot.code}/>:<span className="empty-item" aria-hidden="true">—</span>}<div><b>{label}</b>{slot.code&&<small>{slot.uses}/{slot.total}<span className="touch-guidance"> применений</span></small>}</div>{slot.kind==='ready'?<button data-native-space data-input-action="item" aria-label="Применить предмет" aria-description={`${label}, ${slot.uses}/${slot.total}`} disabled={!canControl}><kbd className="keyboard-guidance">X</kbd><span className="touch-guidance">Применить</span></button>:<><kbd className="battle-unavailable-key" aria-label="Клавиша X недоступна">X</kbd>{slot.kind==='exhausted'&&<small>Исчерпан</small>}</>}</div>
    <div className="battle-stat" data-hud="spiral"><b>{spiral}</b><small>{frame?.spiral?.active?'Спираль':'До спирали'}</small></div>
   </section>
   <header className="battle-roster" aria-label="Участники боя">{Array.from({length:4},(_,index)=>{
    const player=frame?.players[index],self=!!player&&player===own
    const health=player?`${player.alive?player.health:0}/${player.max_health}`:''
    const playerStatus=player?(self&&!player.alive?'Выбыли':stateText(player,frame?.at_us??0)):''
    return <div className="classic-player-slot" key={player?.name??index}>{player?<button className={`classic-player${self?' classic-player-own':''}${player.alive?'':' classic-player-dead'}`} data-native-space onClick={()=>open('player',player.name)} aria-label={`${index+1}. ${participantName(player.name,player.bot_type)}${self?', ты':''}. Здоровье ${health}. ${playerStatus}`}>
     <span className="battle-participant-number" style={{borderColor:player.color}}>{index+1}</span><span className="classic-player-photo"><HeroLayers character={player.character} colorCode={player.color_code}/></span><span className="battle-participant-text"><b title={participantName(player.name,player.bot_type)}><span className="roster-name">{player.name}</span>{self&&<span className="roster-own" aria-hidden="true">Ты</span>}<span className="roster-type">{participantTypeSuffix(player.bot_type)}</span></b><small>{player.level||'—'} ур. · {player.alive?health:self?`${health} · Выбыли`:'Погиб'}</small><em className="arena-roster-health" aria-hidden="true">{health}</em></span>
    </button>:<span className="classic-player-empty" aria-hidden="true"/>}</div>
   })}</header>
  </div>
  <aside className="battle-console" aria-label="Управление боем">
   {showTouch&&<section className="arena-touch-actions" aria-label="Сенсорные действия"><DirectionPair enabled={canControl}/><button className="arena-touch-bomb" data-input-action="bomb" data-action="bomb" aria-label="Бомба" disabled={!canControl||!own?.charges}><img src={bombImage} alt=""/></button>{slot.kind!=='empty'&&slot.kind!=='unselected'&&<button className="arena-touch-item" data-input-action="item" aria-label="Применить предмет" disabled={!canControl||slot.kind!=='ready'}>{slot.code&&<ItemIcon code={slot.code}/>}<span>{label}{slot.code&&<small>{slot.uses}/{slot.total}{slot.kind==='exhausted'?' · исчерпан':''}</small>}</span></button>}</section>}
   <div className="arena-battle-vitals"><span>Здоровье <b>{dead?0:own?.health??'—'}/{own?.max_health??'—'}</b></span><span>Бомбы <b>{own?.charges??'—'}/{own?.capacity??'—'}</b></span>{!showTouch&&<span>{label}{slot.code&&` · ${slot.uses}/${slot.total}`}</span>}</div>
   <div className="battle-session">
    <div className="battle-console-actions"><button data-native-space onClick={()=>open('profile')}>Профиль</button>{!preparing&&frame?.phase==='playing'&&<AudioControls compact/>}</div>
    <button className="game-leave arena-console-leave" data-native-space onClick={requestLeave} disabled={busy}>{preparing?'Выйти до старта':spectating?'В меню':'Выйти'}</button>
   </div>
   <div className="battle-requeue-slot">{spectating&&<>
     <div className="spectator-state" role="status" aria-label={activePlayers>0?'Наблюдение':undefined}>
       <h2>Вы выбыли</h2>
       <p>{activePlayers>0?<>
         <span aria-hidden="true">{`В игре ${activePlayers}/${frame.players.length}`}</span>
         <span className="battle-sr">{`В игре ${activePlayers} из ${frame.players.length}`}</span>
       </>:'Наблюдение'}</p>
     </div>
     {requeue??<p className="arena-friend-spectator">Можно досмотреть матч или вернуться в меню.</p>}
   </>}</div>
   {showTouch&&touch}
   <div className="battle-feedback">
    <div className="battle-metrics" role="group" aria-label="Боевые бонусы">
     <span data-hud="power"><img className="battle-metric-icon" src={powerIcon} alt=""/><span className="battle-metric-label">Мощность</span> <b>{own?.ordinary_power_cells??'—'}</b></span>
     <span data-hud="speed"><img className="battle-metric-icon" src={speedIcon} alt=""/><span className="battle-metric-label">Скорость</span> <b>{speedRank(own?.speed)}</b></span>
     <span data-hud="loot"><img className="battle-metric-icon" src={lootIcon} alt=""/><span className="battle-metric-label">Добыча</span> <b>{frame?.pickup_totals?.gold??0}</b></span>
    </div>
    <div className="arena-mobile-spiral" data-battle-spiral><span>{frame?.spiral?.active?'Спираль':'До спирали'}</span> <b>{spiral}</b></div>
    <div className="battle-announcements" role="status">
     {!spectating&&<span className="battle-state" data-effect={own?.alive&&status!=='В бою'&&!preparing&&frame?.phase==='playing'}>{status}</span>}
     <span className="pickup-feedback" title={pickup || undefined}>{pickup}</span>
    </div>
   </div>
   <p className="arena-rotation-hint">Для большего поля поверни телефон.</p>
   <div className="battle-alerts">{warning}{(error||frame?.equipment?.action?.error)&&<p role="alert" className="error">{error||frame?.equipment?.action?.error}</p>}</div>
  </aside>
  </div>
  <dialog className={`original-dialog battle-dialog${panel==='profile'?' quick-dialog menu-polish':''}`} ref={dialog} aria-labelledby="battle-dialog-title" onCancel={close} onClose={()=>{if(panel)close()}}>
   <header><h1 id="battle-dialog-title" tabIndex={-1} ref={title}>{panel==='player'?'Участник боя':panel==='leave'?'Выйти из боя?':'Профиль'}</h1><button aria-label="Закрыть окно" onClick={close}>×</button></header>
   {panel&&warning}<p className="battle-live-warning">{preparing?'Отсчёт продолжается.':'Бой продолжается.'} Пока окно открыто, управление героем отпущено.</p>

   {panel==='leave'&&<section><p>Герой погибнет, участие будет засчитано как поражение.</p><p>Опыт за матч — 0.</p>{error&&<p className="error" role="alert">{error}</p>}<div className="arena-leave-actions"><button className="quick-primary" onClick={close}>Остаться</button><button disabled={busy} onClick={onLeave}>Выйти</button></div></section>}
   <section hidden={panel!=='profile'}><h2>{profile.nickname}</h2><p>{profile.gold} золота · {profile.crystals} кристаллов · {profile.energy} энергии</p><ProfileProgressPanel profile={profile} levels={catalog?.levels}/></section>
   <section hidden={panel!=='player'}>{inspectedPlayer&&<><h2>{participantName(inspectedPlayer.name,inspectedPlayer.bot_type)}{inspectedPlayer.name===profile.nickname?' · Ты':''}</h2><p>Уровень {inspectedPlayer.level||'—'} · здоровье {inspectedPlayer.alive?inspectedPlayer.health:0}/{inspectedPlayer.max_health}</p><p>{stateText(inspectedPlayer,frame?.at_us??0)}</p><p>Бомбы {inspectedPlayer.charges}/{inspectedPlayer.capacity} · мощность {inspectedPlayer.ordinary_power_cells??'—'} · скорость {speedRank(inspectedPlayer.speed)}</p>{inspectedPlayer===own&&<button onClick={()=>open('profile')}>Профиль</button>}</>}</section>
  </dialog>
 </>
}
