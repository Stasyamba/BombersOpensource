import type { Snapshot } from '../../network/playableTransport'

export function freshBattlePair(before: Snapshot | null, next: Snapshot, resuming = false): before is Snapshot {
  return !resuming && !!before && before.phase === 'playing' && ['playing', 'result'].includes(next.phase)
    && before.match_id === next.match_id && before.server_epoch_id === next.server_epoch_id
    && next.sequence > before.sequence && next.at_us >= before.at_us
}

/** Only confirmed own inventory uses and own contact receipts; no hidden opponent inference. */
export function battleCues(before: Snapshot | null, next: Snapshot, ownName: string, ownProfileID: string | undefined, resuming = false): string[] {
  if (!freshBattlePair(before, next, resuming)) return []
  const cues: string[] = []
  const own = next.players.find(player => player.name === ownName)
  const old = before.players.find(player => player.name === ownName)
  if (own && old && own.health < old.health) cues.push('hurt')
  const present = new Set(before.bombs.filter(b => b.kind === 'ordinary' && b.owner === ownProfileID).map(b => `${b.x},${b.y}`))
  if (ownProfileID && next.bombs.some(b => b.kind === 'ordinary' && b.owner === ownProfileID && !present.has(`${b.x},${b.y}`))) cues.push('bomb-place')
  const kinds = ['smoke', 'chameleon', 'small-medkit', 'medium-medkit']
  for (const kind of kinds) {
    const previous = before.equipment.items?.find(item => item.code === kind)
    const current = next.equipment.items?.find(item => item.code === kind)
    if (previous && current && current.uses < previous.uses) cues.push(kind)
  }
  if ((next.equipment.mine_triggers ?? 0) > (before.equipment.mine_triggers ?? 0)) cues.push('mine-trigger')
  return cues
}
