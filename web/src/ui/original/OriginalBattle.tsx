import { participantName,participantTypeSuffix } from '../participantName'
import { useEffect,useRef,useState,type ReactNode } from 'react'
import { itemNames,type Catalog } from '../../PlayableContent'
import { ProfileProgressPanel,type ResultProfile } from '../../PlayableResults'
import { SoundControl } from './OriginalHome'
import { PickupTimeline,spiralLabel,speedRank,type PickupTotals,type SpiralState } from './battleHud'
import { ItemIcon } from './ItemIcon'
import { HeroLayers } from './HeroLayers'
import { battleItemView } from '../gentle/battleItem'
import './battle.css'

export type BattlePlayer={bot_type?:string;name:string;health:number;max_health:number;charges:number;capacity:number;ordinary_power_cells?:number;level?:number;speed:number;alive:boolean;camouflage:boolean;invulnerable_until_us:number;character:string;color:string;color_code?:string}
type BattleFrame={match_id:string;sequence:number;at_us:number;phase:string;players:BattlePlayer[];spiral?:SpiralState;pickup_totals?:PickupTotals;equipment?:{selected:string;items:{code:string;uses:number;total:number}[]|null;action:{error?:string}}}
type Panel='profile'|'player'|null
function stateText(player:BattlePlayer,atUS:number){return!player.alive?'Погиб':[player.invulnerable_until_us>atUS&&'Неуязвим',player.camouflage&&'Хамелеон'].filter(Boolean).join(' · ')||'В бою'}
export function OriginalBattle({requeue,frame,profile,catalog,preparing,countdown,canControl,arena,touch,warning,error,busy,onLeave,onPanelChange}:{
 requeue?:ReactNode;frame:BattleFrame|null|undefined;profile:ResultProfile;catalog:Catalog|null;preparing:boolean;countdown:number|null;canControl:boolean;
 arena:ReactNode;touch:ReactNode;warning:ReactNode;error:string;busy:boolean;onLeave:()=>void;onPanelChange:(open:boolean)=>void
}){
 const [panel,setPanel]=useState<Panel>(null),[inspected,setInspected]=useState<string>(),[pickup,setPickup]=useState('')
 const dialog=useRef<HTMLDialogElement>(null),title=useRef<HTMLHeadingElement>(null),opener=useRef<HTMLElement|null>(null),timeline=useRef(new PickupTimeline()),pickupTimer=useRef<ReturnType<typeof setTimeout>|undefined>(undefined)
 const own=frame?.players.find(player=>player.name===profile.nickname),slot=battleItemView(frame?.equipment),spiral=spiralLabel(frame?.at_us,frame?.spiral,frame?.phase)
 const status=preparing?'До старта':frame?.phase==='result'?'Бой окончен':own?(own.alive?stateText(own,frame?.at_us??0):'Наблюдение · герой погиб'):'Ожидаем состояние'
 const open=(value:Panel,name?:string)=>{opener.current=document.activeElement as HTMLElement|null;setInspected(name);setPanel(value);onPanelChange(value!==null)}
 const close=()=>{setPanel(null);onPanelChange(false)}
 useEffect(()=>{const el=dialog.current;if(!el)return;if(panel){if(!el.open)el.showModal();title.current?.focus()}else if(el.open){el.close();opener.current?.isConnected&&opener.current.focus({preventScroll:true})}},[panel])
 useEffect(()=>{if(!frame)return;const message=timeline.current.observe(frame);if(!message)return;setPickup(message);clearTimeout(pickupTimer.current);pickupTimer.current=setTimeout(()=>setPickup(''),3000)},[frame])
 useEffect(()=>{setPickup('');setPanel(null);onPanelChange(false);return()=>{clearTimeout(pickupTimer.current);onPanelChange(false)}},[frame?.match_id,onPanelChange])
 const inspectedPlayer=frame?.players.find(player=>player.name===inspected)
 const label=slot.kind==='waiting'?'Ожидаем предметы':slot.kind==='empty'?'Нет предмета':slot.kind==='unselected'?'Нет предмета':itemNames[slot.code!]??'Предмет'
 return <>
  <div className="battle-board">
   <header className="battle-roster" aria-label="Участники боя">{Array.from({length:4},(_,index)=>{
    const player=frame?.players[index],self=!!player&&player===own
    return <div className="classic-player-slot" key={player?.name??index}>{player?<button className={`classic-player${self?' classic-player-own':''}${player.alive?'':' classic-player-dead'}`} onClick={()=>open('player',player.name)} aria-label={`${index+1}. ${participantName(player.name,player.bot_type)}${self?', ты':''}. Здоровье ${player.health}/${player.max_health}. ${stateText(player,frame?.at_us??0)}`}>
     <span className="battle-participant-number" style={{borderColor:player.color}}>{index+1}</span><span className="classic-player-photo"><HeroLayers character={player.character} colorCode={player.color_code}/></span><span className="battle-participant-text"><b title={participantName(player.name,player.bot_type)}><span className="roster-name">{player.name}</span>{self&&<span className="roster-own" aria-hidden="true">Ты</span>}<span className="roster-type">{participantTypeSuffix(player.bot_type)}</span></b><small>{player.level||'—'} ур. · {player.alive?`${player.health}/${player.max_health}`:'Погиб'}</small></span>
    </button>:<span className="classic-player-empty" aria-hidden="true"/>}</div>
   })}</header>
   <div className="battle-field">{arena}{preparing&&<div className="classic-countdown" role="status"><span>Приготовься к бою</span><strong role="timer">{countdown==null||countdown<=0?'Старт…':Math.ceil(countdown/1000)}</strong><small>Управление включится после сигнала.</small></div>}</div>
   <section className="battle-toolbar" aria-label="Показатели и действия героя">
    <div className="battle-stat" data-hud="health"><div className="battle-stat-value"><span aria-hidden="true">♥</span><b>{own?.health??'—'}/{own?.max_health??'—'}</b></div><small>Здоровье</small></div>
    <button className="battle-bomb" data-hud="bombs" data-input-action="bomb" disabled={!canControl||!own?.charges} aria-label="Бомба"><b><img src="/common/do/ordinary-bomb.png" alt=""/>{own?.charges??'—'}/{own?.capacity??'—'}</b><kbd className="keyboard-guidance">Пробел</kbd><small className="touch-guidance">Бомба</small></button>
    <div className="battle-item" data-item-state={slot.kind}>{slot.code?<ItemIcon code={slot.code}/>:<span className="empty-item" aria-hidden="true">—</span>}<div><b>{label}</b>{slot.code&&<small>{slot.uses}/{slot.total} применений</small>}</div>{slot.kind==='ready'?<button data-input-action="item" aria-label="Применить предмет" disabled={!canControl}><span className="keyboard-guidance">X</span><span className="touch-guidance">Применить</span></button>:slot.kind==='exhausted'?<small>Исчерпан</small>:null}</div>
    <div className="battle-stat" data-hud="spiral"><b>{spiral}</b><small>{frame?.spiral?.active?'Спираль':'До спирали'}</small></div>
    <button className="game-leave" onClick={onLeave} disabled={busy}>{preparing?'Выйти до старта':own&&!own.alive?requeue?'В меню':'Покинуть комнату':'Выйти'}</button>
   </section>
  </div>
  <aside className="battle-console" aria-label="Управление боем">
   <div className="battle-requeue-slot">{requeue}</div>
   <div className="battle-console-actions"><button onClick={()=>open('profile')}>Профиль</button><SoundControl compact/></div>
   {!preparing&&touch}
   <div className="battle-feedback" role="status"><span className="battle-state">{status}</span><span data-hud="power">Мощность <b>{own?.ordinary_power_cells??'—'}</b></span><span data-hud="speed">Скорость <b>{speedRank(own?.speed)}</b></span><span data-hud="loot">Добыча {frame?.pickup_totals?.gold??0}</span><span className="pickup-feedback">{pickup}</span></div>
   <div className="battle-alerts">{warning}{(error||frame?.equipment?.action?.error)&&<p role="alert" className="error">{error||frame?.equipment?.action?.error}</p>}</div>
  </aside>
  <dialog className={`original-dialog battle-dialog${panel==='profile'?' quick-dialog menu-polish':''}`} ref={dialog} aria-labelledby="battle-dialog-title" onCancel={close} onClose={()=>{if(panel)close()}}>
   <header><h1 id="battle-dialog-title" tabIndex={-1} ref={title}>{panel==='player'?'Участник боя':'Профиль'}</h1><button aria-label="Закрыть окно" onClick={close}>×</button></header>
   {panel&&warning}<p className="battle-live-warning">{preparing?'Отсчёт продолжается.':'Бой продолжается.'} Пока окно открыто, управление героем отпущено.</p>

   <section hidden={panel!=='profile'}><h2>{profile.nickname}</h2><p>{profile.gold} золота · {profile.crystals} кристаллов · {profile.energy} энергии</p><ProfileProgressPanel profile={profile} levels={catalog?.levels}/><SoundControl/></section>
   <section hidden={panel!=='player'}>{inspectedPlayer&&<><h2>{participantName(inspectedPlayer.name,inspectedPlayer.bot_type)}{inspectedPlayer.name===profile.nickname?' · Ты':''}</h2><p>Уровень {inspectedPlayer.level||'—'} · здоровье {inspectedPlayer.health}/{inspectedPlayer.max_health}</p><p>{stateText(inspectedPlayer,frame?.at_us??0)}</p><p>Бомбы {inspectedPlayer.charges}/{inspectedPlayer.capacity} · мощность {inspectedPlayer.ordinary_power_cells??'—'} · скорость {speedRank(inspectedPlayer.speed)}</p></>}</section>
  </dialog>
 </>
}
