import { readFile } from 'node:fs/promises'
import { readFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import {
  FixtureValidationError,
  compare,
  loadFixture,
  type Outcome,
  type FixtureErrorCode,
  type Scenario,
} from '../../../src/testsupport/fixtures/harness'

const testDirectory = dirname(fileURLToPath(import.meta.url))
const fixtureDirectory = resolve(testDirectory, '../../../../tests/fixtures/F03/v1')
const maxExactJavaScriptSeed = '18446744073709551615'

type NegativeExpectation = {
  fixture: string
  error: { code: FixtureErrorCode; field: string }
}

const negativeExpectations = (JSON.parse(readFileSync(join(fixtureDirectory, 'negative-expectations.json'), 'utf8')) as {
  version: string
  cases: NegativeExpectation[]
}).cases

async function fixture(name: string) {
  return readFile(join(fixtureDirectory, name), 'utf8')
}

async function comparisonInputs() {
  return JSON.parse(await fixture('valid-linear-contact.json')) as {
    expected: Outcome
    control_defect: Outcome & { reason: string }
  }
}

describe('F03 shared fixture contract', () => {
  it.each(negativeExpectations)('F03-K01 rejects $fixture with $error.code at $error.field', async ({ fixture: name, error: expected }) => {
    try {
      loadFixture(await fixture(name))
      throw new Error(`F03-K01 ${name} was accepted`)
    } catch (error) {
      expect(error).toBeInstanceOf(FixtureValidationError)
      expect((error as FixtureValidationError).code).toBe(expected.code)
      expect((error as FixtureValidationError).field).toBe(expected.field)
    }
  })

  it('F03-A02 accepts the long zero fractional lexical integer as 1000000', async () => {
    const scenario = loadFixture(await fixture('valid-integer-lexical-form.json'))

    expect(scenario.content.movement.duration_us).toBe(1000000)
  })

  it('F03-A03 preserves a complete local movement scene through loadFixture', async () => {
    const scenario = loadFixture(await fixture('movement-scene-roundtrip.json'))

    expect(scenario.source).toEqual({ document: 'specs/tech/implementation.md', sections: ['16.1', '5.2'] })
    expect(scenario.content.movement_scene).toEqual({
      map: {
        width_cells: 4,
        height_cells: 1,
        cells: [
          { col: 0, row: 0, passable: true },
          { col: 1, row: 0, passable: true },
          { col: 2, row: 0, passable: true },
          { col: 3, row: 0, passable: true },
        ],
      },
      actor: { id: 'actor-1', position: { x: 0, y: 0 }, state: 'alive' },
      bombs: [{ id: 'bomb-1', owner_id: 'actor-2', position: { x: 120000, y: 0 }, occupies_cell: true, state: 'armed' }],
      inputs: [{ at_us: 0, direction: 'right' }, { at_us: 1000000, direction: 'none' }],
    })
  })

  it('F03 no-contact scenario preserves empty hazards contacts and bombs', async () => {
    const scenario = loadFixture(await fixture('movement-no-contact.json'))

    expect(scenario.content.hazards).toEqual([])
    expect(scenario.expected.contacts).toEqual([])
    expect(scenario.content.movement_scene?.bombs).toEqual([])
  })

  it('F03-K02 accepts a matching observed outcome through Compare', async () => {
    const { expected } = await comparisonInputs()
    const comparison = compare(expected, expected)

    expect(comparison).toEqual({ matches: true, mismatches: [] })
  })

  it('F03-K02 reports the control defect through Compare', async () => {
    const { expected, control_defect: controlDefect } = await comparisonInputs()
    const comparison = compare(expected, controlDefect)

    expect(comparison.matches).toBe(false)
    expect(comparison.mismatches).toEqual([{
      code: 'value_mismatch',
      field: 'expected.contacts[0].first_contact_us',
    }])
  })

  it('F03-K03 preserves complete scenario data through loadFixture', async () => {
    const scenario = loadFixture(await fixture('valid-linear-contact.json'))

    expectScenario(scenario)
  })

  it('integrity-only: schema reuses strict outcome definitions and safe integers', async () => {
    const schema = await fixture('schema.json')

    expect(schema).toContain('"$defs"')
    expect(schema).toContain('"pathPoint"')
    expect(schema).toContain('"contact"')
    expect(schema).toContain('"$ref": "#/$defs/path"')
    expect(schema).toContain('"$ref": "#/$defs/contacts"')
    expect(schema).toContain('"movement_scene"')
    expect(schema).toContain('"movementScene"')
    expect(schema).toContain('"timedDirection"')
    expect(schema).toContain('"owner_id"')
    expect(schema).toContain('9007199254740991')
  })
})

function expectScenario(scenario: Scenario) {
  expect(scenario.version).toBe('bombers.fixture/v1')
  expect(scenario.units).toEqual({
    coordinate: 'world_units',
    coordinate_units_per_cell: 40000,
    time: 'microseconds',
  })
  expect(scenario.source).toEqual({
    document: 'specs/tech/accepted-foundation.md',
    sections: ['Data, formats, and geometry', 'first-contact rounding'],
  })
  expect(scenario.case).toEqual({
    id: 'F03-FIXTURE-001',
    title: 'linear path reaches a hazard at the first rounded-up microsecond',
  })
  expect(scenario.rules).toEqual({ revision: 'accepted-foundation-2026-09-09' })
  expect(scenario.content).toEqual({
    movement: {
      start: { x: 0, y: 0 },
      speed_units_per_second: 66667,
      duration_us: 1000000,
    },
    hazards: [{ id: 'hazard-mid-cell', position: { x: 25001, y: 0 } }],
  })
  expect(scenario.seed).toBe(maxExactJavaScriptSeed)
  expect(scenario.phase).toBe('after_step')
  expect(scenario.expected).toEqual({
    path: [
      { at_us: 0, position: { x: 0, y: 0 } },
      { at_us: 1000000, position: { x: 66667, y: 0 } },
    ],
    contacts: [{
      id: 'hazard-mid-cell',
      first_contact_us: 375014,
      position: { x: 25001, y: 0 },
    }],
  })
  expect(scenario.control_defect).toEqual({
    path: [
      { at_us: 0, position: { x: 0, y: 0 } },
      { at_us: 1000000, position: { x: 66667, y: 0 } },
    ],
    contacts: [{
      id: 'hazard-mid-cell',
      first_contact_us: 375013,
      position: { x: 25001, y: 0 },
    }],
    reason: 'flooring the first contact loses the required ceiling to the reached microsecond',
  })
}
