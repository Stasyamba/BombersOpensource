import type { Bomb, Snapshot } from '../../network/playableTransport'

export type ExplosionKind = 'ordinary' | 'dynamite'
type Observed = Pick<Snapshot, 'bombs' | 'match_id' | 'server_epoch_id' | 'sequence' | 'at_us' | 'phase'>
const key = (bomb: Bomb) => JSON.stringify([bomb.kind, bomb.owner, bomb.x, bomb.y])

/** Best effort for observed objects: no wire bomb ID or unobserved-event recovery. */
export function explosionCues(before: Observed | null, next: Observed, resuming = false): ExplosionKind[] {
  if (resuming || !before || before.phase !== 'playing' || !['playing', 'result'].includes(next.phase)
    || before.match_id !== next.match_id || before.server_epoch_id !== next.server_epoch_id
    || next.sequence <= before.sequence || next.at_us < before.at_us) return []
  const present = new Set(next.bombs.map(key))
  const disappeared = new Set<ExplosionKind>()
  for (const bomb of before.bombs) {
    if ((bomb.kind === 'ordinary' || bomb.kind === 'dynamite') && !present.has(key(bomb))) disappeared.add(bomb.kind)
  }
  return [...disappeared]
}
