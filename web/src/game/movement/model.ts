/** Pure, exact client-side movement prediction for one hero. */
export type Direction = 'up' | 'down' | 'left' | 'right'
export type Point = { x: bigint; y: bigint }
export type Cell = { col: bigint; row: bigint }
export type LocalGrid = { origin: Cell; widthCells: bigint; heightCells: bigint; passable: readonly boolean[] }
export type MovementState = { position: Point; carry: bigint; held: readonly Direction[]; escapeCells: readonly Cell[] }
export type InputAction = { direction: Direction; pressed: boolean }
export type BlockerChange = { atUS: bigint; cell: Cell; blocked: boolean }
export type Hazard = { id: string; fireCell: Cell } | { id: string; contactPoint: Point }
export type AdvanceRequest = { state: MovementState; grid: LocalGrid; speedUnitsPerSecond: bigint; elapsedUS: bigint; blockers: readonly BlockerChange[]; hazards: readonly Hazard[] }
export type Segment = { fromUS: bigint; toUS: bigint; from: Point; to: Point; direction: Direction }
export type Contact = { id: string; atUS: bigint; position: Point; cell?: Cell }
export type AdvanceResult = { state: MovementState; segments: readonly Segment[]; contacts: readonly Contact[] }
export type MovementErrorCode = 'invalid_input' | 'invalid_advance' | 'movement_unavailable'

export class MovementModelError extends Error {
  constructor(readonly code: MovementErrorCode, readonly field: string) {
    super(`movement ${code} at ${field}`)
    this.name = 'MovementModelError'
  }
}

const CELL = 40_000n
const HALF = 20_000n
const FIRE = 30_000n
const MICROS = 1_000_000n
const MAX_HELD = 2
type Trace = { position: Point; travelled: bigint; blocker: boolean; carry: bigint }
type Plan = { direction: Direction; target: Point }
type Candidate = { direction: Direction; target: Point; destination: Cell; distance: bigint; preferred: boolean }

export function applyInput(state: MovementState, action: InputAction): MovementState {
  if (!direction(action.direction) || !validHeld(state.held)) throw inputError('action')
  const held = [...state.held]
  const index = held.indexOf(action.direction)
  if (action.pressed) {
    if (index < 0 && held.length < MAX_HELD) held.push(action.direction)
  } else if (index >= 0) held.splice(index, 1)
  return cloneState({ ...state, held })
}

export function advance(request: AdvanceRequest): AdvanceResult {
  validateRequest(request)
  let state = cloneState(request.state)
  const grid = cloneGrid(request.grid)
  const segments: Segment[] = []
  const contacts: Contact[] = []
  let change = 0
  let plan: Plan | undefined
  for (let now = 0n; now < request.elapsedUS;) {
    while (change < request.blockers.length && request.blockers[change]!.atUS === now) setBlocked(grid, request.blockers[change++]!)
    const next = change < request.blockers.length ? request.blockers[change]!.atUS : request.elapsedUS
    const outcome = interval(state, grid, request.speedUnitsPerSecond, now, next - now, segments, contacts, request.hazards, plan)
    state = outcome.state
    plan = outcome.plan
    now = next
  }
  while (change < request.blockers.length && request.blockers[change]!.atUS === request.elapsedUS) setBlocked(grid, request.blockers[change++]!)
  state = { ...state, escapeCells: state.escapeCells.filter((item) => sameCell(item, resolveCell(state.position))) }
  return { state: cloneState(state), segments, contacts }
}

function interval(state: MovementState, grid: LocalGrid, speed: bigint, fromUS: bigint, elapsed: bigint, segments: Segment[], contacts: Contact[], hazards: readonly Hazard[], currentPlan: Plan | undefined): { state: MovementState; plan: Plan | undefined } {
  if (elapsed <= 0n) return { state, plan: currentPlan }
  let plan = currentPlan
  if (!plan) {
    const route = nextRoute(state.position, state.held, grid)
    if (!route) return { state, plan: undefined }
    if (!route.assist) return { state: traceInterval(state, grid, route.direction, speed, fromUS, elapsed, segments, contacts, hazards), plan: undefined }
    plan = { direction: route.direction, target: route.target }
  }
  const distance = axisDistance(state.position, plan.target, plan.direction)
  const reach = firstReached(speed, elapsed, state.carry, distance)
  if (reach === undefined || reach > elapsed) {
    const traced = traceIntervalStatus(state, grid, plan.direction, speed, fromUS, elapsed, segments, contacts, hazards)
    return { state: traced.state, plan: traced.blocked ? undefined : plan }
  }
  const assist = trace(grid, state.position, plan.direction, speed, reach, state.carry)
  if (assist.blocker) return { state: traceInterval(state, grid, plan.direction, speed, fromUS, elapsed, segments, contacts, hazards), plan: undefined }
  appendSegment(segments, { fromUS, toUS: fromUS + reach, from: state.position, to: plan.target, direction: plan.direction })
  appendContacts(contacts, pathContacts(state.position, plan.direction, assist.travelled, speed, reach, state.carry, fromUS, hazards))
  return interval({ ...state, position: clonePoint(plan.target), carry: assist.carry }, grid, speed, fromUS + reach, elapsed - reach, segments, contacts, hazards, undefined)
}

