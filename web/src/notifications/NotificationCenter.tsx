import { useEffect, useId, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { itemNames, type Catalog } from '../PlayableContent'
import { resultTitle, SurvivalCarryDetails } from '../PlayableResults'
import { notificationDelta, notificationLabel, notificationPage, notificationQuery, unreadIDs, type NotificationPage, type NotificationView, type PersistentNotification } from './model'
import './notifications.css'

type Request = <T>(path: string, init?: RequestInit) => Promise<T>
const currencies: Record<string,string> = { premium:'Платная валюта', gold:'Золото', crystal:'Кристаллы', energy:'Энергия' }
const dateFormat = new Intl.DateTimeFormat('ru-RU', { day:'numeric', month:'long', hour:'2-digit', minute:'2-digit' })
function dateText(value: string): string {
  const date = new Date(value)
  return Number.isFinite(date.getTime()) ? dateFormat.format(date) : 'Время не указано'
}
function title(event: PersistentNotification, catalog: Catalog | null): string {
  if (event.type === 'purchase' && event.purchase) {
    const { kind,code } = event.purchase
    if (kind === 'item') return `Приобретён предмет: ${notificationLabel(itemNames,code,'дополнительный предмет')}`
    if (kind === 'character') return `Открыт герой: ${catalog?.characters.find(value => value.code === code)?.name ?? 'бомбастер'}`
    if (kind === 'color') return `Цвет героя изменён: ${catalog?.characters.find(value => value.code === code)?.name ?? 'бомбастер'}`
    return 'Обмен ресурсов завершён'
  }
  if (event.result) return resultTitle({ state:event.result.state, outcome:event.result.outcome ?? '', place_from:event.result.place_from ?? 0, place_to:event.result.place_to ?? 0 })
  return 'Сохранённое событие'
}
function NotificationDetails({ event }: { event: PersistentNotification }) {
  if (event.type === 'purchase' && event.purchase) return <>
    {event.purchase.kind === 'item' && <p>Запас предмета на каждый матч обновлён.</p>}
    {event.purchase.kind === 'color' && <p>Новая расцветка сохранена. Характеристики героя прежние.</p>}
    <ul className="notification-changes">{event.purchase.changes?.map(change => <li key={change.currency}>{notificationLabel(currencies,change.currency,'Ресурс')}: <b>{notificationDelta(change.delta)}</b></li>)}</ul>
  </>
  const result = event.result
  if (!result) return <p>Подробности этого события недоступны. Актуальные остатки можно посмотреть в профиле.</p>
  return <>
    <p>Опыт: {notificationDelta(result.xp)} · Добыча золота: {Number.isSafeInteger(result.gold) ? result.gold : '—'}</p>
    {result.gold_survival !== undefined && <p>Золото за время в бою: {notificationDelta(result.gold_survival)}</p>}
    <SurvivalCarryDetails result={result} />
    {!!result.milestone_crystals && <p>100 быстрых матчей: {notificationDelta(result.milestone_crystals)} кристалл.</p>}
    {result.resources?.filter(resource => resource.kind !== 'resource.gold' && resource.amount !== 0).map(resource => <p key={resource.kind}>Добыча: {notificationLabel(currencies,resource.kind.replace('resource.',''),'ресурс')} {notificationDelta(resource.amount)}</p>)}
    {result.state === 'canceled' && <p>Матч отменён.{result.energy_refunded != null && <> Возвращено энергии: {result.energy_refunded}.</>}</p>}
    {result.level_awards?.map(award => <p key={award.level}>Новый уровень {award.level}{award.gold != null && <> · золото {notificationDelta(award.gold)}</>}{award.minimum_energy != null && <> · энергия не ниже {award.minimum_energy}</>}</p>)}
  </>
}

export function NotificationCenter({ api, catalog, online, profileVersion, refresh }: { api:Request; catalog:Catalog|null; online:boolean; profileVersion?:string; refresh:(replace?:boolean)=>Promise<void> }) {
  const label = useId()
  const [open,setOpen] = useState(false)
  const [view,setView] = useState<NotificationView>('unread')
  const [cursor,setCursor] = useState<string|null>(null)
  const [page,setPage] = useState<NotificationPage|null>(null)
  const [hasUnread,setHasUnread] = useState<boolean>()
  const [loading,setLoading] = useState(false)
  const [error,setError] = useState('')
  const [reload,setReload] = useState(0)
  const [ackBusy,setAckBusy] = useState(false)
  const [pendingIDs,setPendingIDs] = useState<string[]|null>(null)
  const [ackError,setAckError] = useState('')
  const dialog = useRef<HTMLDialogElement>(null)
  const heading = useRef<HTMLHeadingElement>(null)
  const trigger = useRef<HTMLButtonElement>(null)
  const wasOpen = useRef(false)
  const ackRequest = useRef<AbortController|null>(null)
  const mounted = useRef(true)
  const version = useRef(profileVersion)
  version.current = profileVersion
  useEffect(() => { mounted.current=true;return () => { mounted.current=false;ackRequest.current?.abort() } }, [])
  useEffect(() => {
    const element=dialog.current
    if (!element) return
    if (open) { if (!element.open) element.showModal(); heading.current?.focus(); wasOpen.current=true }
    else { if (element.open) element.close(); if (wasOpen.current) trigger.current?.focus({preventScroll:true}); wasOpen.current=false }
  },[open])
  useEffect(() => {
    if (!online || ackBusy) { setLoading(false);return }
    let alive=true
    let timer:ReturnType<typeof setTimeout>|undefined
    let timeout:ReturnType<typeof setTimeout>|undefined
    let request:AbortController|undefined
    const read = async () => {
      request=new AbortController()
      let timedOut=false
      const current=request
      timeout=setTimeout(() => { timedOut=true;current.abort() },10000)
      if (open) setLoading(true)
      try {
        const data=notificationPage(await api<unknown>(notificationQuery(view,cursor,open),{signal:request.signal}))
        if (!alive) return
        setHasUnread(data.has_unread);setError('')
        if (open) setPage(data)
        // The event is information only. Obtain authoritative profile state;
        // never add a delta to the locally displayed balance.
        if (version.current && data.profile_version !== version.current) void refresh(false)
      } catch (error) {
        if (alive && (timedOut || !request.signal.aborted)) setError(timedOut ? 'Не удалось дождаться уведомлений. Повторяем загрузку.' : error instanceof Error ? error.message : 'Уведомления временно недоступны.')
      } finally {
        clearTimeout(timeout)
        if (alive) { setLoading(false);timer=setTimeout(() => void read(),5000+Math.floor(Math.random()*1000)) }
      }
    }
    void read()
    return () => { alive=false;request?.abort();clearTimeout(timer);clearTimeout(timeout) }
  },[api,refresh,online,ackBusy,open,view,cursor,reload])
  const changeView = (value:NotificationView) => { setView(value);setCursor(null);setPage(null);setError('') }
  const acknowledge = async (ids:string[]) => {
    if (!online || ackRequest.current || !ids.length) return
    const request=new AbortController();ackRequest.current=request
    let timedOut=false
    const timeout=setTimeout(() => { timedOut=true;request.abort() },10000)
    setAckBusy(true);setPendingIDs(ids);setAckError('')
    try {
      const result=await api<{acked:number}>('/api/notifications/ack',{method:'POST',body:JSON.stringify({ids}),signal:request.signal})
      if (!mounted.current || request.signal.aborted) return
      if (result.acked !== ids.length) throw new Error('Не удалось подтвердить отметку всех уведомлений.')
      setPendingIDs(null)
      if (view==='unread') { setCursor(null);setPage(null) }
    } catch {
      if (mounted.current && (timedOut || !request.signal.aborted)) setAckError('Отметка пока не подтверждена. Можно повторить её для тех же уведомлений.')
    } finally {
      clearTimeout(timeout)
      if (ackRequest.current===request) ackRequest.current=null
      if (mounted.current) setAckBusy(false)
    }
  }
  const ids=unreadIDs(page)
  const blocked=!online || loading || ackBusy || pendingIDs!==null
  return <span className="notification-center">
    <button className="notification-trigger" ref={trigger} onClick={() => { if (online) changeView('unread');setOpen(true) }} aria-haspopup="dialog">Уведомления{hasUnread && <span className="notification-new">Новые</span>}</button>
    {createPortal(<dialog className="original-dialog notification-dialog" ref={dialog} aria-labelledby={label} onCancel={() => setOpen(false)} onClose={() => setOpen(false)}>
      <header><h1 id={label} tabIndex={-1} ref={heading}>Уведомления</h1><button className="original-close" aria-label="Закрыть уведомления" onClick={() => setOpen(false)} /></header>
      <p className="notification-intro">Покупки и награды уже сохранены в профиле. Здесь можно посмотреть события и отметить прочитанные.</p>
      <div className="notification-views" role="group" aria-label="Показать уведомления"><button aria-pressed={view==='unread'} disabled={!online || loading || ackBusy} onClick={() => changeView('unread')}>Непрочитанные</button><button aria-pressed={view==='history'} disabled={!online || loading || ackBusy} onClick={() => changeView('history')}>История</button></div>
      {!online && <p className="notification-error" role="status">Нет связи.{page && ' Показана последняя полученная страница.'} Обновление и отметки доступны после подключения.</p>}
      {error && <p className="notification-error" role="status">{error} <button disabled={loading || !online} onClick={() => setReload(value=>value+1)}>Повторить загрузку</button></p>}
      {loading && !page && <p role="status">Загружаем уведомления…</p>}
      {page && !page.notifications.length && <p className="notification-empty">{cursor ? 'На этой странице уведомлений нет. Вернись к началу.' : view==='unread' ? 'Непрочитанных уведомлений нет.' : 'Уведомлений пока нет.'}</p>}
      <ol className="notification-list">{page?.notifications.map(event => <li key={event.id} data-notification-id={event.id} data-read={!!event.read_at}>
        <div className="notification-row-head"><h2>{title(event,catalog)}</h2><time dateTime={event.created_at}>{dateText(event.created_at)}</time></div>
        <NotificationDetails event={event}/>
        {event.read_at ? <span className="notification-read">Прочитано</span> : <button className="notification-read-action" disabled={blocked} onClick={() => void acknowledge([event.id])}>Отметить прочитанным</button>}
      </li>)}</ol>
      {ackError && <p className="notification-error" role="status">{ackError}</p>}
      {pendingIDs && !ackBusy && <button className="notification-retry" disabled={!online} onClick={() => void acknowledge(pendingIDs)}>Повторить отметку</button>}
      {ackBusy && <p role="status">Сохраняем отметку…</p>}
      <footer className="notification-actions"><button disabled={blocked || !ids.length} onClick={() => void acknowledge(ids)}>Прочитана вся страница</button><button disabled={!online || loading || ackBusy} onClick={() => { setCursor(null);setReload(value=>value+1) }}>К началу</button><button disabled={!online || loading || ackBusy || !page?.has_more || !page.next_cursor} onClick={() => { setCursor(page?.next_cursor ?? null);setPage(null) }}>Дальше</button></footer>
    </dialog>,document.body)}
  </span>
}
