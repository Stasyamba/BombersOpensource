import Ajv2020 from 'ajv/dist/2020.js'
import { readFile } from 'node:fs/promises'
import { resolve } from 'node:path'
import { describe, expect, test } from 'vitest'

const fixtureDirectory = resolve(import.meta.dirname, '../../../../tests/fixtures/F05')
const source = JSON.parse(await readFile(resolve(fixtureDirectory, 'stable-contract.openapi.json'), 'utf8'))
const examples = JSON.parse(await readFile(resolve(fixtureDirectory, 'examples.json'), 'utf8')) as Array<{ file: string; schema: string; valid: boolean }>
const boundaries = JSON.parse(await readFile(resolve(fixtureDirectory, 'boundaries.json'), 'utf8')) as Array<{ schema: string; value: string; valid: boolean }>

function validator() {
  const ajv = new Ajv2020({ allErrors: true, strict: true, strictRequired: false })
  const max = 9_223_372_036_854_775_807n
  const decimal = (value: unknown, positive: boolean) =>
    typeof value === 'string' && (positive ? /^[1-9][0-9]*$/ : /^(0|[1-9][0-9]*)$/).test(value) && BigInt(value) <= max
  ajv.addFormat('uuid', /^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/)
  ajv.addFormat('date-time', { type: 'string', validate: (value) => !Number.isNaN(Date.parse(value)) })
  ajv.addFormat('int64-decimal', { type: 'string', validate: (value) => decimal(value, false) })
  ajv.addFormat('positive-int64-decimal', { type: 'string', validate: (value) => decimal(value, true) })
  const schemas = JSON.parse(JSON.stringify(source.components.schemas).replaceAll('#/components/schemas/', '#/$defs/'))
  ajv.addSchema({ $id: 'https://bombers.invalid/f05', $defs: schemas })
  return ajv
}

function hasCompleteSharedPlaces(result: { participants?: Array<{ place?: { from: number; to: number } | null }> }) {
  return (result.participants ?? []).every((participant) => {
    const place = participant.place
    if (place === null || place === undefined || place.from === place.to) return true
    return result.participants!.filter((candidate) => candidate.place?.from === place.from && candidate.place?.to === place.to).length === place.to - place.from + 1
  })
}

describe('F05 stable HTTP contract', () => {
  test('F05 fixture calibration validates shared positive and negative examples', async () => {
    const ajv = validator()
    for (const example of examples) {
      const validate = ajv.getSchema(`https://bombers.invalid/f05#/$defs/${example.schema}`)
      expect(validate, `schema ${example.schema}`).toBeTypeOf('function')
      const data = JSON.parse(await readFile(resolve(fixtureDirectory, example.file), 'utf8'))
      expect(validate!(data), example.file).toBe(example.valid)
      if ((example as { semantic?: string; semantic_valid?: boolean }).semantic === 'shared_place') {
        expect(hasCompleteSharedPlaces(data), example.file).toBe((example as { semantic_valid?: boolean }).semantic_valid ?? true)
      }
    }
    for (const boundary of boundaries) {
      const validate = ajv.getSchema(`https://bombers.invalid/f05#/$defs/${boundary.schema}`)
      expect(validate, `boundary schema ${boundary.schema}`).toBeTypeOf('function')
      expect(validate!(boundary.value), `${boundary.schema}/${boundary.value}`).toBe(boundary.valid)
    }
  })

  test('F05 fixture preserves explicit request and response DTO fields', async () => {
    const ajv = validator()
    const profile = JSON.parse(await readFile(resolve(fixtureDirectory, 'positive-profile.json'), 'utf8'))
    profile.future_response_field = 'rejected'
    expect(ajv.getSchema('https://bombers.invalid/f05#/$defs/Profile')!(profile)).toBe(false)

    const purchase = JSON.parse(await readFile(resolve(fixtureDirectory, 'positive-purchase-request.json'), 'utf8'))
    purchase.future_request_field = 'rejected'
    expect(ajv.getSchema('https://bombers.invalid/f05#/$defs/PurchaseRequest')!(purchase)).toBe(false)

    expect(source.openapi).toBe('3.1.0')
    expect(source.paths['/api/v1/purchases'].post.parameters).toEqual([{ $ref: '#/components/parameters/IdempotencyKey' }])
    expect(source.paths['/api/v1/purchases'].post.responses['409']).toEqual({ $ref: '#/components/responses/RequestConflict' })
    expect(source.paths['/api/v1/operations/{id}'].get.responses['404']).toEqual({ $ref: '#/components/responses/OperationUnknown' })
    expect(source.paths['/api/v1/profile'].get.responses['401']).toEqual({ $ref: '#/components/responses/SessionExpired' })
    expect(source.paths['/api/v1/catalog'].get.parameters).toEqual([{ $ref: '#/components/parameters/IfNoneMatch' }])
    expect(source.paths['/api/v1/purchases'].post.responses['429']).toEqual({ $ref: '#/components/responses/RateLimited' })
    expect(source.paths['/api/v1/purchases'].post.responses['503']).toEqual({ $ref: '#/components/responses/OutcomeUnknown' })
    expect(source.paths['/api/v1/operations/{id}'].get.responses['503']).toEqual({ $ref: '#/components/responses/OutcomeUnknown' })
    expect(source.paths['/api/v1/profile'].get.responses['503']).toBeUndefined()
    expect(source.paths['/api/v1/matches/{id}/result'].get.responses['503']).toBeUndefined()
    expect(source.components.responses.RateLimited.headers['Retry-After'].required).toBe(true)
    expect(source.components.responses.OutcomeUnknown.headers['Retry-After'].required).toBe(true)
    expect(source.paths['/api/v1/catalog'].get.responses['304'].content).toBeUndefined()
    expect(source.paths['/api/v1/session'].delete.responses['204'].content).toBeUndefined()
    expect(source.components.schemas.Catalog.required).toEqual(expect.arrayContaining([
      'locations', 'maps', 'characters', 'items', 'offers', 'starter_profile', 'levels', 'match_rewards',
    ]))
  })

  test('F05 production stable subset is pending implementation', async () => {
    const production = resolve(import.meta.dirname, '../../../../contracts/http/openapi.yaml')
    const expected = await readFile(resolve(fixtureDirectory, 'stable-contract.openapi.json'), 'utf8')
    await expect(readFile(production, 'utf8')).resolves.toBe(expected)
    const generated = await readFile(resolve(import.meta.dirname, '../../../../web/src/api/httpgen/openapi.gen.ts'), 'utf8')
    expect(generated).toContain('Int64Decimal: string')
    expect(generated).toContain('experience: components["schemas"]["Int64Decimal"]')
  })
})
