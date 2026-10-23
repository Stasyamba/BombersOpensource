import { describe, expect, it } from 'vitest'
import { PickupTimeline, spiralLabel, speedRank, type PickupTotals } from '../../../src/ui/original/battleHud'
const zero:PickupTotals={capacity:0,power_cells:0,speed_milli_cells_per_second:0,healed_health:0,gold:0}
const frame=(sequence:number,totals:PickupTotals={...zero},phase='playing',match='one')=>({match_id:match,sequence,phase,pickup_totals:totals})

describe('authoritative battle HUD',()=>{
  it('uses world time at the exact spiral boundary, not time passing in the browser',()=>{
    const spiral={starts_at_us:90_000_000,active:false}
    expect(spiralLabel(0,spiral,'countdown')).toBe('1:30')
    expect(spiralLabel(89_999_999,spiral,'playing')).toBe('0:01')
    expect(spiralLabel(89_999_999,spiral,'playing')).toBe('0:01')
    expect(spiralLabel(90_000_000,{...spiral,active:true},'playing')).toBe('Идёт')
    expect(spiralLabel(90_000_000,spiral,'result')).toBe('—')
    expect(spiralLabel(50_000,undefined,'playing')).toBe('—')
  })
  it('keeps the original speed rank while using the actual network units',()=>{
    expect(speedRank(2500)).toBe(1);expect(speedRank(2625)).toBe(2);expect(speedRank()).toBe('—')
  })
  it('coalesces gains across skipped snapshots and rejects repeats, stale previews and regressions',()=>{
    const timeline=new PickupTimeline()
    expect(timeline.observe(frame(0,zero,'countdown'))).toBeUndefined()
    const totals={capacity:2,power_cells:1,speed_milli_cells_per_second:125,healed_health:3,gold:7}
    expect(timeline.observe(frame(7,totals))).toBe('Подобрано: Вместимость +2 · Мощность +1 · Скорость +5 пикс/с · Здоровье +3 · Золото +7')
    expect(timeline.observe(frame(7,totals))).toBeUndefined()
    expect(timeline.observe(frame(0,zero,'countdown'))).toBeUndefined()
    expect(timeline.observe(frame(8,zero))).toBeUndefined()
    expect(timeline.observe(frame(9,totals))).toBeUndefined()
    expect(timeline.observe(frame(11,{...totals,gold:8}))).toBe('Подобрано: Золото +1')
  })
  it('does not replay old gains on a fresh attach but preserves the cursor across reconnect',()=>{
    const timeline=new PickupTimeline()
    expect(timeline.observe(frame(50,{...zero,gold:9}))).toBeUndefined()
    expect(timeline.observe(frame(70,{...zero,gold:11}))).toBe('Подобрано: Золото +2')
    expect(timeline.observe(frame(71,{...zero,gold:11}))).toBeUndefined()
    expect(timeline.observe(frame(0,zero,'countdown','two'))).toBeUndefined()
    expect(timeline.observe(frame(1,{...zero,capacity:1},'playing','two'))).toBe('Подобрано: Вместимость +1')
  })
  it('does not manufacture zero or lose a valid baseline when optional metadata is missing or invalid',()=>{
    const timeline=new PickupTimeline();timeline.observe(frame(0,zero,'countdown'))
    expect(timeline.observe({...frame(2),pickup_totals:undefined})).toBeUndefined()
    expect(timeline.observe(frame(3,{...zero,gold:NaN}))).toBeUndefined()
    expect(timeline.observe(frame(4,{...zero,gold:2}))).toBe('Подобрано: Золото +2')
  })
})
