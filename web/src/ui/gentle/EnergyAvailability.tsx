import { useEffect,useId,useRef,useState } from 'react'
import { energyDuration,remainingEnergyMS,type EnergyRecovery } from '../original/energy'

export function useEnergyRemaining(milliseconds?:number|null){
 const [elapsed,setElapsed]=useState(0)
 useEffect(()=>{setElapsed(0);if(milliseconds==null||milliseconds<=0)return;const start=performance.now(),timer=setInterval(()=>setElapsed(performance.now()-start),250);return()=>clearInterval(timer)},[milliseconds])
 return milliseconds==null?null:remainingEnergyMS(milliseconds,elapsed)
}
export function EnergyShortage({available,recovery,price}:{available:number;recovery?:EnergyRecovery;price:number}){
 const remaining=useEnergyRemaining(recovery?.enough_for_entry_in_ms)
 return <>{available<price&&<p className="quick-entry-message" role="status">Не хватает {price-available} энергии. {remaining==null?'Уточняем время восстановления.':remaining<=0?'Проверяем пополнение…':<>Можно играть через {energyDuration(remaining)}. Восстановление бесплатное.</>}</p>}</>
}
export function EnergyAvailability({energy,recovery,price,showShortage=true}:{energy:number;recovery?:EnergyRecovery;price:number;showShortage?:boolean}){
 const id=useId(),available=recovery?.available_units??energy
 const details=useRef<HTMLDetailsElement>(null),summary=useRef<HTMLElement>(null),note=useRef<HTMLDivElement>(null)
 const position=()=>{if(!details.current?.open||!summary.current||!note.current)return;const anchor=summary.current.getBoundingClientRect(),box=note.current.getBoundingClientRect();note.current.style.left=`${Math.max(8,Math.min(anchor.left,innerWidth-box.width-8))}px`;note.current.style.top=`${anchor.bottom+8+box.height<=innerHeight-8?anchor.bottom+8:Math.max(8,anchor.top-box.height-8)}px`}
 const close=()=>{if(details.current)details.current.open=false;summary.current?.focus({preventScroll:true})}
 useEffect(()=>{const escape=(event:KeyboardEvent)=>{if(event.key==='Escape'&&details.current?.open&&!document.querySelector('dialog[open]')){event.preventDefault();close()}};const outside=(event:Event)=>{if(details.current?.open&&event.target instanceof Node&&!details.current.contains(event.target))details.current.open=false};window.addEventListener('resize',position);window.addEventListener('scroll',position,true);document.addEventListener('pointerdown',outside);document.addEventListener('focusin',outside);document.addEventListener('keydown',escape);document.fonts.addEventListener('loadingdone',position);const observer=new ResizeObserver(position);if(note.current)observer.observe(note.current);return()=>{window.removeEventListener('resize',position);window.removeEventListener('scroll',position,true);document.removeEventListener('pointerdown',outside);document.removeEventListener('focusin',outside);document.removeEventListener('keydown',escape);document.fonts.removeEventListener('loadingdone',position);observer.disconnect()}},[])

 return <div className="energy-availability"><div className="energy-balance"><span className="arena-energy-bolt" aria-hidden="true">ϟ</span><span className="battle-sr">Доступно </span><b>{available}{recovery&&` / ${recovery.free_cap}`}</b> энергии <details className="energy-info" ref={details} onToggle={position} onKeyDown={event=>{if(event.key==='Escape'&&event.currentTarget.open){event.preventDefault();event.stopPropagation();close()}}}><summary ref={summary} aria-label="Энергия и восстановление" aria-controls={id}>ⓘ</summary><div id={id} ref={note} role="note"><button type="button" className="energy-info-close" aria-label="Закрыть справку об энергии" onClick={close}>×</button><p>Вход в матч стоит {price} энергии.</p>{recovery?<><p>Бесплатное восстановление: +1 за {recovery.refill_interval_ms/60_000} мин, до {recovery.free_cap}. Купленный запас может быть выше.</p><p>{recovery.reserved_units>0?`Зарезервировано: ${recovery.reserved_units}. До старта резерв вернётся при отмене.`:'Обычный выход после начала боя не возвращает энергию.'}</p>{recovery.next_unit_in_ms===null&&<p>Запас заполнен. Восстановление возобновится после расхода.</p>}</>:<p>Точное время восстановления уточняем на сервере.</p>}</div></details></div>
 {showShortage&&<EnergyShortage available={available} recovery={recovery} price={price}/>}</div>
}
