import { useEffect, useRef, useState } from 'react'
import './quick-search.css'
import { useArtworkSource } from '../ui/original/artAssets'

export function QuickSearchDialog({ startedAt, busy, cancelling, failed, uncertain, online, error, onCancel, onRetry }: {
  startedAt: number; busy: boolean; cancelling: boolean; failed: boolean; uncertain: boolean; online: boolean;
  error: string; onCancel: () => void; onRetry: () => void
}) {
  const bombImage = useArtworkSource('world.bomb')
  const dialog = useRef<HTMLDialogElement>(null)
  const heading = useRef<HTMLHeadingElement>(null)
  // Capture during render: the opening button becomes disabled in this commit.
  const opener = useRef(document.activeElement instanceof HTMLElement ? document.activeElement : null)
  const [now, setNow] = useState(Date.now)
  useEffect(() => {
    const element = dialog.current!
    element.showModal(); heading.current?.focus()
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => {
      window.clearInterval(timer); element.close()
      requestAnimationFrame(() => {
        // First entry arrives through a controls dialog whose confirm button
        // has already unmounted. Return to the current quick action in that case.
        const previous = opener.current
        const target = previous?.isConnected && previous.matches('button,a,input,select,textarea,[tabindex]') && !previous.matches(':disabled')
          ? previous : document.querySelector<HTMLElement>('[data-quick-entry]:not(:disabled)')
        target?.focus({ preventScroll: true })
      })
    }
  }, [])
  const seconds = Math.max(0, Math.floor((now - startedAt) / 1000))
  const status = !online ? 'Нет связи. Восстанавливаем подключение…' : cancelling ? 'Отменяем поиск…'
    : failed ? 'Поиск не завершён' : uncertain ? 'Уточняем состояние поиска…' : 'Подбираем соперников…'
  return <dialog ref={dialog} className="original-dialog quick-dialog quick-search-dialog menu-polish app-wide-dialog" aria-labelledby="quick-search-heading"
    aria-describedby="quick-search-description" onCancel={event => { event.preventDefault(); if (!busy && online) onCancel() }}>
    <header><h1 id="quick-search-heading" ref={heading} tabIndex={-1}>Поиск игры</h1><button type="button" aria-label="Закрыть поиск" disabled={busy||!online} onClick={onCancel}>×</button></header>
    <div className="quick-search-status"><img className="quick-search-bomb" src={bombImage} alt="" />
    <p id="quick-search-description" role="status">{status}</p></div>
    {!failed && <p className="quick-search-time" role="timer" aria-live="off" aria-label="Время поиска"><span>{Math.floor(seconds / 60)}:{String(seconds % 60).padStart(2, '0')}</span></p>}
    <p className="quick-search-note">Бой начнётся автоматически. До его начала поиск можно отменить.</p>
    {error && <p className="error" role="alert">{error}</p>}
    <div className="room-actions">
      {(failed || uncertain) && <button disabled={busy || !online} onClick={onRetry}>{uncertain ? 'Проверить поиск' : 'Искать снова'}</button>}
      <button className="secondary" disabled={busy || !online} onClick={onCancel}>{cancelling ? 'Отменяем…' : failed ? 'Закрыть' : 'Отменить поиск'}</button>
    </div>
  </dialog>
}
