/** Independent W01 expected data; it is not produced by either implementation. */
import type {
  AdvanceRequest,
  AdvanceResult,
  Cell,
  Direction,
  InputAction,
  LocalGrid,
  MovementState,
  Point,
  Segment,
} from '../../../web/src/game/movement/model'

export const movementContract = {
  version: 'w01-movement-model/v1',
  units: { coordinateUnitsPerCell: 40_000n, time: 'microseconds', carryDenominator: 1_000_000n },
  sources: [
    'specs/03-world-and-movement.md MOVE-01..05',
    'specs/11-smooth-movement-and-corners.md TURN-01..08, SLIDE-04..07, FOOT-01..04, HOLD-01..03, ROUTE-01..04',
    'tests/fixtures/G01/geometry-contract.json',
    'tests/fixtures/G02/movement-contract.json',
  ],
} as const

export const point = (x: bigint, y: bigint): Point => ({ x, y })
export const cell = (col: bigint, row: bigint): Cell => ({ col, row })
export const state = (overrides: Partial<MovementState> = {}): MovementState => ({
  position: point(0n, 0n), carry: 0n, held: [], escapeCells: [], ...overrides,
})
export const segment = (fromUS: bigint, toUS: bigint, from: Point, to: Point, direction: Direction): Segment => ({ fromUS, toUS, from, to, direction })

export function grid(origin: Cell, widthCells: bigint, heightCells: bigint, passable: readonly boolean[]): LocalGrid {
  return { origin, widthCells, heightCells, passable }
}

export const openHorizontal = (originCol = -1n, widthCells = 5n): LocalGrid => grid(cell(originCol, 0n), widthCells, 1n, Array(Number(widthCells)).fill(true))
export const openVertical = (originRow = -1n, heightCells = 5n): LocalGrid => grid(cell(0n, originRow), 1n, heightCells, Array(Number(heightCells)).fill(true))

type ResultCase = { id: string; request: AdvanceRequest; expected: AdvanceResult }

export const cardinalContactCases: readonly ResultCase[] = [
  {
    id: 'W01-K01 right quarter-cell contact is inclusive at 10000',
    request: { state: state({ held: ['right'], position: point(9_000n, 0n) }), grid: openHorizontal(0n, 2n), speedUnitsPerSecond: 66_667n, elapsedUS: 25_000n, blockers: [], hazards: [{ id: 'right-fire', fireCell: cell(1n, 0n) }] },
    expected: { state: state({ held: ['right'], position: point(10_666n, 0n), carry: 675_000n }), segments: [segment(0n, 25_000n, point(9_000n, 0n), point(10_666n, 0n), 'right')], contacts: [{ id: 'right-fire', cell: cell(1n, 0n), atUS: 15_000n, position: point(10_000n, 0n) }] },
  },
  {
    id: 'W01-K01 left quarter-cell contact is inclusive at -10000',
    request: { state: state({ held: ['left'], position: point(-9_000n, 0n) }), grid: openHorizontal(-1n, 2n), speedUnitsPerSecond: 66_667n, elapsedUS: 25_000n, blockers: [], hazards: [{ id: 'left-fire', fireCell: cell(-1n, 0n) }] },
    expected: { state: state({ held: ['left'], position: point(-10_666n, 0n), carry: 675_000n }), segments: [segment(0n, 25_000n, point(-9_000n, 0n), point(-10_666n, 0n), 'left')], contacts: [{ id: 'left-fire', cell: cell(-1n, 0n), atUS: 15_000n, position: point(-10_000n, 0n) }] },
  },
  {
    id: 'W01-K01 up quarter-cell contact is inclusive at -10000',
    request: { state: state({ held: ['up'], position: point(0n, -9_000n) }), grid: openVertical(-1n, 2n), speedUnitsPerSecond: 66_667n, elapsedUS: 25_000n, blockers: [], hazards: [{ id: 'up-fire', fireCell: cell(0n, -1n) }] },
    expected: { state: state({ held: ['up'], position: point(0n, -10_666n), carry: 675_000n }), segments: [segment(0n, 25_000n, point(0n, -9_000n), point(0n, -10_666n), 'up')], contacts: [{ id: 'up-fire', cell: cell(0n, -1n), atUS: 15_000n, position: point(0n, -10_000n) }] },
  },
  {
    id: 'W01-K01 down quarter-cell contact is inclusive at 10000',
    request: { state: state({ held: ['down'], position: point(0n, 9_000n) }), grid: openVertical(0n, 2n), speedUnitsPerSecond: 66_667n, elapsedUS: 25_000n, blockers: [], hazards: [{ id: 'down-fire', fireCell: cell(0n, 1n) }] },
    expected: { state: state({ held: ['down'], position: point(0n, 10_666n), carry: 675_000n }), segments: [segment(0n, 25_000n, point(0n, 9_000n), point(0n, 10_666n), 'down')], contacts: [{ id: 'down-fire', cell: cell(0n, 1n), atUS: 15_000n, position: point(0n, 10_000n) }] },
  },
  {
    id: 'W01-K03 incoming carry changes quarter-cell contact to 8 microseconds',
    request: { state: state({ held: ['right'], position: point(9_999n, 0n), carry: 500_000n }), grid: openHorizontal(0n, 2n), speedUnitsPerSecond: 66_667n, elapsedUS: 25_000n, blockers: [], hazards: [{ id: 'carry-fire', fireCell: cell(1n, 0n) }] },
    expected: { state: state({ held: ['right'], position: point(11_666n, 0n), carry: 175_000n }), segments: [segment(0n, 25_000n, point(9_999n, 0n), point(11_666n, 0n), 'right')], contacts: [{ id: 'carry-fire', cell: cell(1n, 0n), atUS: 8n, position: point(10_000n, 0n) }] },
  },
]

