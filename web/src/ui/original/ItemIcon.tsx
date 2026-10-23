import './ItemIcon.css'
const supported = ['dynamite', 'mine', 'smoke', 'chameleon', 'small-medkit', 'medium-medkit']

/** Approved new artwork, kept separate from the original Flash assets. */
export function ItemIcon({ code }: { code: string }) {
  const index = supported.indexOf(code)
  if (index < 0) return <img className="item-icon" src="/placeholders/items/unknown.svg" alt="" aria-hidden="true" draggable={false} />
  return <span className="item-icon item-icon-atlas" data-item-icon={code} aria-hidden="true">
    <img src="/generated/items/atlas-v2.png" alt="" draggable={false} style={{ left: `${-(index % 3) * 100}%`, top: `${-Math.floor(index / 3) * 100}%` }} />
  </span>
}
