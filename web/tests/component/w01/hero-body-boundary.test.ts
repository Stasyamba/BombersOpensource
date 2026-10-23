import { describe, expect, it } from 'vitest'
import { advance, type Direction, type LocalGrid, type MovementState } from '../../../src/game/movement/model'

describe('hero body boundaries match the authoritative arena', () => {
  const grid: LocalGrid = { origin: { col: 0n, row: 0n }, widthCells: 3n, heightCells: 3n, passable: Array<boolean>(9).fill(true) }

  it.each([
    ['left', 0n, 0n], ['up', 0n, 0n],
    ['right', 80_000n, 80_000n], ['down', 80_000n, 80_000n],
  ] as const)('keeps the complete hero inside the %s edge', (direction: Direction, x, y) => {
    let state: MovementState = { position: { x, y }, carry: 0n, held: [direction], escapeCells: [] }
    for (let tick = 0; tick < 40; tick++) {
      state = advance({ state, grid, speedUnitsPerSecond: 100_000n, elapsedUS: 25_000n, blockers: [], hazards: [] }).state
      expect(state.position).toEqual({ x, y })
    }
  })

  it('stops in the last free cell centre before a wall', () => {
    const result = advance({
      state: { position: { x: 0n, y: 0n }, carry: 0n, held: ['right'], escapeCells: [] },
      grid: { origin: { col: 0n, row: 0n }, widthCells: 3n, heightCells: 1n, passable: [true, true, false] },
      speedUnitsPerSecond: 100_000n, elapsedUS: 1_000_000n, blockers: [], hazards: [],
    })
    expect(result.state.position).toEqual({ x: 40_000n, y: 0n })
    expect(result.segments).toEqual([{ fromUS: 0n, toUS: 400_000n, from: { x: 0n, y: 0n }, to: { x: 40_000n, y: 0n }, direction: 'right' }])
  })
})
