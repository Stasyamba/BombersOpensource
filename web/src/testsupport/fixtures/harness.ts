export type FixtureErrorCode =
  | 'unsupported_version'
  | 'invalid_units'
  | 'unknown_field'
  | 'schema_violation'
  | 'out_of_range'
  | 'value_mismatch'
  | 'harness_unavailable'

export class FixtureValidationError extends Error {
  constructor(
    readonly code: FixtureErrorCode,
    readonly field: string,
  ) {
    super(`fixture validation ${code} at ${field}`)
    this.name = 'FixtureValidationError'
  }
}

export interface Point {
  x: number
  y: number
}

export interface PathPoint {
  at_us: number
  position: Point
}

export interface Contact {
  id: string
  first_contact_us: number
  position: Point
}

export interface Outcome {
  path: PathPoint[]
  contacts: Contact[]
}

export interface Scenario {
  version: string
  units: {
    coordinate: string
    coordinate_units_per_cell: number
    time: string
  }
  source: {
    document: string
    sections: string[]
  }
  case: {
    id: string
    title: string
  }
  rules: {
    revision: string
  }
  content: {
    movement: {
      start: Point
      speed_units_per_second: number
      duration_us: number
    }
    hazards: Array<{ id: string; position: Point }>
    movement_scene?: {
      map: {
        width_cells: number
        height_cells: number
        cells: Array<{ col: number; row: number; passable: boolean }>
      }
      actor: { id: string; position: Point; state: string }
      bombs: Array<{ id: string; owner_id: string; position: Point; occupies_cell: boolean; state: string }>
      inputs: Array<{ at_us: number; direction: 'up' | 'down' | 'left' | 'right' | 'none' }>
    }
  }
  seed: string
  phase: string
  expected: Outcome
  control_defect?: Outcome & { reason: string }
}

export interface Mismatch {
  code: FixtureErrorCode
  field: string
}

export interface Comparison {
  matches: boolean
  mismatches: Mismatch[]
}

const maxSafeInteger = Number.MAX_SAFE_INTEGER
const seedPattern = /^(0|[1-9][0-9]*)$/

type JSONRecord = Record<string, unknown>

// loadFixture validates the local F03 v1 schema before constructing the
// typed value. All numeric fields are checked as safe integers so JSON.parse
// can never quietly round a coordinate or timestamp into the scenario.
export function loadFixture(raw: string): Scenario {
  const normalized = normalizeNumericTokens(raw)
  let decoded: unknown
  try {
    decoded = JSON.parse(normalized)
  } catch {
    fail('schema_violation', '$')
  }
  const root = object(decoded, '$', ['version', 'units', 'source', 'case', 'rules', 'content', 'seed', 'phase', 'expected', 'control_defect'], ['version', 'units', 'source', 'case', 'rules', 'content', 'seed', 'phase', 'expected'])
  const version = stringValue(root.version, 'version')
  if (version !== 'bombers.fixture/v1') fail('unsupported_version', 'version')
  const units = decodeUnits(root.units)
  const source = decodeSource(root.source)
  const caseValue = decodeCase(root.case)
  const rules = decodeRules(root.rules)
  const content = decodeContent(root.content)
  const seed = stringValue(root.seed, 'seed')
  if (!seedPattern.test(seed)) fail('schema_violation', 'seed')
  const phase = stringValue(root.phase, 'phase')
  if (phase !== 'after_step') fail('schema_violation', 'phase')
  const expected = decodeOutcome(root.expected, 'expected')
  const scenario: Scenario = { version, units, source, case: caseValue, rules, content, seed, phase, expected }
  if (root.control_defect !== undefined) scenario.control_defect = decodeControlDefect(root.control_defect)
  return scenario
}

function decodeUnits(raw: unknown): Scenario['units'] {
  const value = object(raw, 'units', ['coordinate', 'coordinate_units_per_cell', 'time'], ['coordinate', 'coordinate_units_per_cell', 'time'])
  const coordinate = stringValue(value.coordinate, 'units.coordinate')
  const scale = integer(value.coordinate_units_per_cell, 'units.coordinate_units_per_cell', 0, maxSafeInteger)
  const time = stringValue(value.time, 'units.time')
  if (coordinate !== 'world_units' || scale !== 40000 || time !== 'microseconds') fail('invalid_units', 'units')
  return { coordinate, coordinate_units_per_cell: scale, time }
}

