import { describe, expect, it } from 'vitest'
import { ServerClock } from '../../../src/telemetry/playable/clock'

describe('server clock confidence', () => {
  it('retains the entire round-trip uncertainty for snapshot age', () => {
    const clock = new ServerClock()
    clock.update({ epoch: 'one', sentMS: 100, receivedMS: 200, serverMS: 1000 })
    expect(clock.age('one', 1000, 300, 100)).toMatchObject({ estimateMS: 250 })
    expect(clock.age('one', 1000, 300, 100)!.lowerMS).toBeLessThan(200)
    expect(clock.age('one', 1000, 300, 100)!.upperMS).toBeGreaterThan(300)
  })
  it('rejects a different epoch, stale samples and impossible future anchors', () => {
    const clock = new ServerClock()
    clock.update({ epoch: 'one', sentMS: 0, receivedMS: 20, serverMS: 100 })
    expect(clock.age('two', 100, 100)).toBeUndefined()
    expect(clock.age('one', 100, 70_000)).toBeUndefined()
    expect(clock.age('one', 5000, 100)).toBeUndefined()
  })
})