function traceInterval(state: MovementState, grid: LocalGrid, directionValue: Direction, speed: bigint, fromUS: bigint, elapsed: bigint, segments: Segment[], contacts: Contact[], hazards: readonly Hazard[]): MovementState {
  return traceIntervalStatus(state, grid, directionValue, speed, fromUS, elapsed, segments, contacts, hazards).state
}

function traceIntervalStatus(state: MovementState, grid: LocalGrid, directionValue: Direction, speed: bigint, fromUS: bigint, elapsed: bigint, segments: Segment[], contacts: Contact[], hazards: readonly Hazard[]): { state: MovementState; blocked: boolean } {
  const result = traceHero(grid, state.position, directionValue, speed, elapsed, state.carry)
  let used = elapsed
  let carry = result.carry
  if (result.blocker) {
    if (result.travelled > 0n) {
      const reached = firstReached(speed, elapsed, state.carry, result.travelled)
      if (reached !== undefined) {
        used = reached
        carry = trace(grid, state.position, directionValue, speed, reached, state.carry).carry
      }
    } else carry = state.carry
  }
  appendSegment(segments, { fromUS, toUS: fromUS + used, from: state.position, to: result.position, direction: directionValue })
  appendContacts(contacts, pathContacts(state.position, directionValue, result.travelled, speed, used, state.carry, fromUS, hazards))
  return { state: { ...state, position: result.position, carry }, blocked: result.blocker }
}

function nextRoute(position: Point, held: readonly Direction[], grid: LocalGrid): { direction: Direction; target: Point; assist: boolean } | undefined {
  if (!held.length) return undefined
  const intent = held[held.length - 1]!
  if (aligned(position, intent)) {
    if (held.length > 1 && perpendicular(held[held.length - 2]!, intent) && !passable(grid, adjacent(resolveCell(position), intent))) return undefined
    return { direction: intent, target: position, assist: false }
  }
  let chosen: Candidate | undefined
  for (const candidate of candidates(position, intent)) {
    if (!passable(grid, candidate.destination) || !passable(grid, resolveCell(candidate.target))) continue
    if (!chosen || candidate.distance < chosen.distance || (candidate.distance === chosen.distance && candidate.preferred)) chosen = candidate
  }
  return chosen && { direction: chosen.direction, target: chosen.target, assist: true }
}

function candidates(position: Point, intent: Direction): Candidate[] {
  const current = resolveCell(position)
  if (intent === 'up' || intent === 'down') {
    const lower = floor(position.x, CELL)
    const row = current.row + (intent === 'up' ? -1n : 1n)
    return [candidate('left', { x: lower * CELL, y: position.y }, { col: lower, row }, position.x), { ...candidate('right', { x: (lower + 1n) * CELL, y: position.y }, { col: lower + 1n, row }, position.x), preferred: true }]
  }
  const lower = floor(position.y, CELL)
  const col = current.col + (intent === 'left' ? -1n : 1n)
  return [candidate('up', { x: position.x, y: lower * CELL }, { col, row: lower }, position.y), { ...candidate('down', { x: position.x, y: (lower + 1n) * CELL }, { col, row: lower + 1n }, position.y), preferred: true }]
}
function candidate(dir: Direction, target: Point, destination: Cell, axis: bigint): Candidate { return { direction: dir, target, destination, distance: abs(axis - pointAxis(target, dir)), preferred: false } }

// Match G02: the hero stops at the last free cell centre, while the point
// tracer remains available for the finite, already-planned corner assist.
function traceHero(grid: LocalGrid, start: Point, dir: Direction, speed: bigint, elapsed: bigint, carry: bigint): Trace {
  let cell = resolveCell(start)
  let next = adjacent(cell, dir)
  while (passable(grid, next)) {
    cell = next
    next = adjacent(cell, dir)
  }
  const distanceToCentre = pathDistance(pointAxis(start, dir), cellAxis(cell, dir), dir)
  // A newly inserted blocker must not teleport an already-offset hero back.
  const distance = distanceToCentre.ahead ? distanceToCentre.distance : 0n
  const reached = firstReached(speed, elapsed, carry, distance)
  if (reached === undefined) return trace(grid, start, dir, speed, elapsed, carry)
  const result = trace(grid, start, dir, speed, reached, carry)
  return { ...result, position: move(start, dir, distance), travelled: distance, blocker: true }
}