function decodeSource(raw: unknown): Scenario['source'] {
  const value = object(raw, 'source', ['document', 'sections'], ['document', 'sections'])
  const document = stringValue(value.document, 'source.document')
  if (document !== 'specs/tech/accepted-foundation.md' && document !== 'specs/tech/implementation.md') fail('schema_violation', 'source.document')
  return { document, sections: strings(value.sections, 'source.sections', 1) }
}

function decodeCase(raw: unknown): Scenario['case'] {
  const value = object(raw, 'case', ['id', 'title'], ['id', 'title'])
  return { id: nonEmptyString(value.id, 'case.id'), title: nonEmptyString(value.title, 'case.title') }
}

function decodeRules(raw: unknown): Scenario['rules'] {
  const value = object(raw, 'rules', ['revision'], ['revision'])
  return { revision: nonEmptyString(value.revision, 'rules.revision') }
}

function decodeContent(raw: unknown): Scenario['content'] {
  const value = object(raw, 'content', ['movement', 'hazards', 'movement_scene'], ['movement', 'hazards'])
  const movement = object(value.movement, 'content.movement', ['start', 'speed_units_per_second', 'duration_us'], ['start', 'speed_units_per_second', 'duration_us'])
  const hazards = array(value.hazards, 'content.hazards', 0).map((entry, index) => {
    const field = `content.hazards[${index}]`
    const hazard = object(entry, field, ['id', 'position'], ['id', 'position'])
    return { id: nonEmptyString(hazard.id, `${field}.id`), position: decodePoint(hazard.position, `${field}.position`) }
  })
  const content: Scenario['content'] = {
    movement: {
      start: decodePoint(movement.start, 'content.movement.start'),
      speed_units_per_second: integer(movement.speed_units_per_second, 'content.movement.speed_units_per_second', 1, maxSafeInteger),
      duration_us: integer(movement.duration_us, 'content.movement.duration_us', 1, maxSafeInteger),
    },
    hazards,
  }
  if (value.movement_scene !== undefined) content.movement_scene = decodeMovementScene(value.movement_scene, content.movement.start)
  return content
}

function decodeMovementScene(raw: unknown, movementStart: Point): NonNullable<Scenario['content']['movement_scene']> {
  const field = 'content.movement_scene'
  const value = object(raw, field, ['map', 'actor', 'bombs', 'inputs'], ['map', 'actor', 'bombs', 'inputs'])
  const map = decodeMapTopology(value.map)
  const actor = object(value.actor, `${field}.actor`, ['id', 'position', 'state'], ['id', 'position', 'state'])
  const position = decodePoint(actor.position, `${field}.actor.position`)
  if (position.x !== movementStart.x || position.y !== movementStart.y) fail('schema_violation', `${field}.actor.position`)
  const bombs = array(value.bombs, `${field}.bombs`, 0).map((entry, index) => {
    const item = `${field}.bombs[${index}]`
    const bomb = object(entry, item, ['id', 'owner_id', 'position', 'occupies_cell', 'state'], ['id', 'owner_id', 'position', 'occupies_cell', 'state'])
    if (typeof bomb.occupies_cell !== 'boolean') fail('schema_violation', `${item}.occupies_cell`)
    return { id: nonEmptyString(bomb.id, `${item}.id`), owner_id: nonEmptyString(bomb.owner_id, `${item}.owner_id`), position: decodePoint(bomb.position, `${item}.position`), occupies_cell: bomb.occupies_cell, state: nonEmptyString(bomb.state, `${item}.state`) }
  })
  let previousInputAtUS: number | undefined
  const inputs = array(value.inputs, `${field}.inputs`, 1).map((entry, index) => {
    const item = `${field}.inputs[${index}]`
    const input = object(entry, item, ['at_us', 'direction'], ['at_us', 'direction'])
    const at_us = integer(input.at_us, `${item}.at_us`, 0, maxSafeInteger)
    if (index > 0 && at_us <= previousInputAtUS!) fail('schema_violation', `${item}.at_us`)
    previousInputAtUS = at_us
    const direction = stringValue(input.direction, `${item}.direction`)
    if (!['up', 'down', 'left', 'right', 'none'].includes(direction)) fail('schema_violation', `${item}.direction`)
    return { at_us, direction: direction as 'up' | 'down' | 'left' | 'right' | 'none' }
  })
  return { map, actor: { id: nonEmptyString(actor.id, `${field}.actor.id`), position, state: nonEmptyString(actor.state, `${field}.actor.state`) }, bombs, inputs }
}

