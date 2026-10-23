import type { RuntimeCounter } from './metrics'
import type { EncodedTrace } from './delivery'
import type { TraceHeader } from './traceBuffer'
import type { TraceEvent } from './types'

type Command = { kind: 'event'; event: TraceEvent } | { kind: 'trigger'; header: TraceHeader; atMS: number; reasons: string[] } | { kind: 'finish' }
/** Credits bound even the otherwise unbounded browser→worker message queue. */
export class TraceWorker {
  private worker?: Worker
  private pending = new Set<number>()
  private id = 0
  private dropped = 0
  constructor(private readonly count: (name: RuntimeCounter, amount?: number) => void, onTrace: (trace: EncodedTrace) => void) {
    try {
      this.worker = new Worker(new URL('./encode.worker.ts', import.meta.url), { type: 'module' })
      this.worker.onmessage = event => {
        const value = event.data
        if (value.kind === 'ack') this.pending.delete(value.id)
        else if (value.kind === 'selected') count(value.selected ? 'trace_selected_total' : 'trace_suppressed_total')
        else if (value.kind === 'dropped') count('trace_dropped_total')
        else if (value.kind === 'trace') onTrace(value as EncodedTrace)
      }
      this.worker.onerror = () => { count('trace_dropped_total'); this.close() }
    } catch { count('trace_dropped_total') }
  }
  record(event: TraceEvent): void { this.send({ kind: 'event', event }) }
  trigger(header: TraceHeader, atMS: number, reasons: string[]): void {
    this.count('trace_eligible_total')
    if (!this.send({ kind: 'trigger', header, atMS, reasons })) this.count('trace_suppressed_total')
  }
  finish(): void { this.send({ kind: 'finish' }) }
  close(): void { this.worker?.terminate(); this.worker = undefined; this.pending.clear() }
  private send(command: Command): boolean {
    if (!this.worker || this.pending.size >= 8) { this.dropped++; this.count('trace_events_dropped_total'); return false }
    const id = ++this.id
    this.pending.add(id)
    try { this.worker.postMessage({ ...command, id, dropped: this.dropped }); return true }
    catch { this.pending.delete(id); this.dropped++; this.count('trace_events_dropped_total'); return false }
  }
}