function trace(grid: LocalGrid, start: Point, dir: Direction, speed: bigint, elapsed: bigint, carry: bigint): Trace {
  const budget = motion(speed, elapsed, carry)
  let current = resolveCell(start)
  let travelled = budget.distance
  let blocker = false
  while (budget.distance > 0n) {
    const boundary = cellAxis(current, dir) + ((dir === 'up' || dir === 'left') ? -HALF : HALF)
    const axis = pointAxis(start, dir)
    const cross = dir === 'right' || dir === 'down' ? boundary - axis : axis - boundary + 1n
    if (budget.distance < cross) break
    const next = adjacent(current, dir)
    if (!passable(grid, next)) { travelled = cross - 1n; blocker = true; break }
    current = next
  }
  return { position: move(start, dir, travelled), travelled, blocker, carry: budget.carry }
}

function pathContacts(start: Point, dir: Direction, travelled: bigint, speed: bigint, elapsed: bigint, carry: bigint, fromUS: bigint, hazards: readonly Hazard[]): Contact[] {
  const found: Array<Contact & { distance: bigint }> = []
  const pathCell = resolveCell(start)
  for (const hazard of hazards) {
    if ('fireCell' in hazard) {
      if (!samePathAxis(pathCell, hazard.fireCell, dir)) continue
      const entry = cellAxis(hazard.fireCell, dir) + ((dir === 'up' || dir === 'left') ? FIRE : -FIRE)
      const path = pathDistance(pointAxis(start, dir), entry, dir)
      if (!path.ahead && !inFire(start, hazard.fireCell, dir)) continue
      const distance = path.ahead ? path.distance : 0n
      if (distance > travelled) continue
      const at = firstReached(speed, elapsed, carry, distance)
      if (at !== undefined) found.push({ id: hazard.id, cell: { ...hazard.fireCell }, atUS: fromUS + at, position: move(start, dir, distance), distance })
    } else {
      if ((dir === 'left' || dir === 'right') ? hazard.contactPoint.y !== start.y : hazard.contactPoint.x !== start.x) continue
      const path = pathDistance(pointAxis(start, dir), pointAxis(hazard.contactPoint, dir), dir)
      if (!path.ahead || path.distance > travelled) continue
      const at = firstReached(speed, elapsed, carry, path.distance)
      if (at !== undefined) found.push({ id: hazard.id, atUS: fromUS + at, position: clonePoint(hazard.contactPoint), distance: path.distance })
    }
  }
  found.sort((a, b) => a.distance < b.distance ? -1 : a.distance > b.distance ? 1 : a.id.localeCompare(b.id))
  return found.map(({ distance: _distance, ...value }) => value)
}
function appendContacts(all: Contact[], additions: readonly Contact[]): void { for (const contact of additions) if (!all.some((item) => item.id === contact.id)) all.push(contact) }
function appendSegment(all: Segment[], value: Segment): void {
  if (samePoint(value.from, value.to)) return
  const previous = all[all.length - 1]
  if (previous && previous.direction === value.direction && previous.toUS === value.fromUS && samePoint(previous.to, value.from)) { previous.toUS = value.toUS; previous.to = clonePoint(value.to) }
  else all.push({ ...value, from: clonePoint(value.from), to: clonePoint(value.to) })
}

