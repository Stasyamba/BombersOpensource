import { advance, applyInput, type LocalGrid, type MovementState } from '../../../src/game/movement/model'
import type { ExperimentInput, InputReactionObservation, WireLocalInput, WireMovementState } from './protocol'

export type ReactionProjection = { state?: WireMovementState; error?: string }

/** Replays one captured local reaction through the accepted W01 movement boundary. */
export function projectInputReaction(reaction: InputReactionObservation, input: ExperimentInput): ReactionProjection {
  try {
    if (!canonical(reaction.from_at_us) || !canonical(reaction.target_at_us)) return { error: 'time' }
    let now = BigInt(reaction.from_at_us)
    const target = BigInt(reaction.target_at_us)
    if (now < 0n || target < now) return { error: 'time' }
    let state = movementState(reaction.before)
    const grid = localGrid(input)
    const speed = BigInt(input.movement.speed_units_per_second)
    let priorCursor = -1n
    for (const action of reaction.actions) {
      if (!validAction(action)) return { error: 'action' }
      const atUS = BigInt(action.at_us)
      const cursor = BigInt(action.cursor)
      if (atUS < now || atUS > target || cursor <= priorCursor) return { error: 'action' }
      state = move(state, grid, speed, atUS - now)
      state = applyInput(state, { direction: action.direction, pressed: action.pressed })
      now = atUS
      priorCursor = cursor
    }
    state = move(state, grid, speed, target - now)
    return { state: wireState(state) }
  } catch {
    return { error: 'state' }
  }
}

function move(state: MovementState, grid: LocalGrid, speedUnitsPerSecond: bigint, elapsedUS: bigint): MovementState {
  return advance({ state, grid, speedUnitsPerSecond, elapsedUS, blockers: [], hazards: [] }).state
}

function movementState(value: WireMovementState): MovementState {
  if (!canonical(value.position.x) || !canonical(value.position.y) || !canonical(value.carry)
      || value.escape_cells.some(({ col, row }) => !canonical(col) || !canonical(row))) throw new Error('state')
  return {
    position: { x: BigInt(value.position.x), y: BigInt(value.position.y) },
    carry: BigInt(value.carry),
    held: [...value.held],
    escapeCells: value.escape_cells.map(({ col, row }) => ({ col: BigInt(col), row: BigInt(row) })),
  }
}

function wireState(value: MovementState): WireMovementState {
  return {
    position: { x: value.position.x.toString(), y: value.position.y.toString() },
    carry: value.carry.toString(),
    held: [...value.held],
    escape_cells: value.escapeCells.map(({ col, row }) => ({ col: col.toString(), row: row.toString() })),
  }
}

function localGrid(input: ExperimentInput): LocalGrid {
  return {
    origin: { col: BigInt(input.map.origin_col), row: BigInt(input.map.origin_row) },
    widthCells: BigInt(input.map.width_cells),
    heightCells: BigInt(input.map.height_cells),
    passable: [...input.map.passable],
  }
}

function validAction(value: WireLocalInput): boolean {
  return canonical(value.cursor) && canonical(value.at_us)
    && ['up', 'down', 'left', 'right'].includes(value.direction) && typeof value.pressed === 'boolean'
}

function canonical(value: string): boolean {
  return value === '0' || /^-?[1-9][0-9]*$/.test(value)
}
