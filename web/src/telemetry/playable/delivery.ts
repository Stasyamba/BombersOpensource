import { policy } from './policy'
import type { RuntimeCounter } from './metrics'
import type { AggregateWindow, Receipt, TelemetryConfig, TraceCapability, TraceEncoding } from './types'

export type EncodedTrace = { bytes: Uint8Array<ArrayBuffer>; sha256: string; contentEncoding: TraceEncoding; summary: {
  schema_id: string; policy_id: string; client_run_id: string; batch_seq: number; match_id: string;
  server_epoch_id: string; incident: { at_ms: number; reasons: string[] };
  content_encoding: TraceEncoding; wire_bytes: number; wire_sha256: string;
} }
type Item = { kind: 'aggregate' | 'trace'; run: string; seq: number; body?: string; trace?: EncodedTrace; created: number; next: number; attempts: number; queued: boolean }
type Options = { base: string; now: () => number; count: (name: RuntimeCounter, amount?: number) => void; fetch?: typeof fetch; random?: () => number }

/** Bounded queues and one HTTP operation at a time; gameplay never awaits delivery. */
export class TelemetryDelivery {
  private windows: Item[] = []
  private traces: Item[] = []
  private busy = false
  private closed = false
  private request?: AbortController
  private detailsAfter = 0
  private readonly fetcher: typeof fetch
  private readonly random: () => number
  constructor(private readonly options: Options) { this.fetcher = options.fetch ?? fetch.bind(globalThis); this.random = options.random ?? Math.random }

  async config(): Promise<{ config: TelemetryConfig; sentMS: number; receivedMS: number }> {
    const sentMS = this.options.now()
    const response = await this.fetcher(`${this.options.base}/api/telemetry/v1/config`, { credentials: 'same-origin', signal: AbortSignal.timeout(policy.deliveryTimeoutMS) })
    if (!response.ok) throw new Error(`telemetry config ${response.status}`)
    return { config: await response.json() as TelemetryConfig, sentMS, receivedMS: this.options.now() }
  }
  enqueue(window: AggregateWindow): { accepted: boolean; bytes: number; reason?: string } {
    if (this.closed) return { accepted: false, bytes: 0, reason: 'closed' }
    const body = JSON.stringify(window)
    const bytes = new TextEncoder().encode(body).byteLength
    if (bytes > policy.maxAggregateBytes) { this.options.count('telemetry_windows_dropped_total'); return { accepted: false, bytes, reason: 'payload_limit' } }
    if (this.windows.length >= policy.maxPendingWindows) { this.options.count('telemetry_windows_dropped_total'); return { accepted: false, bytes, reason: 'queue_limit' } }
    const now = this.options.now()
    this.windows.push({ kind: 'aggregate', run: window.client_run_id, seq: window.batch_seq, body, created: now, next: now, attempts: 0, queued: false })
    return { accepted: true, bytes }
  }
  enqueueTrace(trace: EncodedTrace): void {
    if (this.closed) return
    if (this.traces.length >= policy.maxPendingTraces || trace.bytes.byteLength > policy.maxTraceBytes) { this.options.count('trace_dropped_total'); return }
    const now = this.options.now()
    this.traces.push({ kind: 'trace', run: trace.summary.client_run_id, seq: trace.summary.batch_seq, trace, created: now, next: now, attempts: 0, queued: false })
  }
  deferDetails(untilMS: number): void { this.detailsAfter = Math.max(this.detailsAfter, untilMS) }
  get pending(): { windows: number; traces: number; busy: boolean } { return { windows: this.windows.length, traces: this.traces.length, busy: this.busy } }

