import { createUUID } from './ui/uuid'
import { useEffect, useId, useState } from 'react'
import { arenaLabel, arenaLocation } from './ui/original/locations'
import { ItemIcon } from './ui/original/ItemIcon'
import { HeroLayers, currentHeroColor } from './ui/original/HeroLayers'
import './ui/gentle/shop.css'
import type { Level } from './PlayableResults'
import type { CrystalCheckout } from './distribution/useCrystalCheckout'
import { itemCombatUses, nextItemPrice, type ItemPricing } from './itemPricing'

export type ItemUses = { code: string; uses: number }
export type ContentProfile = { profile_id?:string; selected_item_code?: string|null; shop_intro_state?:number;shop_offer_state?:number;shop_intro_eligible?:boolean; controls_intro_ack?: string | null; nickname: string; level: number; gold: number; crystals: number; character_code: string; owned_characters: string[]; owned_items: ItemUses[]; character_colors?: {character_code: string; color_code: string}[]; quick_matches_completed?: number; quick_match_crystal_awarded?: boolean }
type Character = { code: string; name: string; max_health: number; price_gold: number; required_level: number }
type Item = ItemPricing & { code: string; name: string; max_uses_per_match: number; required_level: number }
type Offer = { code: string; crystal_price: number; granted_currency: string; granted_amount: number }
type HeroColor = { code: string; name: string; price_crystal: number }
type Arena = { code: string; location_code?: string; rows: string[] }
export type Catalog = { locations?: { code: string; name: string; required_level: number }[]; characters: Character[]; items: Item[]; offers: Offer[]; maps: Arena[]; colors?: HeroColor[]; levels?: Level[] }
export const itemCodes = ['dynamite', 'mine', 'smoke', 'chameleon', 'small-medkit', 'medium-medkit'] as const
export const itemNames: Record<string, string> = { dynamite: 'Динамит', mine: 'Мина', smoke: 'Дым', chameleon: 'Хамелеон', 'small-medkit': 'Малая аптечка', 'medium-medkit': 'Средняя аптечка' }
const itemDescriptions: Record<string, string> = { dynamite: 'Взрывается через 2 с. Урон 15, лучи до 7 клеток с боковыми ответвлениями. Основные лучи пробивают первый камень и заканчиваются на нём.', mine: 'Ставит одну мину под героем. Взведение 2 с, урон 15.', smoke: 'Облако на месте применения. Закрывает обзор всем на 130 с.', chameleon: 'Полупрозрачность на 15 с. Герой остаётся уязвимым.', 'small-medkit': 'Сразу +5 здоровья, до максимума. При полном здоровье не тратится.', 'medium-medkit': 'Сразу +10 здоровья, до максимума. При полном здоровье не тратится.' }
export { spriteName } from './ui/original/HeroLayers'
export const usesLabel=(n:number)=>`${n} ${n%100>=11&&n%100<=14?'применений':n%10===1?'применение':n%10>=2&&n%10<=4?'применения':'применений'} за матч`
export const actionID = createUUID
const crystalsLabel=(n:number)=>`${n} ${n%100>=11&&n%100<=14?'кристаллов':n%10===1?'кристалл':n%10>=2&&n%10<=4?'кристалла':'кристаллов'}`
const currencyName: Record<string, string> = { gold: 'золота', crystal: 'кристаллов', energy: 'энергии' }

type Mutation = { path: string; body: object }
export function pendingContent(nickname: string): Mutation | null {
  try {
    const saved = JSON.parse(sessionStorage.getItem(`bombers-pending-content:${nickname}`) ?? 'null') as Mutation | null
    return saved && ['/api/purchase', '/api/character', '/api/arena', '/api/item-selection'].includes(saved.path) && saved.body ? saved : null
  } catch { return null }
}
type Props = { catalog: Catalog; profile: ContentProfile; checkout?: CrystalCheckout; arenaCode: string; locked: boolean; ready: boolean; inRoom?: boolean; mutate: (path: string, body: object) => Promise<unknown>; refresh: () => Promise<void> }