export const cardinalCornerCases: readonly ResultCase[] = [
  ...([
    ['up', point(8_000n, 0n), point(0n, -12_000n), 'left', point(0n, 0n), 'up'],
    ['down', point(8_000n, 0n), point(0n, 12_000n), 'left', point(0n, 0n), 'down'],
    ['left', point(0n, 8_000n), point(-12_000n, 0n), 'up', point(0n, 0n), 'left'],
    ['right', point(0n, 8_000n), point(12_000n, 0n), 'up', point(0n, 0n), 'right'],
  ] as const).map(([direction, start, finish, assist, centre, intended]) => ({
    id: `W01-K01 early ${direction} turn spends ordinary distance to the nearer axis`,
    request: { state: state({ position: start, held: [direction] }), grid: turnGridFor(direction), speedUnitsPerSecond: 100_000n, elapsedUS: 200_000n, blockers: [], hazards: [] },
    expected: { state: state({ position: finish, held: [direction] }), segments: [segment(0n, 80_000n, start, centre, assist), segment(80_000n, 200_000n, centre, finish, intended)], contacts: [] },
  })),
  ...([
    ['up', point(32_000n, 0n), point(40_000n, -12_000n), 'right', point(40_000n, 0n), 'up'],
    ['down', point(32_000n, 0n), point(40_000n, 12_000n), 'right', point(40_000n, 0n), 'down'],
    ['left', point(0n, 32_000n), point(-12_000n, 40_000n), 'down', point(0n, 40_000n), 'left'],
    ['right', point(0n, 32_000n), point(12_000n, 40_000n), 'down', point(0n, 40_000n), 'right'],
  ] as const).map(([direction, start, finish, assist, centre, intended]) => ({
    id: `W01-K01 late ${direction} turn returns to the nearer reachable axis`,
    request: { state: state({ position: start, held: [direction] }), grid: turnGridFor(direction), speedUnitsPerSecond: 100_000n, elapsedUS: 200_000n, blockers: [], hazards: [] },
    expected: { state: state({ position: finish, held: [direction] }), segments: [segment(0n, 80_000n, start, centre, assist), segment(80_000n, 200_000n, centre, finish, intended)], contacts: [] },
  })),
]

