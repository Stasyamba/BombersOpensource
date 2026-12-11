import { useEffect, useRef, useState } from 'react'
import type { Room } from './PlayableRooms'

export function readRoomInvitation(): string | null {
  return new URLSearchParams(window.location.hash.slice(1)).get('invite')
}

export function roomInvitationURL(token: string): string {
  const url = new URL('/', window.location.origin)
  url.hash = new URLSearchParams({ invite: token }).toString()
  return url.href
}

export function RoomInvitation({ room, token, onClose }: { room: Room; token: string; onClose: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null)
  const input = useRef<HTMLInputElement>(null)
  const [status, setStatus] = useState('')
  const url = roomInvitationURL(token)

  useEffect(() => {
    const element = dialog.current!
    const opener = document.activeElement
    element.showModal()
    return () => {
      element.close()
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus({ preventScroll: true })
    }
  }, [])

  const copy = async () => {
    try {
      if (!navigator.clipboard) throw new Error()
      await navigator.clipboard.writeText(url)
      setStatus('Ссылка скопирована.')
    } catch {
      input.current?.focus()
      input.current?.select()
      try {
        if (document.execCommand('copy')) {
          setStatus('Ссылка скопирована.')
          return
        }
      } catch { /* Selection stays available for manual copy. */ }
      setStatus('Ссылка выделена. Скопируй её вручную.')
    }
  }

  const share = async () => {
    try {
      await navigator.share({ title: 'Бомбастеры · Приглашение', url })
    } catch (error) {
      if (!(error instanceof DOMException && error.name === 'AbortError')) await copy()
    }
  }

  return <dialog ref={dialog} className="quick-dialog invite-dialog menu-polish original-dialog" aria-labelledby="invite-heading"
    onCancel={event => { event.preventDefault(); onClose() }}>
    <header><h2 id="invite-heading">Пригласить друга</h2><button type="button" autoFocus aria-label="Закрыть" onClick={onClose}>×</button></header>
    <p>Отправь ссылку другу. Он сможет занять свободное место в этой комнате.</p>
    <p className="invite-room-caption"><b>{room.title}</b> <small>· #{room.short_code}</small></p>
    <label className="invite-url-label" htmlFor="room-invitation-url">Ссылка-приглашение</label>
    <input id="room-invitation-url" ref={input} type="url" value={url} readOnly spellCheck={false} onFocus={event => event.currentTarget.select()}/>
    <div className="invite-actions">
      <button type="button" className="quick-primary" onClick={() => void copy()}>Копировать ссылку</button>
      {!!navigator.share && <button type="button" onClick={() => void share()}>Поделиться</button>}
    </div>
    <p className="invite-copy-status" role="status">{status}</p>
  </dialog>
}
