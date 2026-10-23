import { readFile } from 'node:fs/promises'
import { resolve, join } from 'node:path'
import { pathToFileURL } from 'node:url'

const [schemaPath, fixtureDir] = process.argv.slice(2)
if (!schemaPath || !fixtureDir) {
  throw new Error('schema path and fixture directory are required')
}

const webNodeModules = process.env.F05_WEB_NODE_MODULES
if (!webNodeModules) {
  throw new Error('F05_WEB_NODE_MODULES is required')
}

const { default: Ajv2020 } = await import(pathToFileURL(join(webNodeModules, 'ajv/dist/2020.js')).href)
const schema = JSON.parse(await readFile(resolve(schemaPath), 'utf8'))
const examples = JSON.parse(await readFile(resolve(fixtureDir, 'examples.json'), 'utf8'))
const boundaries = JSON.parse(await readFile(resolve(fixtureDir, 'boundaries.json'), 'utf8'))
const int64Max = 9223372036854775807n
const decimal = (value, positive) => {
  if (typeof value !== 'string' || !(positive ? /^[1-9][0-9]*$/ : /^(0|[1-9][0-9]*)$/).test(value)) return false
  return BigInt(value) <= int64Max
}

const ajv = new Ajv2020({ allErrors: true, strict: true, strictRequired: false })
ajv.addFormat('uuid', /^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/)
ajv.addFormat('date-time', { type: 'string', validate: (value) => !Number.isNaN(Date.parse(value)) })
ajv.addFormat('int64-decimal', { type: 'string', validate: (value) => decimal(value, false) })
ajv.addFormat('positive-int64-decimal', { type: 'string', validate: (value) => decimal(value, true) })

const schemas = JSON.parse(JSON.stringify(schema.components.schemas).replaceAll('#/components/schemas/', '#/$defs/'))
const rootID = 'https://bombers.invalid/f05'
ajv.addSchema({ $id: rootID, $defs: schemas })

let failures = 0
const hasCompleteSharedPlaces = (result) => {
  for (const participant of result.participants ?? []) {
    const place = participant.place
    if (place === null || place.from === place.to) continue
    const count = result.participants.filter((candidate) => candidate.place?.from === place.from && candidate.place?.to === place.to).length
    if (count !== place.to - place.from + 1) return false
  }
  return true
}
for (const example of examples) {
  const validate = ajv.getSchema(`${rootID}#/$defs/${example.schema}`)
  if (!validate) throw new Error(`missing schema ${example.schema}`)
  const data = JSON.parse(await readFile(resolve(fixtureDir, example.file), 'utf8'))
  const actual = validate(data)
  if (actual !== example.valid) {
    failures++
    console.error(`${example.file}: expected valid=${example.valid}, got ${actual}; ${JSON.stringify(validate.errors)}`)
  }
  if (example.semantic === 'shared_place') {
    const semanticActual = hasCompleteSharedPlaces(data)
    const semanticExpected = example.semantic_valid ?? true
    if (semanticActual !== semanticExpected) {
      failures++
      console.error(`${example.file}: expected shared-place=${semanticExpected}, got ${semanticActual}`)
    }
  }
}

for (const boundary of boundaries) {
  const validate = ajv.getSchema(`${rootID}#/$defs/${boundary.schema}`)
  if (!validate) throw new Error(`missing boundary schema ${boundary.schema}`)
  const actual = validate(boundary.value)
  if (actual !== boundary.valid) {
    failures++
    console.error(`boundary ${boundary.schema}/${boundary.value}: expected valid=${boundary.valid}, got ${actual}; ${JSON.stringify(validate.errors)}`)
  }
}

if (failures !== 0) process.exitCode = 1
console.log(JSON.stringify({ validator: 'ajv-8.20.0', examples: examples.length, boundaries: boundaries.length, failures }))