export const tieCornerCases: readonly ResultCase[] = [
  {
    id: 'W01-K01 equal vertical choice is right for up',
    request: { state: state({ position: point(20_000n, 0n), held: ['up'] }), grid: turnGridFor('up'), speedUnitsPerSecond: 100_000n, elapsedUS: 400_000n, blockers: [], hazards: [] },
    expected: { state: state({ position: point(40_000n, -20_000n), held: ['up'] }), segments: [segment(0n, 200_000n, point(20_000n, 0n), point(40_000n, 0n), 'right'), segment(200_000n, 400_000n, point(40_000n, 0n), point(40_000n, -20_000n), 'up')], contacts: [] },
  },
  {
    id: 'W01-K01 equal horizontal choice is lower for right',
    request: { state: state({ position: point(0n, 20_000n), held: ['right'] }), grid: turnGridFor('right'), speedUnitsPerSecond: 100_000n, elapsedUS: 400_000n, blockers: [], hazards: [] },
    expected: { state: state({ position: point(20_000n, 40_000n), held: ['right'] }), segments: [segment(0n, 200_000n, point(0n, 20_000n), point(0n, 40_000n), 'down'), segment(200_000n, 400_000n, point(0n, 40_000n), point(20_000n, 40_000n), 'right')], contacts: [] },
  },
  {
    id: 'W01-K01 equal vertical choice is right for down',
    request: { state: state({ position: point(20_000n, 0n), held: ['down'] }), grid: turnGridFor('down'), speedUnitsPerSecond: 100_000n, elapsedUS: 400_000n, blockers: [], hazards: [] },
    expected: { state: state({ position: point(40_000n, 20_000n), held: ['down'] }), segments: [segment(0n, 200_000n, point(20_000n, 0n), point(40_000n, 0n), 'right'), segment(200_000n, 400_000n, point(40_000n, 0n), point(40_000n, 20_000n), 'down')], contacts: [] },
  },
  {
    id: 'W01-K01 equal horizontal choice is lower for left',
    request: { state: state({ position: point(0n, 20_000n), held: ['left'] }), grid: turnGridFor('left'), speedUnitsPerSecond: 100_000n, elapsedUS: 400_000n, blockers: [], hazards: [] },
    expected: { state: state({ position: point(-20_000n, 40_000n), held: ['left'] }), segments: [segment(0n, 200_000n, point(0n, 20_000n), point(0n, 40_000n), 'down'), segment(200_000n, 400_000n, point(0n, 40_000n), point(-20_000n, 40_000n), 'left')], contacts: [] },
  },
]

export const blockedCornerCases: readonly ResultCase[] = (['up', 'down', 'left', 'right'] as const).map((direction) => {
  const vertical = direction === 'up' || direction === 'down'
  const start = vertical ? point(8_000n, 0n) : point(0n, 8_000n)
  const blocker = vertical ? cell(1n, 0n) : cell(0n, 1n)
  return {
    id: `W01-K01 blocked ${direction} corner stops instead of cutting diagonally`,
    request: { state: state({ position: start, held: [direction] }), grid: blockedTurnGridFor(direction), speedUnitsPerSecond: 100_000n, elapsedUS: 400_000n, blockers: [{ atUS: 0n, cell: blocker, blocked: true }], hazards: [] },
    expected: { state: state({ position: start, held: [direction] }), segments: [], contacts: [] },
  }
})

export const fartherCornerCase: ResultCase = {
  id: 'W01-K01 TURN-03 reaches the farther open upper exit at ordinary cost',
  request: { state: state({ position: point(8_000n, 0n), held: ['up'] }), grid: grid(cell(0n, -1n), 2n, 3n, [false, true, true, true, true, true]), speedUnitsPerSecond: 100_000n, elapsedUS: 400_000n, blockers: [], hazards: [] },
  expected: { state: state({ position: point(40_000n, -8_000n), held: ['up'] }), segments: [segment(0n, 320_000n, point(8_000n, 0n), point(40_000n, 0n), 'right'), segment(320_000n, 400_000n, point(40_000n, 0n), point(40_000n, -8_000n), 'up')], contacts: [] },
}

export const midAssistBlockerCase: ResultCase = {
  id: 'W01-K03 blocker inserted during unfinished assist stops at its exact reached time',
  request: { state: state({ position: point(8_000n, 0n), held: ['up'] }), grid: grid(cell(0n, -1n), 2n, 3n, [false, true, true, true, true, true]), speedUnitsPerSecond: 100_000n, elapsedUS: 400_000n, blockers: [{ atUS: 100_000n, cell: cell(1n, 0n), blocked: true }], hazards: [] },
  expected: { state: state({ position: point(18_000n, 0n), held: ['up'] }), segments: [segment(0n, 100_000n, point(8_000n, 0n), point(18_000n, 0n), 'right')], contacts: [] },
}

export const heldPriorityAdvanceCases: readonly ResultCase[] = [
  {
    id: 'W01-K01 Advance follows the newest held direction',
    request: { state: state({ held: ['right', 'up'] }), grid: grid(cell(0n, -1n), 2n, 3n, [true, true, true, true, true, true]), speedUnitsPerSecond: 100_000n, elapsedUS: 100_000n, blockers: [], hazards: [] },
    expected: { state: state({ position: point(0n, -10_000n), held: ['right', 'up'] }), segments: [segment(0n, 100_000n, point(0n, 0n), point(0n, -10_000n), 'up')], contacts: [] },
  },
  {
    id: 'W01-K01 blocked newest held direction never falls back to the older hold',
    request: { state: state({ held: ['right', 'up'] }), grid: grid(cell(0n, -1n), 2n, 3n, [false, true, true, true, true, true]), speedUnitsPerSecond: 100_000n, elapsedUS: 100_000n, blockers: [], hazards: [] },
    expected: { state: state({ held: ['right', 'up'] }), segments: [], contacts: [] },
  },
]

