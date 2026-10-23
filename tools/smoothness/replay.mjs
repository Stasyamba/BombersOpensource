#!/usr/bin/env node
// Local analysis only: compile repository code and replay bounded JSON, never execute trace content.
import fs from 'node:fs/promises'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { createRequire } from 'node:module'
import { gunzipSync } from 'node:zlib'
import { execFileSync } from 'node:child_process'
import { build } from '../../web/node_modules/esbuild/lib/main.js'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')
const option = name => { const index = process.argv.indexOf(name); return index >= 0 ? process.argv[index + 1] : undefined }
const input = option('--trace')
if (!input) throw new Error('usage: node tools/smoothness/replay.mjs --trace <payload-or-json> [--output report.json]')
const raw = await fs.readFile(input)
if (raw.byteLength > 256 * 1024) throw new Error('trace input exceeds the decoded bound')
const decoded = raw[0] === 0x1f && raw[1] === 0x8b ? gunzipSync(raw, { maxOutputLength: 256 * 1024 }) : raw
const trace = JSON.parse(decoded.toString(), (_key, value) => {
  if (value && typeof value === 'object' && Object.keys(value).length === 1 && typeof value.bigint === 'string') {
    if (!/^-?\d{1,16}$/.test(value.bigint)) throw new Error('invalid checkpoint integer')
    return BigInt(value.bigint)
  }
  return value
})
if (trace.schema_id !== 'bombers.smoothness.v1' || !Array.isArray(trace.events) || trace.events.length > 2000) throw new Error('unsupported trace schema/size')
const checkpointIndex = trace.events.findIndex(event => event.kind === 'checkpoint')
if (checkpointIndex < 0) throw new Error('no checkpoint: inspect this partial trace without claiming an exact replay')
const checkpoint = trace.events[checkpointIndex].data.runtime ?? trace.events[checkpointIndex].data
if (checkpoint.version !== 1 || checkpoint.ownName !== 'p0') throw new Error('unsupported checkpoint schema')
function validateFrame(frame) {
  if (!frame || !Array.isArray(frame.tiles) || frame.tiles.length > 187 || !Array.isArray(frame.players) || frame.players.length > 4 || !Array.isArray(frame.bombs) || frame.bombs.length > 187) throw new Error('invalid frame dimensions')
  for (const tile of [...frame.tiles, ...frame.bombs]) if (!Number.isInteger(tile.x) || !Number.isInteger(tile.y) || tile.x < 0 || tile.x > 16 || tile.y < 0 || tile.y > 10) throw new Error('invalid grid coordinate')
  for (const player of frame.players) if (!Number.isFinite(player.x) || !Number.isFinite(player.y) || !Number.isSafeInteger(player.speed) || player.speed < 0 || player.speed > 100_000 || !Array.isArray(player.held) || player.held.length > 2 || (player.path?.length ?? 0) > 64) throw new Error('invalid player state')
}
validateFrame(checkpoint.lastFrame)
if (checkpoint.confirmedFrame) validateFrame(checkpoint.confirmedFrame)
if ((checkpoint.prediction?.pendingInputs?.length ?? 0) > 64) throw new Error('pending-input limit')
for (const [, buffer] of checkpoint.opponents ?? []) {
  if (buffer.snapshots.length > 32 || buffer.config.maxSnapshots !== 32) throw new Error('snapshot limit')
  for (const snapshot of buffer.snapshots) if (snapshot.path.length > 64) throw new Error('path limit')
}
const directory = await fs.mkdtemp(path.join(os.tmpdir(), 'bombers-replay-'))
try {
  const modulePath = path.join(directory, 'runtime.cjs')
  await build({ entryPoints: [path.join(root, 'web/src/game/runtime/playableMotion.ts')], bundle: true, platform: 'node', format: 'cjs', target: 'es2022', outfile: modulePath, logLevel: 'silent' })
  const { PlayableMotionRuntime } = createRequire(import.meta.url)(modulePath)
  let runtime = new PlayableMotionRuntime('p0', () => {})
  const fields = ['matchID', 'latestAtUS', 'latestWallMS', 'nextCursor', 'renderedAtUS', 'generation', 'renderID', 'topologyVersion',
    'confirmedTopologyVersion', 'prediction', 'rawError', 'lastFrame', 'confirmedFrame', 'committedGeneration']
  for (const field of fields) if (checkpoint[field] !== undefined) runtime[field] = checkpoint[field]
  runtime.opponents = new Map(checkpoint.opponents)
  runtime.opponentLast = new Map(checkpoint.opponentLast)
  if (checkpoint.committedReference) {
    validateFrame(checkpoint.committedReference.frame)
    runtime.committedReference = { ...checkpoint.committedReference, opponents: new Map(checkpoint.committedReference.opponents) }
  }
  let frame = checkpoint.lastFrame
  const pendingRenders = new Map()
  const examples = []
  let frames = 0, cursorErrors = 0, modelMismatches = 0, missingRenders = 0, maximumErrorUnits = 0
  let previousMS = trace.events[checkpointIndex].at_ms
  for (const event of trace.events.slice(checkpointIndex + 1)) {
    if (!Number.isFinite(event.at_ms) || event.at_ms < previousMS || event.at_ms - trace.start_ms > 60_000) throw new Error('invalid event order/duration')
    previousMS = event.at_ms
    const data = event.data
    if (event.kind === 'snapshot') {
      frame = { ...frame, sequence: data.sequence, atUS: data.at_us, server_epoch_id: data.server_epoch_id, produced_at_ms: data.produced_at_ms,
        tiles: data.tiles ? data.tiles.map(([x, y, kind]) => ({ x, y, kind })) : frame.tiles,
        bombs: data.bombs ? data.bombs.map(([x, y]) => ({ x, y })) : frame.bombs,
        players: data.players.map(([actor, x, y, speed, cursor, held, alive, carry, segments, complete, appliedCursor, appliedAtUS]) => ({
          name: `p${actor}`, x, y, speed, cursor, held, alive, carry, path_complete: complete, applied_cursor: appliedCursor, applied_at_us: appliedAtUS,
          path: segments?.map(([from_us, to_us, from_x, from_y, to_x, to_y]) => ({ from_us, to_us, from_x, from_y, to_x, to_y })),
        })) }
      validateFrame(frame)
      const rendered = runtime.ingest(frame, event.at_ms)
      pendingRenders.set(rendered.id, rendered)
    } else if (event.kind === 'input') {
      const [cursor, direction, pressed] = data
      const result = runtime.input({ direction, pressed }, frame, event.at_ms)
      if (result?.cursor !== cursor) cursorErrors++
    } else if (event.kind === 'render' && data.stage === 'model') {
      const rendered = runtime.render(frame, event.at_ms)
      if (rendered.id !== data.id) { modelMismatches++; if (examples.length < 6) examples.push({ kind: 'model_id', at_ms: event.at_ms, actual: rendered.id, expected: data.id }) }
      pendingRenders.set(data.id, rendered)
    } else if (event.kind === 'render' && data.stage === 'commit') {
      let rendered = pendingRenders.get(data.id)
      if (!rendered && frames === 0 && data.id === checkpoint.renderID) {
        runtime.renderID = data.id - 1
        rendered = runtime.render(frame, data.model_at_ms)
      }
      if (!rendered) { missingRenders++; if (examples.length < 6) examples.push({ kind: 'missing_render', at_ms: event.at_ms, id: data.id, pending: [...pendingRenders.keys()] }); continue }
      for (const [actor, x, y] of data.actors) {
        const point = actor === 0 ? rendered.own : rendered.opponents.get(`p${actor}`)
        if (!point) { modelMismatches++; continue }
        const error = Math.hypot(Math.round(point.x * 40000) - x, Math.round(point.y * 40000) - y)
        maximumErrorUnits = Math.max(maximumErrorUnits, error)
        if (error > 1) { modelMismatches++; if (examples.length < 6) examples.push({ kind: 'position', at_ms: event.at_ms, actor, actual: [Math.round(point.x*40000), Math.round(point.y*40000)], expected: [x,y] }) }
      }
      runtime.commit(rendered); frames++
      for (const id of pendingRenders.keys()) if (id <= data.id) pendingRenders.delete(id)
    } else if (event.kind === 'lifecycle' && data[0] === 'connection' && data[1] === false) {
      runtime = new PlayableMotionRuntime('p0', () => {}); pendingRenders.clear()
    }
    while (pendingRenders.size > 16) pendingRenders.delete(pendingRenders.keys().next().value)
  }
  const partial = !trace.replayable || trace.dropped_events > 0 || frames === 0 || missingRenders > 0
  const result = { status: partial ? 'PARTIAL' : cursorErrors || modelMismatches ? 'MISMATCH' : 'MATCH', frames_checked: frames,
    cursor_errors: cursorErrors, model_mismatches: modelMismatches, missing_renders: missingRenders, maximum_position_error_units: maximumErrorUnits,
    examples, capture_window_partial: trace.partial, recorded_client_version: trace.client_version, runtime_revision: execFileSync('git', ['rev-parse', 'HEAD'], { cwd: root, encoding: 'utf8' }).trim(),
    limitations: ['Checks current runtime against recorded model coordinates; it does not reconstruct physical display frames or prove an SLO.',
                  'A later fix can intentionally change model coordinates; review MISMATCH with its source versions.'] }
  if (option('--output')) await fs.writeFile(option('--output'), JSON.stringify(result, null, 2)+'\n', { flag: 'wx' })
  process.stdout.write(JSON.stringify(result, null, 2)+'\n')
  if (result.status !== 'MATCH') process.exitCode = 2
} finally { await fs.rm(directory, { recursive: true, force: true }) }
