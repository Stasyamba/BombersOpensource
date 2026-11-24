import { expect, it } from 'vitest'
import { battleCues } from '../../../src/ui/original/battleCues'
import type { Snapshot } from '../../../src/network/playableTransport'
const items = (uses = 3) => ['smoke', 'chameleon', 'small-medkit', 'medium-medkit'].map(code => ({ code, uses, total: 3 }))
const frame = (extra: Partial<Snapshot> = {}) => ({ phase: 'playing', match_id: 'one', server_epoch_id: 'epoch', sequence: 1, at_us: 100,
  players: [{ name: 'own', health: 15 }, { name: 'other', health: 15 }], bombs: [], equipment: { selected: 'smoke', items: items(), action: { cursor: 1 } }, ...extra } as Snapshot)
it('plays four own items only after confirmed consumption, independently of healing/visibility', () => {
  const before = frame(), next = frame({ sequence: 2, equipment: { selected: '', items: items(2), action: { cursor: 9 } } })
  expect(battleCues(before, next, 'own', 'uuid-own')).toEqual(['smoke','chameleon','small-medkit','medium-medkit'])
  expect(battleCues(before, frame({ sequence: 2, equipment: { selected: 'smoke', items: items(), action: { cursor: 2, error: 'rejected' } } }), 'own', 'uuid-own')).toEqual([])
  expect(battleCues(before, frame({ sequence: 2, players: [{ name:'own', health:20 }] as Snapshot['players'] }), 'own', 'uuid-own')).toEqual([])
  expect(battleCues(before, frame({ sequence: 2, equipment: { selected: '', items: null, action: { cursor: 2 } } }), 'own', 'uuid-own')).toEqual([])
})
it('uses personal mine contact receipt, not disappearance or arbitrary health loss', () => {
  const before = frame()
  expect(battleCues(before, frame({ sequence: 2, equipment: { ...before.equipment, mine_triggers: 1 } }), 'own', 'uuid-own')).toEqual(['mine-trigger'])
  expect(battleCues(before, frame({ sequence: 2, mines: [] }), 'own', 'uuid-own')).toEqual([])
  expect(battleCues(before, frame({ sequence: 2, players: [{ name:'own', health:10 }] as Snapshot['players'] }), 'own', 'uuid-own')).toEqual(['hurt'])
})
it('confirms placement using actual wire owner profile UUID, never nickname or rejected commands', () => {
  expect(battleCues(frame(), frame({ sequence: 2, bombs:[{ kind:'ordinary',owner:'uuid-own',x:1,y:2 }] }), 'own', 'uuid-own')).toEqual(['bomb-place'])
  expect(battleCues(frame(), frame({ sequence: 2, bombs:[{ kind:'ordinary',owner:'own',x:1,y:2 }] }), 'own', 'uuid-own')).toEqual([])
  expect(battleCues(frame(), frame({ sequence: 2, bombs:[{ kind:'ordinary',owner:'uuid-other',x:1,y:2 }] }), 'own', 'uuid-own')).toEqual([])
})
it('never replays baseline, recovery, history, other epoch/match, or cleanup', () => {
  const before = frame(), next = frame({ sequence:2, equipment: { ...beforeEquipment(), items: items(2), mine_triggers:1 } })
  expect(battleCues(null,next,'own','uuid-own')).toEqual([])
  expect(battleCues(before,next,'own','uuid-own',true)).toEqual([])
  for (const extra of [{ sequence:1 },{ at_us:99 },{ match_id:'two' },{ server_epoch_id:'other' },{ phase:'rooms' }]) expect(battleCues(before,{...next,...extra},'own','uuid-own')).toEqual([])
})
function beforeEquipment() { return frame().equipment }
