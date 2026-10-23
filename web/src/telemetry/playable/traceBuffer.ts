import { policy } from './policy'
import type { IncidentTrace, TraceEvent } from './types'

export type TraceHeader = Pick<IncidentTrace, 'schema_id' | 'policy_id' | 'client_run_id' | 'match_id' | 'server_epoch_id' | 'client_version' | 'server_version'>
type StoredEvent = { event: TraceEvent; bytes: number }
type Capture = { header: TraceHeader; seq: number; at: number; reasons: string[]; until: number; events: StoredEvent[]; bytes: number; dropped: number; partial: boolean }
export type TraceLimits = { beforeMS: number; afterMS: number; intervalMS: number; memoryBytes: number; maxEvents: number; decodedBytes: number }
const defaults: TraceLimits = { beforeMS: policy.traceBeforeMS, afterMS: policy.traceAfterMS, intervalMS: policy.traceIntervalMS, memoryBytes: policy.maxTraceMemoryBytes, maxEvents: policy.maxTraceEvents, decodedBytes: policy.maxTraceDecodedBytes }

/** Runs in the telemetry worker. Event serialization and byte accounting never run in rAF. */
export class TraceBuffer {
  private ring: StoredEvent[] = []
  private bytes = 0
  private active?: Capture
  private nextAllowed = -Infinity
  private sequence = 0
  private dropped = 0
  private encoder = new TextEncoder()
  constructor(private readonly limits: TraceLimits = defaults) {}

  record(event: TraceEvent): IncidentTrace | undefined {
    if (!Number.isFinite(event.at_ms) || event.at_ms < 0) { this.dropped++; return }
    const serialized = JSON.stringify(event, traceReplacer)
    const bytes = this.encoder.encode(serialized).byteLength
    if (bytes > this.limits.decodedBytes / 2) { this.dropped++; return }
    const item = { event, bytes }
    this.ring.push(item); this.bytes += bytes
    const cutoff = event.at_ms - this.limits.beforeMS
    let checkpoint = -1
    for (let i = 0; i < this.ring.length; i++) if (this.ring[i]!.event.kind === 'checkpoint' && this.ring[i]!.event.at_ms <= cutoff) checkpoint = i
    while (checkpoint > 0) { this.shift(); checkpoint-- }
    if (checkpoint < 0) while (this.ring.length > 1 && this.ring[0]!.event.at_ms < cutoff) this.shift()
    while (this.ring.length > this.limits.maxEvents || this.bytes > this.limits.memoryBytes) { this.shift(); this.dropped++ }
    if (this.active) {
      if (event.at_ms <= this.active.until) {
        if (this.active.bytes + bytes + 4096 <= this.limits.decodedBytes && this.active.events.length < this.limits.maxEvents) {
          this.active.events.push(item); this.active.bytes += bytes
        } else { this.active.dropped++; this.active.partial = true }
      }
      if (event.at_ms >= this.active.until) return this.finish()
    }
    return undefined
  }

  noteDropped(count = 1): void { this.dropped += count; if (this.active) { this.active.dropped += count; this.active.partial = true } }

  trigger(header: TraceHeader, atMS: number, reasons: string[]): boolean {
    if (this.active) { this.active.reasons = [...new Set([...this.active.reasons, ...reasons])].slice(0, 8); return false }
    if (atMS < this.nextAllowed) return false
    this.nextAllowed = atMS + this.limits.intervalMS
    this.record({ at_ms: atMS, kind: 'incident', data: reasons })
    let start = 0
    let bytes = this.bytes
    while (start < this.ring.length && bytes + 4096 > this.limits.decodedBytes) { bytes -= this.ring[start++]!.bytes }
    const checkpoint = this.ring.findIndex((item, index) => index >= start && item.event.kind === 'checkpoint')
    if (checkpoint >= 0) { while (start < checkpoint) bytes -= this.ring[start++]!.bytes }
    const events = this.ring.slice(start)
    this.active = { header, seq: ++this.sequence, at: atMS, reasons: [...new Set(reasons)].slice(0, 8), until: atMS + this.limits.afterMS,
      events, bytes, dropped: this.dropped, partial: events.length === 0 || events[0]!.event.at_ms > Math.max(0, atMS - this.limits.beforeMS) || start > 0 }
    this.dropped = 0
    return true
  }

  finish(early = false): IncidentTrace | undefined {
    const active = this.active
    if (!active) return undefined
    this.active = undefined
    const events = active.events.map(item => item.event)
    const startsWithCheckpoint = events[0]?.kind === 'checkpoint'
    return { ...active.header, batch_seq: active.seq, incident: { at_ms: active.at, reasons: active.reasons },
      start_ms: events[0]?.at_ms ?? active.at, end_ms: events.at(-1)?.at_ms ?? active.at,
      dropped_events: active.dropped, replayable: startsWithCheckpoint && active.dropped === 0,
      partial: active.partial || early || active.dropped > 0, events }
  }

  get memoryBytes(): number { return this.bytes + (this.active?.bytes ?? 0) }
  get eventCount(): number { return this.ring.length }
  private shift(): void { const item = this.ring.shift(); if (item) this.bytes -= item.bytes }
}

export function traceReplacer(_key: string, value: unknown): unknown {
  return typeof value === 'bigint' ? { bigint: value.toString() } : value
}
