import { useEffect, useRef } from 'react'
import type { EnergyRecovery } from '../ui/original/energy'
import { EnergyAvailability } from '../ui/gentle/EnergyAvailability'

export function QuickEntryButton({ energy, recovery, price, busy, reason, label = 'Играть', compactLabel, showMessages=true, onPlay }: {
  energy: number; recovery?: EnergyRecovery; price: number; busy: boolean; reason?: string; label?: string; compactLabel?: string; showMessages?:boolean; onPlay: () => void
}) {
  const available = recovery?.available_units ?? energy
  return <div className="quick-entry"><button data-quick-entry aria-label={`${label} · ${price} энергии`} className="quick-primary" disabled={busy || available < price || !!reason} onClick={onPlay}><span className={compactLabel?'entry-label-full':undefined}>{label}</span>{compactLabel&&<span className="entry-label-compact">{compactLabel}</span>} · {price}<span aria-hidden="true" className="energy-bolt"> ⚡</span><span className="battle-sr"> энергии</span></button>
    <EnergyAvailability energy={energy} recovery={recovery} price={price} showShortage={showMessages} />
    {showMessages && reason && <p className="quick-entry-message" role="status">{reason}</p>}
  </div>
}

export function ControlsIntro({ first, busy, error, onConfirm, onClose }: { first: boolean; busy: boolean; error: string; onConfirm: () => void; onClose: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null), heading = useRef<HTMLHeadingElement>(null)
  const opener = useRef(document.activeElement instanceof HTMLElement ? document.activeElement : null)
  useEffect(() => { dialog.current?.showModal(); heading.current?.focus(); return () => { dialog.current?.close(); requestAnimationFrame(() => opener.current?.isConnected && opener.current.focus()) } }, [])
  return <dialog className="quick-dialog controls-intro menu-polish" ref={dialog} aria-labelledby="controls-intro-heading" onCancel={event => { event.preventDefault(); onClose() }}>
    <header><h2 id="controls-intro-heading" tabIndex={-1} ref={heading}>{first ? 'Перед первым боем' : 'Движение и бомбы'}</h2><button aria-label="Закрыть подсказку" onClick={onClose}>×</button></header>
    <p className="keyboard-guidance"><kbd>WASD</kbd> / <kbd>← ↑ ↓ →</kbd> — движение · <kbd>Пробел</kbd> — бомба.</p><p className="touch-guidance">Двигайся экранными стрелками. Кнопка с бомбой ставит бомбу.</p>
    <div className="intro-frames"><figure><div className="intro-crop"><img src="/quick-loop/placed-bomb.png" alt="Игровой кадр: бомба рядом с героем, поблизости стены и проход." /></div><figcaption>Поставь бомбу</figcaption></figure><figure><div className="intro-crop"><img src="/quick-loop/blast-danger.png" alt="Игровой кадр: герой на линии огня в опасности." /></div><figcaption>Не стой на линии взрыва</figcaption></figure></div>
    <p>Сразу отойди, лучше за стену. Взрыв опасен и для тебя.</p>{!first&&<><p className="keyboard-guidance">X — применить дополнительный предмет, выбранный в магазине до матча.</p><p className="touch-guidance">Кнопка применения использует предмет, выбранный в магазине до матча.</p></>}{error && <p className="error" role="alert">{error}</p>}
    <div className="quick-dialog-actions"><button className="quick-primary" disabled={busy} onClick={onConfirm}>{busy ? 'Подтверждаем…' : first ? 'Понятно, играть' : 'Понятно'}</button>{first && <button onClick={onClose}>Назад</button>}</div>
  </dialog>
}