function validateRequest(request: AdvanceRequest): void {
  if (request.speedUnitsPerSecond <= 0n || request.elapsedUS < 0n || request.state.carry < 0n || request.state.carry >= MICROS || !validHeld(request.state.held)) throw advanceError('request')
  if (request.grid.widthCells <= 0n || request.grid.heightCells <= 0n || request.grid.widthCells * request.grid.heightCells !== BigInt(request.grid.passable.length) || !inside(request.grid, resolveCell(request.state.position))) throw advanceError('grid')
  let previous = -1n
  for (const change of request.blockers) {
    if (change.atUS < previous || change.atUS < 0n || change.atUS > request.elapsedUS || !inside(request.grid, change.cell)) throw advanceError('blockers')
    previous = change.atUS
  }
}
function motion(speed: bigint, elapsed: bigint, carry: bigint): { distance: bigint; carry: bigint } { const numerator = speed * elapsed + carry; return { distance: numerator / MICROS, carry: numerator % MICROS } }
function firstReached(speed: bigint, elapsed: bigint, carry: bigint, distance: bigint): bigint | undefined {
  if (distance < 0n || distance * MICROS > speed * elapsed + carry) return undefined
  if (distance === 0n) return 0n
  return (distance * MICROS - carry + speed - 1n) / speed
}
function resolveCell(point: Point): Cell { return { col: nearest(point.x), row: nearest(point.y) } }
function nearest(value: bigint): bigint { const quotient = floor(value, CELL); return value - quotient * CELL >= HALF ? quotient + 1n : quotient }
function floor(value: bigint, divisor: bigint): bigint { let quotient = value / divisor; if (value < 0n && value % divisor !== 0n) quotient--; return quotient }
function passable(grid: LocalGrid, cell: Cell): boolean { const index = indexOf(grid, cell); return index !== undefined && grid.passable[index]! }
function setBlocked(grid: { origin: Cell; widthCells: bigint; heightCells: bigint; passable: boolean[] }, change: BlockerChange): void { const index = indexOf(grid, change.cell); if (index === undefined) throw advanceError('blockers'); grid.passable[index] = !change.blocked }
function indexOf(grid: LocalGrid, cell: Cell): number | undefined { if (cell.col < grid.origin.col || cell.row < grid.origin.row) return undefined; const col = cell.col - grid.origin.col; const row = cell.row - grid.origin.row; return col >= grid.widthCells || row >= grid.heightCells ? undefined : Number(row * grid.widthCells + col) }
function inside(grid: LocalGrid, cell: Cell): boolean { return indexOf(grid, cell) !== undefined }
function adjacent(cell: Cell, dir: Direction): Cell { if (dir === 'up') return { col: cell.col, row: cell.row - 1n }; if (dir === 'down') return { col: cell.col, row: cell.row + 1n }; if (dir === 'left') return { col: cell.col - 1n, row: cell.row }; return { col: cell.col + 1n, row: cell.row } }
function cellAxis(cell: Cell, dir: Direction): bigint { return dir === 'left' || dir === 'right' ? cell.col * CELL : cell.row * CELL }
function pointAxis(point: Point, dir: Direction): bigint { return dir === 'left' || dir === 'right' ? point.x : point.y }
function axisDistance(a: Point, b: Point, dir: Direction): bigint { return abs(pointAxis(a, dir) - pointAxis(b, dir)) }
function move(start: Point, dir: Direction, distance: bigint): Point { if (dir === 'right') return { x: start.x + distance, y: start.y }; if (dir === 'left') return { x: start.x - distance, y: start.y }; if (dir === 'down') return { x: start.x, y: start.y + distance }; return { x: start.x, y: start.y - distance } }
function aligned(point: Point, dir: Direction): boolean { return (dir === 'left' || dir === 'right' ? point.y : point.x) % CELL === 0n }
function perpendicular(a: Direction, b: Direction): boolean { return (a === 'up' || a === 'down') !== (b === 'up' || b === 'down') }
function samePathAxis(a: Cell, b: Cell, dir: Direction): boolean { return dir === 'left' || dir === 'right' ? a.row === b.row : a.col === b.col }
function inFire(point: Point, cell: Cell, dir: Direction): boolean { return abs(pointAxis(point, dir) - cellAxis(cell, dir)) <= FIRE }
function pathDistance(start: bigint, target: bigint, dir: Direction): { distance: bigint; ahead: boolean } { if (dir === 'right' || dir === 'down') return target >= start ? { distance: target - start, ahead: true } : { distance: 0n, ahead: false }; return target <= start ? { distance: start - target, ahead: true } : { distance: 0n, ahead: false } }
function validHeld(held: readonly Direction[]): boolean { return held.length <= MAX_HELD && held.every((item, index) => direction(item) && held.indexOf(item) === index) }
function direction(value: unknown): value is Direction { return value === 'up' || value === 'down' || value === 'left' || value === 'right' }
function abs(value: bigint): bigint { return value < 0n ? -value : value }
function samePoint(a: Point, b: Point): boolean { return a.x === b.x && a.y === b.y }
function sameCell(a: Cell, b: Cell): boolean { return a.col === b.col && a.row === b.row }
function clonePoint(point: Point): Point { return { x: point.x, y: point.y } }
function cloneState(state: MovementState): MovementState { return { position: clonePoint(state.position), carry: state.carry, held: [...state.held], escapeCells: state.escapeCells.map((cell) => ({ ...cell })) } }
function cloneGrid(grid: LocalGrid): { origin: Cell; widthCells: bigint; heightCells: bigint; passable: boolean[] } { return { origin: { ...grid.origin }, widthCells: grid.widthCells, heightCells: grid.heightCells, passable: [...grid.passable] } }
function inputError(field: string): MovementModelError { return new MovementModelError('invalid_input', field) }
function advanceError(field: string): MovementModelError { return new MovementModelError('invalid_advance', field) }
