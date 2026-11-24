import { describe, expect, it } from 'vitest'
import { explosionCues } from '../../../src/ui/original/explosionCues'
import type { Bomb } from '../../../src/network/playableTransport'
const bomb = (kind = 'ordinary', x = 1, owner = 'a'): Bomb => ({ kind, x, y: 2, owner })
const frame = (bombs: Bomb[] = [], extra = {}) => ({ bombs, phase: 'playing', sequence: 2, at_us: 100, match_id: 'one', server_epoch_id: 'epoch', ...extra })
describe('observed explosion cues', () => {
  it('classifies/coalesces disappearances independently of count and fire cells', () => {
    const before = frame([bomb(), bomb('ordinary', 2), bomb('dynamite', 3)], { sequence: 1 })
    expect(explosionCues(before, frame([bomb('ordinary', 4), bomb('ordinary', 5), bomb('ordinary', 6)]))).toEqual(['ordinary', 'dynamite'])
    expect(explosionCues(before, frame([]))).toEqual(['ordinary', 'dynamite'])
    expect(explosionCues(frame([bomb()], { sequence: 1 }), frame([bomb('ordinary', 1, 'other'), bomb('ordinary', 7)]))).toEqual(['ordinary'])
  })
  it('ignores reorder/additions/unknown sources and unchanged bombs on owner leave or spiral', () => {
    const bombs = [bomb(), bomb('dynamite', 3), bomb('mine', 7)]
    expect(explosionCues(frame(bombs, { sequence: 1 }), frame([...bombs].reverse()))).toEqual([])
    expect(explosionCues(frame(bombs, { sequence: 1 }), frame([...bombs, bomb('ordinary', 4)]))).toEqual([])
    expect(explosionCues(frame([bomb('mine')], { sequence: 1 }), frame([]))).toEqual([])
    expect(explosionCues(frame([bomb()], { sequence: 1 }), frame([bomb()], { fires: Array(40).fill({ x: 1, y: 1 }) }))).toEqual([])
  })
  it('suppresses initial/recovery/history/epoch/new match and nonplaying baseline', () => {
    const before = frame([bomb()], { sequence: 1 })
    expect(explosionCues(null, frame())).toEqual([])
    expect(explosionCues(before, frame(), true)).toEqual([])
    for (const extra of [{ sequence: 1 }, { sequence: 0 }, { at_us: 99 }, { match_id: 'two' }, { server_epoch_id: 'other' }, { phase: 'rooms' }]) expect(explosionCues(before, frame([], extra))).toEqual([])
    expect(explosionCues({ ...before, phase: 'result' }, frame())).toEqual([])
  })
  it('preserves final result explosion but never makes a room cleanup cue', () => {
    const before = frame([bomb('dynamite')], { sequence: 1 })
    expect(explosionCues(before, frame([], { phase: 'result' }))).toEqual(['dynamite'])
    expect(explosionCues(before, frame([], { phase: 'rooms' }))).toEqual([])
  })
  it('documents skipped-event and same-key replacement limitations', () => {
    expect(explosionCues(frame([bomb()], { sequence: 1 }), frame([bomb()], { sequence: 20 }))).toEqual([])
    expect(explosionCues(frame([], { sequence: 1 }), frame([], { sequence: 20 }))).toEqual([])
    expect(explosionCues(frame([bomb()], { sequence: 1 }), frame([], { sequence: 20 }))).toEqual(['ordinary'])
  })
})
