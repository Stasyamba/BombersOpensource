import { TraceBuffer, traceReplacer, type TraceHeader } from './traceBuffer'
import { policy } from './policy'
import type { IncidentTrace, TraceEvent } from './types'

type Message = { id: number; dropped: number } & (
  | { kind: 'event'; event: TraceEvent }
  | { kind: 'trigger'; header: TraceHeader; atMS: number; reasons: string[] }
  | { kind: 'finish' }
)
const buffer = new TraceBuffer()
let droppedBeforeWorker = 0
let encoding = false

self.onmessage = (event: MessageEvent<Message>) => {
  const message = event.data
  if (message.dropped > droppedBeforeWorker) buffer.noteDropped(message.dropped - droppedBeforeWorker)
  droppedBeforeWorker = message.dropped
  let trace: IncidentTrace | undefined
  if (message.kind === 'event') trace = buffer.record(message.event)
  else if (message.kind === 'trigger') self.postMessage({ kind: 'selected', selected: buffer.trigger(message.header, message.atMS, message.reasons) })
  else trace = buffer.finish(true)
  self.postMessage({ kind: 'ack', id: message.id })
  if (trace) void encode(trace)
}

async function encode(trace: IncidentTrace): Promise<void> {
  if (encoding) { self.postMessage({ kind: 'dropped' }); return }
  encoding = true
  try {
    const raw = new TextEncoder().encode(JSON.stringify(trace, traceReplacer))
    if (raw.byteLength > policy.maxTraceDecodedBytes) throw new Error('trace decoded limit')
    const canCompress = typeof CompressionStream !== 'undefined'
    const contentEncoding = canCompress ? 'gzip' : 'identity'
    const bytes = canCompress
      ? new Uint8Array(await new Response(new Blob([raw]).stream().pipeThrough(new CompressionStream('gzip'))).arrayBuffer())
      : raw
    if (bytes.byteLength > policy.maxTraceBytes) throw new Error('trace wire limit')
    const hash = new Uint8Array(await crypto.subtle.digest('SHA-256', bytes))
    const sha256 = Array.from(hash, byte => byte.toString(16).padStart(2, '0')).join('')
    self.postMessage({ kind: 'trace', bytes, sha256, contentEncoding, summary: { schema_id: trace.schema_id, policy_id: trace.policy_id,
      client_run_id: trace.client_run_id, batch_seq: trace.batch_seq, match_id: trace.match_id, server_epoch_id: trace.server_epoch_id,
      incident: trace.incident, content_encoding: contentEncoding, wire_bytes: bytes.byteLength, wire_sha256: sha256 } })
  } catch { self.postMessage({ kind: 'dropped' }) }
  finally { encoding = false }
}