export const cardinalWallStopCases: readonly ResultCase[] = [
  {
    id: 'W01-K01 right stop uses exact first reached microsecond',
    request: { state: state({ held: ['right'] }), grid: grid(cell(0n, 0n), 3n, 1n, [true, true, false]), speedUnitsPerSecond: 160_000n, elapsedUS: 1_000_000n, blockers: [], hazards: [] },
    expected: { state: state({ position: point(40_000n, 0n), carry: 0n, held: ['right'] }), segments: [segment(0n, 250_000n, point(0n, 0n), point(40_000n, 0n), 'right')], contacts: [] },
  },
  {
    id: 'W01-K01 left stop keeps the last free cell centre',
    request: { state: state({ held: ['left'] }), grid: grid(cell(-2n, 0n), 3n, 1n, [false, true, true]), speedUnitsPerSecond: 160_000n, elapsedUS: 1_000_000n, blockers: [], hazards: [] },
    expected: { state: state({ position: point(-40_000n, 0n), held: ['left'] }), segments: [segment(0n, 250_000n, point(0n, 0n), point(-40_000n, 0n), 'left')], contacts: [] },
  },
  {
    id: 'W01-K01 down stop uses exact first reached microsecond',
    request: { state: state({ held: ['down'] }), grid: grid(cell(0n, 0n), 1n, 3n, [true, true, false]), speedUnitsPerSecond: 160_000n, elapsedUS: 1_000_000n, blockers: [], hazards: [] },
    expected: { state: state({ position: point(0n, 40_000n), carry: 0n, held: ['down'] }), segments: [segment(0n, 250_000n, point(0n, 0n), point(0n, 40_000n), 'down')], contacts: [] },
  },
  {
    id: 'W01-K01 up stop keeps the last free cell centre',
    request: { state: state({ held: ['up'] }), grid: grid(cell(0n, -2n), 1n, 3n, [false, true, true]), speedUnitsPerSecond: 160_000n, elapsedUS: 1_000_000n, blockers: [], hazards: [] },
    expected: { state: state({ position: point(0n, -40_000n), held: ['up'] }), segments: [segment(0n, 250_000n, point(0n, 0n), point(0n, -40_000n), 'up')], contacts: [] },
  },
]

export const largeArithmeticCase: ResultCase = {
  id: 'W01-K02 safe inputs with an unsafe product retain exact carry at the stop time',
  request: { state: state({ held: ['right'] }), grid: grid(cell(0n, 0n), 3n, 1n, [true, true, false]), speedUnitsPerSecond: 9_007_199_254_740_991n, elapsedUS: 9_007_199_254_740_991n, blockers: [], hazards: [] },
  expected: { state: state({ position: point(40_000n, 0n), carry: 740_991n, held: ['right'] }), segments: [segment(0n, 1n, point(0n, 0n), point(40_000n, 0n), 'right')], contacts: [] },
}

export const inputActions: readonly { id: string; initial: MovementState; action: InputAction; expected: MovementState }[] = [
  { id: 'W01-K01 newest held direction has priority', initial: state({ held: ['right'] }), action: { direction: 'up', pressed: true }, expected: state({ held: ['right', 'up'] }) },
  { id: 'W01-K01 duplicate press preserves priority', initial: state({ held: ['right', 'up'] }), action: { direction: 'right', pressed: true }, expected: state({ held: ['right', 'up'] }) },
  { id: 'W01-K01 third distinct direction is ignored', initial: state({ held: ['right', 'up'] }), action: { direction: 'left', pressed: true }, expected: state({ held: ['right', 'up'] }) },
  { id: 'W01-K01 release of non-priority preserves priority', initial: state({ held: ['right', 'up'] }), action: { direction: 'right', pressed: false }, expected: state({ held: ['up'] }) },
]

function turnGridFor(direction: Direction): LocalGrid {
  return direction === 'up' || direction === 'down'
    ? grid(cell(0n, -1n), 2n, 3n, [true, true, true, true, true, true])
    : grid(cell(-1n, 0n), 3n, 2n, [true, true, true, true, true, true])
}

function blockedTurnGridFor(direction: Direction): LocalGrid {
  if (direction === 'up') return grid(cell(0n, -1n), 2n, 3n, [false, true, true, true, true, true])
  if (direction === 'down') return grid(cell(0n, -1n), 2n, 3n, [true, true, true, true, false, true])
  if (direction === 'left') return grid(cell(-1n, 0n), 3n, 2n, [false, true, true, true, true, true])
  return grid(cell(-1n, 0n), 3n, 2n, [true, false, true, true, true, true])
}