function decodeMapTopology(raw: unknown): NonNullable<Scenario['content']['movement_scene']>['map'] {
  const field = 'content.movement_scene.map'
  const value = object(raw, field, ['width_cells', 'height_cells', 'cells'], ['width_cells', 'height_cells', 'cells'])
  const width_cells = integer(value.width_cells, `${field}.width_cells`, 1, maxSafeInteger)
  const height_cells = integer(value.height_cells, `${field}.height_cells`, 1, maxSafeInteger)
  const coordinates = new Set<string>()
  const cells = array(value.cells, `${field}.cells`, 1).map((entry, index) => {
    const item = `${field}.cells[${index}]`
    const cell = object(entry, item, ['col', 'row', 'passable'], ['col', 'row', 'passable'])
    const col = integer(cell.col, `${item}.col`, 0, maxSafeInteger)
    const row = integer(cell.row, `${item}.row`, 0, maxSafeInteger)
    if (typeof cell.passable !== 'boolean') fail('schema_violation', `${item}.passable`)
    if (col >= width_cells || row >= height_cells) fail('schema_violation', item)
    const key = `${col},${row}`
    if (coordinates.has(key)) fail('schema_violation', item)
    coordinates.add(key)
    return { col, row, passable: cell.passable }
  })
  if (BigInt(width_cells) * BigInt(height_cells) !== BigInt(cells.length)) fail('schema_violation', `${field}.cells`)
  return { width_cells, height_cells, cells }
}

function decodeControlDefect(raw: unknown): Outcome & { reason: string } {
  const value = object(raw, 'control_defect', ['path', 'contacts', 'reason'], ['path', 'contacts', 'reason'])
  return { ...decodeOutcomeObject(value, 'control_defect'), reason: nonEmptyString(value.reason, 'control_defect.reason') }
}

function decodeOutcome(raw: unknown, field: string): Outcome {
  const value = object(raw, field, ['path', 'contacts'], ['path', 'contacts'])
  return decodeOutcomeObject(value, field)
}

function decodeOutcomeObject(value: JSONRecord, field: string): Outcome {
  const path = array(value.path, `${field}.path`, 2).map((entry, index) => {
    const item = `${field}.path[${index}]`
    const point = object(entry, item, ['at_us', 'position'], ['at_us', 'position'])
    return { at_us: integer(point.at_us, `${item}.at_us`, 0, maxSafeInteger), position: decodePoint(point.position, `${item}.position`) }
  })
  const contacts = array(value.contacts, `${field}.contacts`, 0).map((entry, index) => {
    const item = `${field}.contacts[${index}]`
    const contact = object(entry, item, ['id', 'first_contact_us', 'position'], ['id', 'first_contact_us', 'position'])
    return { id: nonEmptyString(contact.id, `${item}.id`), first_contact_us: integer(contact.first_contact_us, `${item}.first_contact_us`, 0, maxSafeInteger), position: decodePoint(contact.position, `${item}.position`) }
  })
  return { path, contacts }
}

function decodePoint(raw: unknown, field: string): Point {
  const value = object(raw, field, ['x', 'y'], ['x', 'y'])
  return { x: integer(value.x, `${field}.x`, -maxSafeInteger, maxSafeInteger), y: integer(value.y, `${field}.y`, -maxSafeInteger, maxSafeInteger) }
}

function object(raw: unknown, field: string, allowed: string[], required: string[]): JSONRecord {
  if (raw === null || Array.isArray(raw) || typeof raw !== 'object') fail('schema_violation', field)
  const value = raw as JSONRecord
  for (const key of Object.keys(value)) if (!allowed.includes(key)) fail('unknown_field', `${field}.${key}`)
  for (const key of required) if (!(key in value)) fail('schema_violation', `${field}.${key}`)
  return value
}

