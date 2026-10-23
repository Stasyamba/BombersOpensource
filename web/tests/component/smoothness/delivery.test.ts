import { describe, expect, it } from 'vitest'
import { TelemetryDelivery } from '../../../src/telemetry/playable/delivery'
import { emptyQuality } from '../../../src/telemetry/playable/quality'
import { POLICY_ID, SCHEMA_ID, type AggregateWindow } from '../../../src/telemetry/playable/types'
import type { RuntimeCounter } from '../../../src/telemetry/playable/metrics'

const sample = (seq = 1): AggregateWindow => ({ schema_id: SCHEMA_ID, policy_id: POLICY_ID, client_run_id: 'client-run-123456', batch_seq: seq,
  match_id: 'match', server_epoch_id: 'epoch', observed_start_ms: 0, observed_end_ms: 10_000,
  labels: { client_version: 'test', server_version: 'test', device_class: 'desktop', input_kind: 'keyboard', network_class: 'local', frame_mode: '60', role: 'player' },
  aggregate: { quality_start_ms: 0, quality_end_ms: 10_000, quality: { ...emptyQuality(), eligible_ms: 10_000, good_ms: 10_000 }, histograms: [], counters: {}, own_movement_ms: 0, opponent_movement_ms: 0 } })
const response = (state: string, status = 200, headers: Record<string, string> = {}) => new Response(JSON.stringify({ state }), { status, headers })

describe('nonblocking bounded telemetry delivery', () => {
  it('distinguishes a rejected upload from an inaccessible durability receipt', async () => {
    for (const queued of [false, true]) {
      let now = 0, calls = 0
      const counts: string[] = []
      const delivery = new TelemetryDelivery({ base: '', now: () => now, random: () => 0, count: name => counts.push(name),
        fetch: (async () => queued && calls++ === 0 ? response('queued', 202) : response('rejected', 401)) as typeof fetch })
      delivery.enqueue(sample()); await delivery.pump()
      now = 2000; await delivery.pump()
      expect(counts).toContain(queued ? 'telemetry_windows_unknown_total' : 'telemetry_windows_dropped_total')
      expect(counts).not.toContain(queued ? 'telemetry_windows_dropped_total' : 'telemetry_windows_unknown_total')
    }
  })
  it('preserves the browser fetch receiver when using the native transport', async () => {
    const original = globalThis.fetch
    let requests = 0
    globalThis.fetch = async function (this: typeof globalThis) {
      if (this !== globalThis) throw new TypeError('Illegal invocation')
      requests++
      return response('stored')
    }
    try {
      const delivery = new TelemetryDelivery({ base: '', now: () => 0, count: () => {} })
      delivery.enqueue(sample()); await delivery.pump()
      expect(requests).toBe(1)
      expect(delivery.pending.windows).toBe(0)
    } finally { globalThis.fetch = original }
  })

  it('waits for durable receipt after queued and duplicate responses', async () => {
    let now = 0
    const counts: string[] = []
    const urls: string[] = []
    const states = ['queued', 'queued', 'stored']
    const delivery = new TelemetryDelivery({ base: '/c/test', now: () => now, random: () => 0, count: name => counts.push(name),
      fetch: (async input => { urls.push(String(input)); return response(states.shift()!) }) as typeof fetch })
    delivery.enqueue(sample())
    await delivery.pump()
    expect(counts).not.toContain('telemetry_windows_stored_total')
    now = 2000; await delivery.pump()
    expect(delivery.pending.windows).toBe(1)
    now = 10_000; await delivery.pump()
    expect(delivery.pending.windows).toBe(0)
    expect(counts.filter(value => value === 'telemetry_windows_stored_total')).toHaveLength(1)
    expect(urls[1]).toContain('/receipt/client-run-123456/1?kind=aggregate')
  })
  it('probes a receipt after losing the upload response', async () => {
    let now = 0
    let sends = 0
    const urls: string[] = []
    const delivery = new TelemetryDelivery({ base: '', now: () => now, random: () => 0, count: () => {}, fetch: (async input => {
      urls.push(String(input)); if (sends++ === 0) throw new TypeError('network response lost'); return response('stored')
    }) as typeof fetch })
    delivery.enqueue(sample()); await delivery.pump()
    now = 2000; await delivery.pump()
    expect(urls).toHaveLength(2)
    expect(urls[1]).toContain('/receipt/')
    expect(delivery.pending.windows).toBe(0)
  })
  it('bounds the queue and honors Retry-After without a retry storm', async () => {
    let now = 0, requests = 0
    const counts: RuntimeCounter[] = []
    const delivery = new TelemetryDelivery({ base: '', now: () => now, random: () => 0, count: name => counts.push(name),
      fetch: (async () => { requests++; return response('suppressed', 429, { 'Retry-After': '60' }) }) as typeof fetch })
    for (let seq = 1; seq <= 10; seq++) delivery.enqueue(sample(seq))
    expect(delivery.pending.windows).toBe(6)
    expect(counts.filter(name => name === 'telemetry_windows_dropped_total')).toHaveLength(4)
    // Use a single remaining request to make the retry boundary unambiguous.
    delivery.close()
    const limited = new TelemetryDelivery({ base: '', now: () => now, random: () => 0, count: () => {},
      fetch: (async () => { requests++; return response('suppressed', 429, { 'Retry-After': '60' }) }) as typeof fetch })
    limited.enqueue(sample()); await limited.pump(); const first = requests
    now = 59_999; await limited.pump(); expect(requests).toBe(first)
    now = 60_000; await limited.pump(); expect(requests).toBe(first + 1)
  })
  it('keeps one request in flight and expires an undeliverable window', async () => {
    let now = 0, calls = 0
    let resolve: (value: Response) => void = () => {}
    const counts: string[] = []
    const delivery = new TelemetryDelivery({ base: '', now: () => now, count: name => counts.push(name),
      fetch: (async () => { calls++; return new Promise<Response>(done => { resolve = done }) }) as typeof fetch })
    delivery.enqueue(sample())
    const pending = delivery.pump(); await delivery.pump(); expect(calls).toBe(1)
    resolve(response('queued')); await pending
    now = 121_000; await delivery.pump()
    expect(delivery.pending.windows).toBe(0)
    expect(counts).toContain('telemetry_windows_unknown_total')
  })
})