  async pump(): Promise<void> {
    if (this.closed || this.busy) return
    const now = this.options.now()
    for (const queue of [this.windows, this.traces]) {
      for (let i = queue.length - 1; i >= 0; i--) if (now - queue[i]!.created > policy.deliveryExpiryMS) {
        this.drop(queue[i]!, queue[i]!.queued); queue.splice(i, 1)
      }
    }
    const item = this.windows.find(value => value.next <= now) ?? (now >= this.detailsAfter ? this.traces.find(value => value.next <= now) : undefined)
    if (!item) return
    this.busy = true
    this.request = new AbortController()
    const timeout = setTimeout(() => this.request?.abort(), policy.deliveryTimeoutMS)
    try {
      item.attempts++
      const probingReceipt = item.queued
      const response = item.queued ? await this.getReceipt(item) : item.kind === 'aggregate' ? await this.sendWindow(item) : await this.sendTrace(item)
      if (response.status === 429 || response.status === 503) {
        if (!probingReceipt) item.queued = false
        const after = Number(response.headers.get('Retry-After')) * 1000
        this.retry(item, Number.isFinite(after) ? after : 0)
        if (item.kind === 'trace') this.options.count('trace_suppressed_total')
        return
      }
      if (response.status >= 500) { this.retry(item); return }
      if (!response.ok) { this.options.count('telemetry_rejected_total'); this.drop(item, probingReceipt); this.remove(item); return }
      const receipt = await response.json() as Receipt
      if (receipt.state === 'stored') {
        this.options.count(item.kind === 'aggregate' ? 'telemetry_windows_stored_total' : 'trace_stored_total')
        this.remove(item)
      } else if (receipt.state === 'queued' || receipt.state === 'duplicate') {
        item.queued = true
        this.retry(item, receipt.retry_after_ms)
      } else if (receipt.state === 'unknown') {
        // Retrying the identical body is idempotent even if the receiver restarted.
        item.queued = false
        this.retry(item, receipt.retry_after_ms)
      } else { this.drop(item, item.queued); this.remove(item) }
    } catch { if (!this.closed) this.retry(item) }
    finally { clearTimeout(timeout); this.request = undefined; this.busy = false }
  }

  close(): void {
    this.closed = true; this.request?.abort()
    for (const item of [...this.windows, ...this.traces]) this.drop(item, item.queued)
    this.windows = []; this.traces = []
  }
  private init(extra: RequestInit): RequestInit { return { ...extra, credentials: 'same-origin', signal: this.request?.signal } }
  private getReceipt(item: Item): Promise<Response> {
    return this.fetcher(`${this.options.base}/api/telemetry/v1/receipt/${encodeURIComponent(item.run)}/${item.seq}?kind=${item.kind}`, this.init({}))
  }
  private sendWindow(item: Item): Promise<Response> {
    item.queued = true // A lost HTTP response leaves durability unknown; probe the receipt first.
    return this.fetcher(`${this.options.base}/api/telemetry/v1/aggregate`, this.init({ method: 'POST', headers: { 'Content-Type': 'application/json' }, body: item.body }))
  }
  private async sendTrace(item: Item): Promise<Response> {
    const trace = item.trace!
    const response = await this.fetcher(`${this.options.base}/api/telemetry/v1/trace-capability`, this.init({ method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(trace.summary) }))
    if (!response.ok) return response
    const capability = await response.json() as TraceCapability
    if (!capability.capability || trace.bytes.byteLength > capability.max_bytes) throw new Error('trace capability limit')
    item.queued = true
    return this.fetcher(`${this.options.base}/api/telemetry/v1/trace/${encodeURIComponent(capability.capability)}`, this.init({ method: 'PUT', headers: {
      'Content-Type': 'application/json', 'Content-Encoding': trace.contentEncoding, 'X-Bombers-Telemetry-SHA256': trace.sha256,
    }, body: new Blob([trace.bytes]) }))
  }
  private retry(item: Item, afterMS = 0): void {
    if (item.attempts >= policy.maxDeliveryAttempts) { this.drop(item, item.queued); this.remove(item); return }
    this.options.count('telemetry_retries_total')
    item.next = this.options.now() + Math.max(afterMS || 0, 500 * 2 ** item.attempts) * (1 + this.random() * .2)
  }
  private drop(item: Item, uncertain: boolean): void {
    this.options.count(item.kind === 'trace' ? 'trace_dropped_total' : uncertain ? 'telemetry_windows_unknown_total' : 'telemetry_windows_dropped_total')
  }
  private remove(item: Item): void {
    const queue = item.kind === 'aggregate' ? this.windows : this.traces
    const index = queue.indexOf(item)
    if (index >= 0) queue.splice(index, 1)
  }
}
