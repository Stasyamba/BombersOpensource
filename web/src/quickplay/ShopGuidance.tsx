import {useEffect,useRef,useState} from 'react'
import {nextItemPrice} from '../itemPricing'
import type {Catalog,ContentProfile} from '../PlayableContent'

type Phase='intro'|'offer'
type Content={ownedName?:string;exampleName?:string;price:number;gold:number;affordable:boolean}
type DismissIntent={phase:Phase;offer:boolean;shop:boolean;content:Content}
const pendingKey=(profileID:string)=>`bombers-pending-shop-guidance:${profileID}`
function savedIntent(profileID:string):DismissIntent|null{
 try{
  const value=JSON.parse(sessionStorage.getItem(pendingKey(profileID))??'null') as DismissIntent|null
  const content=value?.content
  return value&&(value.phase==='intro'||value.phase==='offer')&&typeof value.offer==='boolean'&&typeof value.shop==='boolean'&&content&&typeof content.affordable==='boolean'&&Number.isSafeInteger(content.gold)&&content.gold>=0&&Number.isSafeInteger(content.price)&&content.price>=0&&[content.ownedName,content.exampleName].every(name=>name===undefined||typeof name==='string'&&name.length<=100)?value:null
 }catch{return null}
}
export function ShopGuidance({profile,catalog,acknowledge,onShop}:{profile:ContentProfile;catalog:Catalog;acknowledge:(phase:Phase,state:1|2)=>Promise<void>;onShop:()=>void}){
 const profileID=profile.profile_id??profile.nickname
 const restored=useRef(savedIntent(profileID))
 const stock=(code:string)=>profile.owned_items.find(item=>item.code===code)?.uses??0
 const owned=catalog.items.find(item=>stock(item.code)>0)
 const options=catalog.items.filter(item=>profile.level>=item.required_level&&stock(item.code)<item.max_uses_per_match).map(item=>({item,price:nextItemPrice(item,stock(item.code))})).sort((a,b)=>a.price-b.price)
 const affordable=options.find(option=>option.price<=profile.gold),example=affordable??options[0]
 const live:Content={ownedName:owned?.name,exampleName:example?.item.name,price:example?.price??0,gold:profile.gold,affordable:!!affordable}
 const intro=profile.shop_intro_state??0,offer=profile.shop_offer_state??0
 const candidate:Phase|null=intro<2&&(profile.shop_intro_eligible||intro===1)?'intro':intro===2&&offer<2&&!owned&&(!!affordable||offer===1)?'offer':null
 const[view,setView]=useState<Phase|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState(restored.current?'Ответ ещё не подтверждён. Повтори подтверждение.':''),[dialogEpoch,setDialogEpoch]=useState(0)
 const dialog=useRef<HTMLDialogElement>(null),title=useRef<HTMLHeadingElement>(null),opener=useRef<HTMLElement|null>(null),closed=useRef(new Set<Phase>()),openingShop=useRef(false),ack=useRef(acknowledge),pending=useRef<DismissIntent|null>(restored.current)
 ack.current=acknowledge
 const currentView=useRef(view);currentView.current=view
 const content=pending.current?.content??live
 const includesOffer=!!view&&!content.ownedName&&content.affordable
 // A native close event is captured even though it does not bubble. This
 // retries guidance deferred behind a different portal/dialog without polling.
 useEffect(()=>{const retry=()=>setDialogEpoch(value=>value+1);document.addEventListener('close',retry,true);return()=>document.removeEventListener('close',retry,true)},[])
 useEffect(()=>{
  const next=pending.current?.phase??candidate
  if(!view&&next&&!closed.current.has(next)&&!document.querySelector('dialog[open]')){if(!pending.current)setError('');setView(next)}
 },[candidate,view,dialogEpoch])
 useEffect(()=>{
  if(view&&!busy&&!pending.current&&(view==='intro'?intro:offer)===2){closed.current.add(view);setView(null)}
 },[view,intro,offer,busy])
 const recordShown=async()=>{
  if(!view||pending.current)return
  const phase=view
  try{await ack.current(phase,1);if(currentView.current===phase&&!pending.current)setError('')}catch{if(currentView.current===phase&&!pending.current)setError('Подтверждение пока не получено. Можно повторить или продолжить.')}
 }
 useEffect(()=>{
  const element=dialog.current;if(!view||!element)return
  if(document.querySelector('dialog[open]')){setView(null);return}
  opener.current=document.activeElement instanceof HTMLElement?document.activeElement:null;openingShop.current=false
  element.showModal();title.current?.focus({preventScroll:true})
  let frame=requestAnimationFrame(()=>{frame=requestAnimationFrame(()=>void recordShown())})
  return()=>{cancelAnimationFrame(frame);element.close();if(!openingShop.current)requestAnimationFrame(()=>opener.current?.isConnected&&opener.current.focus({preventScroll:true}))}
 },[view])
 useEffect(()=>{
  if(view!=='intro'||!includesOffer||pending.current)return
  let frame=requestAnimationFrame(()=>{frame=requestAnimationFrame(()=>void ack.current('offer',1).catch(()=>{if(currentView.current==='intro'&&!pending.current)setError('Подтверждение пока не получено.')}))})
  return()=>cancelAnimationFrame(frame)
 },[view,includesOffer])
 const dismiss=async(shop:boolean)=>{
  if(!view||busy)return
  // Retain the whole intent across partial/unknown replies. Freeze the visible
  // explanation while dismissing: late income cannot introduce a second offer
  // midway through an acknowledgement that did not include one.
  const intent=pending.current??{phase:view,offer:view==='intro'&&includesOffer,shop,content:{...content}}
  try{sessionStorage.setItem(pendingKey(profileID),JSON.stringify(intent))}catch{setError('Не удалось сохранить ответ в этой вкладке. Повтори действие.');return}
  pending.current=intent;setBusy(true);setError('')
  try{
   await ack.current(intent.phase,2)
   if(intent.offer)await ack.current('offer',2)
   closed.current.add(intent.phase);if(intent.offer)closed.current.add('offer')
   sessionStorage.removeItem(pendingKey(profileID));pending.current=null;openingShop.current=intent.shop;setView(null)
   if(intent.shop)onShop()
  }catch{setError('Не удалось сохранить ответ. Повтори подтверждение.')}
  finally{setBusy(false)}
 }
 if(!view)return null
 return <dialog className="quick-dialog menu-polish shop-guidance" ref={dialog} aria-labelledby="shop-guidance-title" onCancel={event=>{event.preventDefault();if(!pending.current)void dismiss(false)}}>
  <header><h2 id="shop-guidance-title" ref={title} tabIndex={-1}>{view==='intro'?'Золото и предметы':'Хватит на первый предмет'}</h2><button aria-label="Закрыть знакомство с магазином" disabled={busy||!!pending.current} onClick={()=>void dismiss(false)}>×</button></header>
  <p>Золото зарабатывается в боях. На него можно купить дополнительный предмет и взять один тип с собой в матч.</p>
  {content.ownedName?<p>У тебя уже есть {content.ownedName.toLocaleLowerCase('ru-RU')}. Выбери предмет в магазине — повторная покупка не нужна.</p>:content.exampleName?<p>{content.exampleName}: {content.price} золота. {content.affordable?`У тебя ${content.gold} — хватает на покупку.`:`У тебя ${content.gold}, не хватает ${Math.max(0,content.price-content.gold)}. Заработай ещё в боях.`}</p>:<p>Все доступные применения уже открыты.</p>}
  <p>Купленные применения восстанавливаются к каждому матчу. Можно играть и без предмета.</p>
  <div className="shop-guidance-actions"><button className="quick-primary" disabled={busy||!!pending.current} onClick={()=>void dismiss(true)}>В магазин</button><button disabled={busy||!!pending.current} onClick={()=>void dismiss(false)}>Продолжить играть</button></div>
  {error&&<div className="shop-guidance-ack" role="status"><p>{error}</p><button disabled={busy} onClick={()=>pending.current?void dismiss(pending.current.shop):void recordShown()}>Повторить подтверждение</button></div>}
 </dialog>
}
