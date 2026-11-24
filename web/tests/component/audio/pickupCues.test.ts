import { expect, it } from 'vitest'
import { PickupSoundCues } from '../../../src/ui/original/pickupCues'
import type { PickupCollections, PickupTotals } from '../../../src/ui/original/battleHud'
const counts = (extra: Partial<PickupCollections> = {}): PickupCollections => ({ capacity:0,range:0,speed:0,health:0,gold:0,...extra })
const totals = (collected?: PickupCollections, extra: Partial<PickupTotals> = {}): PickupTotals => ({ capacity:0,power_cells:0,speed_milli_cells_per_second:0,healed_health:0,gold:0,...(collected ? {collected} : {}),...extra })
const frame = (sequence: number, collected = counts(), extra = {}) => ({ match_id:'one',server_epoch_id:'epoch',sequence,at_us:sequence*100,phase:'playing',pickup_totals:totals(collected),...extra })
for (const [kind, cue] of [['capacity','pickup-upgrade'],['range','pickup-upgrade'],['speed','pickup-upgrade'],['health','pickup-heal'],['gold','pickup-gold']] as const) it(`confirms own ${kind} collection, including zero gain`, () => {
  const cursor = new PickupSoundCues()
  expect(cursor.observe(frame(1),'own')).toEqual([])
  expect(cursor.observe(frame(2,counts({[kind]:1})),'own')).toEqual([cue])
  expect(cursor.observe(frame(2,counts({[kind]:2})),'own')).toEqual([])
  expect(cursor.observe(frame(3,counts({[kind]:1})),'own')).toEqual([])
})
it('coalesces several same-family pickups instead of queuing counts or voices', () => {
  const cursor=new PickupSoundCues();cursor.observe(frame(1),'own')
  expect(cursor.observe(frame(2,counts({capacity:1000,range:5,speed:4,health:7,gold:10})),'own')).toEqual(['pickup-upgrade','pickup-heal','pickup-gold'])
})
it('ignores tile spawn/destruction/another player, item healing and result gold without a personal consumed receipt', () => {
  const cursor=new PickupSoundCues();cursor.observe(frame(1),'own')
  const unrelated={...frame(2),tiles:[],players:[{name:'own',health:15},{name:'other',health:20}],equipment:{items:[{code:'small-medkit',uses:0}],action:{cursor:2,error:'rejected'}}}
  expect(cursor.observe(unrelated,'own')).toEqual([])
  expect(cursor.observe(frame(3,counts(),{phase:'result',pickup_totals:totals(counts(),{gold:100,healed_health:10})}),'own')).toEqual([])
  expect(cursor.observe(frame(4,counts({gold:1}),{phase:'result'}),'own')).toEqual([])
})
it('separates baseline, reconnect, recipient, epoch and match scopes', () => {
  const cursor=new PickupSoundCues()
  expect(cursor.observe(frame(1,counts({gold:5})),'own')).toEqual([])
  expect(cursor.observe(frame(2,counts({gold:6})),'own')).toEqual(['pickup-gold'])
  expect(cursor.observe(frame(3,counts({gold:20})),'own',true)).toEqual([])
  expect(cursor.observe(frame(4,counts({gold:20})),'own')).toEqual([])
  expect(cursor.observe(frame(5,counts({gold:21})),'own')).toEqual(['pickup-gold'])
  expect(cursor.observe(frame(6,counts({gold:30}),{server_epoch_id:'new'}),'own')).toEqual([])
  expect(cursor.observe(frame(7,counts({gold:40}),{server_epoch_id:'new'}),'different-recipient')).toEqual([])
  expect(cursor.observe(frame(1,counts({gold:50}),{match_id:'two'}),'own')).toEqual([])
})
it('never lowers high-water on history rollback or replays its restoration', () => {
  const cursor=new PickupSoundCues();cursor.observe(frame(1),'own')
  expect(cursor.observe(frame(2,counts({health:1})),'own')).toEqual(['pickup-heal'])
  expect(cursor.observe(frame(3),'own')).toEqual([])
  expect(cursor.observe(frame(4,counts({health:1})),'own')).toEqual([])
  expect(cursor.observe(frame(5,counts({health:2})),'own')).toEqual(['pickup-heal'])
  expect(cursor.observe(frame(4,counts({health:100})),'own')).toEqual([])
  expect(cursor.observe(frame(6,counts({health:100}),{at_us:1}),'own')).toEqual([])
})
it('treats missing or invalid receipt coverage as a gap, not inferred pickups', () => {
  const cursor=new PickupSoundCues();cursor.observe(frame(1),'own')
  expect(cursor.observe(frame(2,counts({health:-1})),'own')).toEqual([])
  expect(cursor.observe(frame(3,counts({health:3})),'own')).toEqual([])
  expect(cursor.observe(frame(4,counts({health:4})),'own')).toEqual(['pickup-heal'])
  const changed=frame(1,counts(),{match_id:'two',pickup_totals:undefined})
  expect(cursor.observe(changed,'own')).toEqual([])
  expect(cursor.observe(frame(2,counts({gold:9}),{match_id:'two'}),'own')).toEqual([])
})
it('accepts legacy personal gain totals, but rebases when explicit consumed counters arrive', () => {
  const cursor=new PickupSoundCues()
  cursor.observe(frame(1,counts(),{pickup_totals:totals()}),'own')
  expect(cursor.observe(frame(2,counts(),{pickup_totals:totals(undefined,{power_cells:1,healed_health:5})}),'own')).toEqual(['pickup-upgrade','pickup-heal'])
  expect(cursor.observe(frame(3,counts({gold:10})),'own')).toEqual([])
  expect(cursor.observe(frame(4,counts({gold:11})),'own')).toEqual(['pickup-gold'])
})

it('confirms new gold after sequence skips and legacy snapshots without replaying recovery', () => {
  const cursor = new PickupSoundCues()
  const legacy = (sequence: number, gold: number, at_us = sequence * 100) =>
    frame(sequence, counts(), { pickup_totals: totals(undefined, { gold }), at_us })
  expect(cursor.observe(legacy(1, 0), 'own')).toEqual([])
  expect(cursor.observe(legacy(5, 1), 'own')).toEqual(['pickup-gold'])
  expect(cursor.observe(legacy(6, 2, 50), 'own')).toEqual([])
  expect(cursor.observe(legacy(9, 3), 'own', true)).toEqual([])
  expect(cursor.observe(frame(10, counts({ gold: 3 })), 'own')).toEqual([])
  expect(cursor.observe(frame(13, counts({ gold: 4 })), 'own')).toEqual(['pickup-gold'])
})
