import { readFile } from 'node:fs/promises'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, expectTypeOf, it } from 'vitest'

import {
  MovementModelError,
  advance,
  applyInput,
  type AdvanceRequest,
  type AdvanceResult,
  type MovementState,
} from '../../../src/game/movement/model'
import { loadFixture } from '../../../src/testsupport/fixtures/harness'
import {
  cardinalContactCases,
  cardinalCornerCases,
  cardinalWallStopCases,
  blockedCornerCases,
  cell,
  fartherCornerCase,
  grid,
  heldPriorityAdvanceCases,
  inputActions,
  largeArithmeticCase,
  midAssistBlockerCase,
  movementContract,
  openHorizontal,
  state,
  tieCornerCases,
} from '../../../../tests/fixtures/W01/movement-model-contract'

describe('W01 client movement model public contract', () => {
  it('W01-K01 fixes the pure bigint input, state, result, and error boundary', () => {
    expect(movementContract).toMatchObject({
      version: 'w01-movement-model/v1',
      units: { coordinateUnitsPerCell: 40_000n, time: 'microseconds', carryDenominator: 1_000_000n },
    })
    expectTypeOf<MovementState>().toMatchTypeOf<{ carry: bigint; held: readonly ('up' | 'down' | 'left' | 'right')[] }>()
    expectTypeOf<AdvanceRequest>().toMatchTypeOf<{ elapsedUS: bigint; speedUnitsPerSecond: bigint; blockers: readonly unknown[]; hazards: readonly unknown[] }>()
    expectTypeOf<AdvanceResult>().toMatchTypeOf<{ state: MovementState; segments: readonly unknown[]; contacts: readonly unknown[] }>()
  })

  it.each(inputActions)('$id', ({ initial, action, expected }) => {
    const frozen = freezeState(initial)
    expect(applyInput(frozen, action)).toEqual(expected)
    expect(frozen).toEqual(initial)
  })

  it.each([...cardinalContactCases, ...cardinalCornerCases, ...tieCornerCases, ...blockedCornerCases, ...cardinalWallStopCases, fartherCornerCase, midAssistBlockerCase, ...heldPriorityAdvanceCases])('$id', ({ request, expected }) => {
    const frozen = freezeRequest(request)
    expect(advance(frozen)).toEqual(expected)
    expect(frozen).toEqual(request)
  })

  it('W01-K02 preserves logical motion and carry over arbitrary rendering partitions', () => {
    const initial = state({ held: ['right'], carry: 500_000n })
    const whole = advance({ state: initial, grid: openHorizontal(0n, 2n), speedUnitsPerSecond: 66_667n, elapsedUS: 50_000n, blockers: [], hazards: [] })
    const first = advance({ state: initial, grid: openHorizontal(0n, 2n), speedUnitsPerSecond: 66_667n, elapsedUS: 7_000n, blockers: [], hazards: [] })
    const second = advance({ state: first.state, grid: openHorizontal(0n, 2n), speedUnitsPerSecond: 66_667n, elapsedUS: 18_000n, blockers: [], hazards: [] })
    const third = advance({ state: second.state, grid: openHorizontal(0n, 2n), speedUnitsPerSecond: 66_667n, elapsedUS: 25_000n, blockers: [], hazards: [] })

    expect(whole).toEqual({ state: state({ position: { x: 3_333n, y: 0n }, carry: 850_000n, held: ['right'] }), segments: [{ fromUS: 0n, toUS: 50_000n, from: { x: 0n, y: 0n }, to: { x: 3_333n, y: 0n }, direction: 'right' }], contacts: [] })
    expect(first.state).toEqual(state({ position: { x: 467n, y: 0n }, carry: 169_000n, held: ['right'] }))
    expect(second.state).toEqual(state({ position: { x: 1_667n, y: 0n }, carry: 175_000n, held: ['right'] }))
    expect(third).toEqual({ state: whole.state, segments: [{ fromUS: 0n, toUS: 25_000n, from: { x: 1_667n, y: 0n }, to: { x: 3_333n, y: 0n }, direction: 'right' }], contacts: [] })
  })

  it(largeArithmeticCase.id, () => {
    expect(advance(largeArithmeticCase.request)).toEqual(largeArithmeticCase.expected)
  })

  it('W01-K02 discards blocked time identically in one call and split calls', () => {
    const initial = state({ position: { x: 19_999n, y: 0n }, carry: 500_000n, held: ['right'] })
    const sameCall = advance({ state: initial, grid: grid(cell(0n, 0n), 2n, 1n, [true, true]), speedUnitsPerSecond: 66_667n, elapsedUS: 50_000n, blockers: [{ atUS: 0n, cell: cell(1n, 0n), blocked: true }, { atUS: 25_000n, cell: cell(1n, 0n), blocked: false }], hazards: [] })
    const blocked = advance({ state: initial, grid: grid(cell(0n, 0n), 2n, 1n, [true, true]), speedUnitsPerSecond: 66_667n, elapsedUS: 25_000n, blockers: [{ atUS: 0n, cell: cell(1n, 0n), blocked: true }], hazards: [] })
    const split = advance({ state: blocked.state, grid: grid(cell(0n, 0n), 2n, 1n, [true, true]), speedUnitsPerSecond: 66_667n, elapsedUS: 25_000n, blockers: [], hazards: [] })
    const expected = state({ position: { x: 21_666n, y: 0n }, carry: 175_000n, held: ['right'] })

    expect(blocked).toEqual({ state: initial, segments: [], contacts: [] })
    expect(sameCall.state).toEqual(expected)
    expect(split.state).toEqual(expected)
  })

  it('W01-K03 carries the F03 exact point-contact fixture without rounding its input or timestamp', async () => {
    const raw = await readFile(resolve(dirname(fileURLToPath(import.meta.url)), '../../../../tests/fixtures/F03/v1/valid-linear-contact.json'), 'utf8')
    const fixture = loadFixture(raw)
    const expected = fixture.expected
    const defect = fixture.control_defect!
    const result = advance({
      state: state({ held: ['right'], position: { x: BigInt(fixture.content.movement.start.x), y: BigInt(fixture.content.movement.start.y) } }),
      grid: grid(cell(0n, 0n), 4n, 1n, [true, true, true, true]),
      speedUnitsPerSecond: BigInt(fixture.content.movement.speed_units_per_second),
      elapsedUS: BigInt(fixture.content.movement.duration_us),
      blockers: [],
      hazards: fixture.content.hazards.map((hazard) => ({ id: hazard.id, contactPoint: { x: BigInt(hazard.position.x), y: BigInt(hazard.position.y) } })),
    })

    expect(fixture.seed).toBe('18446744073709551615')
    expect(fixture.content.movement).toEqual({ start: { x: 0, y: 0 }, speed_units_per_second: 66_667, duration_us: 1_000_000 })
    expect(expected.path).toEqual([
      { at_us: 0, position: { x: 0, y: 0 } },
      { at_us: 1_000_000, position: { x: 66_667, y: 0 } },
    ])
    expect(expected.contacts).toEqual([{ id: 'hazard-mid-cell', first_contact_us: 375_014, position: { x: 25_001, y: 0 } }])
    expect(expected.contacts[0]?.first_contact_us).toBe(375_014)
    expect(defect.contacts[0]?.first_contact_us).toBe(375_013)
    expect(result).toEqual({
      state: state({ position: { x: 66_667n, y: 0n }, held: ['right'] }),
      segments: [{ fromUS: 0n, toUS: 1_000_000n, from: { x: 0n, y: 0n }, to: { x: 66_667n, y: 0n }, direction: 'right' }],
      contacts: [{ id: 'hazard-mid-cell', atUS: 375_014n, position: { x: 25_001n, y: 0n } }],
    })
  })

  it('W01-K03 lets a hero leave its own bomb, expires that permission, and blocks re-entry', () => {
    const escaping = state({ held: ['right'], escapeCells: [cell(0n, 0n)] })
    const leftBomb = advance({ state: escaping, grid: openHorizontal(-1n, 5n), speedUnitsPerSecond: 100_000n, elapsedUS: 400_000n, blockers: [{ atUS: 0n, cell: cell(0n, 0n), blocked: true }], hazards: [] })
    const turningBack = applyInput(applyInput(leftBomb.state, { direction: 'right', pressed: false }), { direction: 'left', pressed: true })
    const blockedReturn = advance({ state: turningBack, grid: openHorizontal(-1n, 5n), speedUnitsPerSecond: 100_000n, elapsedUS: 300_000n, blockers: [{ atUS: 0n, cell: cell(0n, 0n), blocked: true }], hazards: [] })

    expect(leftBomb).toEqual({ state: state({ position: { x: 40_000n, y: 0n }, held: ['right'] }), segments: [{ fromUS: 0n, toUS: 400_000n, from: { x: 0n, y: 0n }, to: { x: 40_000n, y: 0n }, direction: 'right' }], contacts: [] })
    expect(blockedReturn).toEqual({ state: state({ position: { x: 40_000n, y: 0n }, held: ['left'] }), segments: [], contacts: [] })
  })

  it.each([
    ['invalid direction', () => applyInput(state(), { direction: 'diagonal' as never, pressed: true }), 'invalid_input'],
    ['zero speed', () => advance({ state: state(), grid: openHorizontal(0n, 2n), speedUnitsPerSecond: 0n, elapsedUS: 1n, blockers: [], hazards: [] }), 'invalid_advance'],
    ['unordered blockers', () => advance({ state: state(), grid: openHorizontal(0n, 2n), speedUnitsPerSecond: 100_000n, elapsedUS: 100_000n, blockers: [{ atUS: 20_000n, cell: cell(1n, 0n), blocked: true }, { atUS: 10_000n, cell: cell(1n, 0n), blocked: false }], hazards: [] }), 'invalid_advance'],
  ] as const)('W01-K03 rejects %s at the public boundary', (_name, call, code) => {
    try {
      call()
      throw new Error('accepted invalid movement input')
    } catch (error) {
      expect(error).toBeInstanceOf(MovementModelError)
      expect((error as MovementModelError).code).toBe(code)
    }
  })
})

function freezeState(value: MovementState): MovementState {
  Object.freeze(value.position)
  Object.freeze(value.held)
  Object.freeze(value.escapeCells)
  return Object.freeze(value)
}

function freezeRequest(value: AdvanceRequest): AdvanceRequest {
  freezeState(value.state)
  Object.freeze(value.grid.origin)
  Object.freeze(value.grid.passable)
  Object.freeze(value.blockers)
  Object.freeze(value.hazards)
  return Object.freeze(value)
}