function array(raw: unknown, field: string, minimum: number): unknown[] { if (!Array.isArray(raw) || raw.length < minimum) fail('schema_violation', field); return raw }
function stringValue(raw: unknown, field: string): string { if (typeof raw !== 'string') fail('schema_violation', field); return raw }
function nonEmptyString(raw: unknown, field: string): string { const value = stringValue(raw, field); if (value.length === 0) fail('schema_violation', field); return value }
function strings(raw: unknown, field: string, minimum: number): string[] { return array(raw, field, minimum).map((value, index) => nonEmptyString(value, `${field}[${index}]`)) }
function integer(raw: unknown, field: string, min: number, max: number): number { if (typeof raw !== 'number' || !Number.isFinite(raw) || !Number.isInteger(raw)) fail('schema_violation', field); if (!Number.isSafeInteger(raw) || raw < min || raw > max) fail('out_of_range', field); return raw }
function fail(code: FixtureErrorCode, field: string): never { throw new FixtureValidationError(code, field) }

// JSON.parse returns a number, which can already be rounded. Normalize each
// schema-valid integral token before parsing; field validators then retain the
// shared public error location for invalid values.
function normalizeNumericTokens(raw: string): string {
  let index = 0
  let quoted = false
  let escaped = false
  let normalized = ''
  while (index < raw.length) {
    const character = raw[index]
    if (quoted) {
      if (escaped) escaped = false
      else if (character === '\\') escaped = true
      else if (character === '"') quoted = false
      normalized += character
      index += 1
      continue
    }
    if (character === '"') { quoted = true; normalized += character; index += 1; continue }
    if (character === '-' || (character >= '0' && character <= '9')) {
      const match = /^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?/.exec(raw.slice(index))
      if (match === null) { normalized += character; index += 1; continue }
      normalized += normalizeIntegerToken(match[0])
      index += match[0].length
      continue
    }
    normalized += character
    index += 1
  }
  return normalized
}

function normalizeIntegerToken(token: string): string {
  const [coefficient, exponentPart] = token.toLowerCase().split('e')
  const exponent = exponentPart === undefined ? 0 : Number(exponentPart)
  const negative = coefficient.startsWith('-')
  const unsigned = negative ? coefficient.slice(1) : coefficient
  const [whole, fractional = ''] = unsigned.split('.')
  const digits = `${whole}${fractional}`.replace(/^0+/, '') || '0'
  if (digits === '0') return '0'
  if (!Number.isSafeInteger(exponent)) return '9007199254740992'
  const scale = fractional.length - exponent
  let integerDigits: string
  if (scale <= 0) {
    if (-scale > 16 || digits.length + -scale > 16) return '9007199254740992'
    integerDigits = `${digits}${'0'.repeat(-scale)}`
  } else {
    if (scale > digits.length || !digits.endsWith('0'.repeat(scale))) return 'null'
    integerDigits = digits.slice(0, -scale).replace(/^0+/, '') || '0'
  }
  if (BigInt(integerDigits) > 9007199254740991n) return '9007199254740992'
  return negative ? `-${integerDigits}` : integerDigits
}

// compare checks all ordered path and contact fields. Expectations are fixture
// data, not values computed by the movement implementation under test.
export function compare(expected: Outcome, observed: Outcome): Comparison {
  const mismatches: Mismatch[] = []
  if (expected.path.length !== observed.path.length) mismatches.push(mismatch('expected.path.length'))
  for (let index = 0; index < Math.min(expected.path.length, observed.path.length); index += 1) {
    const left = expected.path[index]
    const right = observed.path[index]
    if (left.at_us !== right.at_us) mismatches.push(mismatch(`expected.path[${index}].at_us`))
    if (left.position.x !== right.position.x) mismatches.push(mismatch(`expected.path[${index}].position.x`))
    if (left.position.y !== right.position.y) mismatches.push(mismatch(`expected.path[${index}].position.y`))
  }
  if (expected.contacts.length !== observed.contacts.length) mismatches.push(mismatch('expected.contacts.length'))
  for (let index = 0; index < Math.min(expected.contacts.length, observed.contacts.length); index += 1) {
    const left = expected.contacts[index]
    const right = observed.contacts[index]
    if (left.id !== right.id) mismatches.push(mismatch(`expected.contacts[${index}].id`))
    if (left.first_contact_us !== right.first_contact_us) mismatches.push(mismatch(`expected.contacts[${index}].first_contact_us`))
    if (left.position.x !== right.position.x) mismatches.push(mismatch(`expected.contacts[${index}].position.x`))
    if (left.position.y !== right.position.y) mismatches.push(mismatch(`expected.contacts[${index}].position.y`))
  }
  return { matches: mismatches.length === 0, mismatches }
}

function mismatch(field: string): Mismatch { return { code: 'value_mismatch', field } }