type ShopCategory = 'items' | 'characters' | 'colors'
function GearTabs<T extends string>({ options, value, onChange, label, id }: { options: readonly (readonly [T, string])[]; value: T; onChange: (value: T) => void; label: string; id: string }) {
  return <div role="tablist" aria-label={label} className="gear-tabs">{options.map(([key, title], index) => <button key={key} type="button" role="tab" id={`${id}-${key}`} aria-controls={`${id}-panel`} aria-selected={value === key} tabIndex={value === key ? 0 : -1} onClick={() => onChange(key)} onKeyDown={event => {
    const next = event.key === 'ArrowRight' ? (index + 1) % options.length : event.key === 'ArrowLeft' ? (index + options.length - 1) % options.length : event.key === 'Home' ? 0 : event.key === 'End' ? options.length - 1 : -1
    if (next < 0) return
    event.preventDefault(); onChange(options[next][0]); (event.currentTarget.parentElement?.children[next] as HTMLButtonElement)?.focus()
  }}>{title}</button>)}</div>
}
function HeroPortrait({ code, colorCode }: { code: string; colorCode?: string }) {
  return <span className="gear-hero-art" aria-hidden="true"><HeroLayers character={code} colorCode={colorCode} /></span>
}

export function PlayableContent({catalog,profile,ready,mutate,refresh,checkout}:Props){
 const pendingKey=`bombers-pending-content:${profile.nickname}`,categoryID=useId()
 const[category,setCategory]=useState<ShopCategory>('items'),[selected,setSelected]=useState(profile.selected_item_code||'small-medkit')
 const[heroPreview,setHeroPreview]=useState(profile.character_code),[colorPreview,setColorPreview]=useState(currentHeroColor(profile,profile.character_code))
 const[busy,setBusy]=useState(false),[pending,setPending]=useState<Mutation|null>(()=>pendingContent(profile.nickname)),[message,setMessage]=useState('')
 const savedColor=currentHeroColor(profile,heroPreview)
 useEffect(()=>setColorPreview(savedColor),[heroPreview,savedColor])
 const execute=async(request:Mutation)=>{
  if(busy)return;setBusy(true);setMessage('');setPending(request);sessionStorage.setItem(pendingKey,JSON.stringify(request))
  try{await mutate(request.path,request.body);sessionStorage.removeItem(pendingKey);setPending(null);setMessage('Сохранено.');await refresh()}
  catch(error){const status=(error as{status?:number}).status;if(status===undefined||status>=500||status===401)setMessage('Подтверждение пока не получено. Проверь результат, чтобы продолжить.');else{sessionStorage.removeItem(pendingKey);setPending(null);setMessage(error instanceof Error?error.message:'Действие отклонено.');await refresh()}}
  finally{setBusy(false)}
 }
 const blocked=busy||pending!==null,stock=(code:string)=>profile.owned_items.find(x=>x.code===code)?.uses??0
 const item=catalog.items.find(x=>x.code===selected)??catalog.items[0],uses=item?stock(item.code):0,price=item?nextItemPrice(item,uses):0
 const combatUses = item ? itemCombatUses(item, uses) : 0
 const mineTier = item?.code === 'mine' && (item.uses_per_tier ?? 1) > 1
 const reason=!item?'Каталог загружается.':uses>=item.max_uses_per_match?'Все применения уже открыты.':profile.level<item.required_level?`Откроется с ${item.required_level}-го уровня.`:profile.gold<price?`Не хватает ${price-profile.gold} золота.`:''
 const buy=(kind:string,code:string,amount:number)=>void execute({path:'/api/purchase',body:{operation_id:actionID(),kind,code,[kind==='offer'?'expected_price_crystal':'expected_price_gold']:amount}})
 const chooseItem=(code:string|null)=>void execute({path:'/api/item-selection',body:{operation_id:actionID(),item_code:code}})
 const equipped=catalog.items.find(x=>x.code===profile.selected_item_code&&stock(x.code)>0)
 const hero=catalog.characters.find(x=>x.code===heroPreview)??catalog.characters[0],color=catalog.colors?.find(x=>x.code===colorPreview)
 const heroOwned=hero&&profile.owned_characters.includes(hero.code),heroReason=!hero?'':profile.level<hero.required_level?`Откроется с ${hero.required_level}-го уровня.`:profile.gold<hero.price_gold?`Не хватает ${hero.price_gold-profile.gold} золота.`:''
 const chooseHero=()=>{if(!hero)return;if(heroOwned)void execute({path:'/api/character',body:{operation_id:actionID(),character_code:hero.code}});else buy('character',hero.code,hero.price_gold)}
 const colorReason=!profile.owned_characters.includes(heroPreview)?'Сначала открой этого героя.':savedColor===colorPreview?'Этот цвет уже выбран.':color&&profile.crystals<color.price_crystal?'Не хватает кристаллов.':''
 return <section className="content-panel shop-panel" aria-label="Магазин">
  <GearTabs id={categoryID} label="Разделы магазина" value={category} onChange={setCategory} options={[[ 'items','Предметы'],['characters','Герои'],['colors','Расцветки']]}/>
  <p className="shop-balance">{profile.gold} золота · {crystalsLabel(profile.crystals)}</p>
  {ready&&<p className="shop-note">Новые покупки пригодятся в следующих матчах.</p>}
  <section id={`${categoryID}-panel`} role="tabpanel" aria-labelledby={`${categoryID}-${category}`}>
   {category==='items'?<>
    <div className="shop-layout"><div className="shop-grid" aria-label="Предметы магазина">{catalog.items.map(value=><button key={value.code} className="shop-card" data-shop-item={value.code} data-stock={value.code} aria-label={`Осмотреть: ${value.name}${equipped?.code===value.code?' · выбран для матча':''}`} aria-pressed={item?.code===value.code} onClick={()=>setSelected(value.code)}><ItemIcon code={value.code}/><span>{value.name}</span><small className="shop-equipped" aria-hidden={equipped?.code!==value.code}>{equipped?.code===value.code?'Выбран':' '}</small></button>)}</div>
    {item&&<article className="shop-detail" data-offer={item.code}><header><ItemIcon code={item.code}/><h3>{item.name}</h3></header><p className="shop-effect">{itemDescriptions[item.code]}</p><p><b>{usesLabel(combatUses)}</b> <span className="shop-muted">из {itemCombatUses(item, item.max_uses_per_match)}</span></p><div className="arena-uses-track" aria-hidden="true">{Array.from({length:item.max_uses_per_match},(_,index)=><i key={index} className={index<uses?'opened':undefined}/>)}</div><p className="shop-muted">{mineTier ? `Куплено ступеней: ${uses} из ${item.max_uses_per_match}. Запас восстанавливается к каждому матчу.` : 'Восстанавливаются к каждому матчу'}</p><p className="shop-next-price">{uses>=item.max_uses_per_match?'Все применения открыты':mineTier?`${combatUses} → ${itemCombatUses(item, uses + 1)} мин на матч · ${price} золота`:uses===0?`Первое применение: ${price} золота`:`До ${uses+1} применений за матч: ${price} золота`}</p>
     <div className="shop-actions"><button className={uses===0?"quick-primary":undefined} disabled={blocked||!!reason} onClick={()=>buy('item',item.code,price)}>{uses===0?'Купить':`Добавить +${item.uses_per_tier ?? 1}`}</button><button className={uses>0&&equipped?.code!==item.code?"quick-primary":undefined} disabled={blocked||ready||uses===0||equipped?.code===item.code} onClick={()=>chooseItem(item.code)}>{equipped?.code===item.code?'Выбран':'Взять в матч'}</button></div><p className="shop-reason" role="status">{reason|| (equipped?.code===item.code?'Этот предмет выбран для следующих матчей.':uses>0?'Можно взять один тип предмета.':'Сначала купи применение.')}</p>
    </article>}</div>
    <button className="shop-none" aria-pressed={!equipped} disabled={blocked||ready||!equipped} onClick={()=>chooseItem(null)}>{equipped?'Без предмета':'Без предмета · выбран'}</button>
   </>:category==='characters'?<div className="shop-heroes"><div className="shop-hero-grid">{catalog.characters.map(value=><button key={value.code} className="shop-hero-card" aria-pressed={hero?.code===value.code} onClick={()=>setHeroPreview(value.code)}><HeroPortrait code={value.code} colorCode={currentHeroColor(profile,value.code)}/><b>{value.name}</b><small>{value.max_health} здоровья</small><small className="shop-hero-selected">{profile.character_code===value.code?'Выбран':' '}</small></button>)}</div>{hero&&<section className="shop-hero-detail"><h3>{hero.name}</h3><p>{heroOwned?'Герой уже твой.':`Постоянный доступ · ${hero.price_gold} золота`}</p><button className="quick-primary" disabled={blocked||hero.code===profile.character_code||!heroOwned&&!!heroReason} onClick={chooseHero}>{hero.code===profile.character_code?'Выбран':heroOwned?'Выбрать героя':`Открыть · ${hero.price_gold} золота`}</button>{!heroOwned&&<p>{heroReason}</p>}</section>}</div>:<section className="shop-colors" aria-label="Расцветка героя"><div className="shop-color-heroes">{catalog.characters.map(value=><button key={value.code} aria-pressed={heroPreview===value.code} onClick={()=>setHeroPreview(value.code)}>{value.name}</button>)}</div><div className="shop-color-preview"><HeroPortrait code={heroPreview} colorCode={colorPreview}/><div><h3>{hero?.name} · {color?.name??'Исходный'}</h3><p>Цвет не меняет характеристики.</p></div></div><div className="shop-color-options">{catalog.colors?.map(value=><button key={value.code} data-color-option={value.code} aria-pressed={value.code===colorPreview} onClick={()=>setColorPreview(value.code)}><i className={`color-swatch ${value.code}`} aria-hidden="true"/>{value.name}{savedColor===value.code&&' · сейчас'}</button>)}</div><p>Каждая смена оплачивается отдельно, включая возврат к исходному цвету.</p><button className="quick-primary" disabled={blocked||!!colorReason||!color} onClick={()=>color&&void execute({path:'/api/purchase',body:{operation_id:actionID(),kind:'color',code:heroPreview,color_code:color.code,expected_price_crystal:color.price_crystal}})}>Сменить цвет · {crystalsLabel(color?.price_crystal??0)}</button><p>{colorReason}</p><p className="shop-muted">После 100 завершённых быстрых матчей — 1 кристалл, один раз.</p></section>}
  </section>
  <div className="shop-operation" role="status" tabIndex={message?0:undefined}>{message|| (pending?'Есть неподтверждённое действие.':'')}{pending&&<button disabled={busy} onClick={()=>void execute(pending)}>Проверить результат</button>}</div>
  <details className="shop-exchange" onToggle={event=>{if(event.currentTarget.open)void checkout?.load()}}>
    <summary>{checkout?'Кристаллы и обмен ресурсов':'Обмен кристаллов на ресурсы'}</summary>
    {checkout?<section aria-label="Пополнение кристаллов">
      {checkout.offers.map(offer=><button type="button" key={offer.sku} disabled={!checkout.online||checkout.busy||checkout.pending} onClick={()=>void checkout.start(offer.sku)}>{offer.label}</button>)}
      {checkout.message&&<p role="status">{checkout.message}</p>}
      {checkout.busy&&<p role="status">Проверяем покупку на площадке…</p>}
      {!checkout.loaded&&!checkout.busy&&<button type="button" disabled={!checkout.online} onClick={()=>void checkout.load()}>Проверить доступные покупки</button>}
      {checkout.loaded&&!checkout.offers.length&&<p>Нет доступных предложений.</p>}
      {(checkout.pending||checkout.canRecover)&&<button type="button" disabled={!checkout.online||checkout.busy} onClick={()=>void checkout.recover()}>{checkout.pending?'Проверить результат покупки':'Восстановить покупку'}</button>}
    </section>:<p>Пополнение кристаллов пока недоступно.</p>}{catalog.offers.map(value=><div key={value.code} data-offer={value.code}><span>+{value.granted_amount} {currencyName[value.granted_currency]}</span><button disabled={blocked||profile.crystals<value.crystal_price} onClick={()=>buy('offer',value.code,value.crystal_price)}>{crystalsLabel(value.crystal_price)}</button></div>)}</details>
 </section>
}
