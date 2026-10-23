export type ClockSample = { epoch: string; sentMS: number; receivedMS: number; serverMS: number }
export type AgeEstimate = { estimateMS: number; uncertaintyMS: number; lowerMS: number; upperMS: number }

/** Bounded offset from a round-trip sample, never an assertion that one-way delay is RTT/2. */
export class ServerClock {
  private sample?: ClockSample
  update(value: ClockSample): boolean {
    if (![value.sentMS, value.receivedMS, value.serverMS].every(Number.isFinite) || value.receivedMS < value.sentMS || !value.epoch) return false
    const previous = this.sample
    if (!previous || previous.epoch !== value.epoch || value.receivedMS - previous.receivedMS > 30_000 || value.receivedMS - value.sentMS <= previous.receivedMS - previous.sentMS) this.sample = value
    return true
  }
  age(epoch: string, producedMS: number, nowMS: number, renderDelayMS = 0): AgeEstimate | undefined {
    const sample = this.sample
    if (!sample || sample.epoch !== epoch || !Number.isFinite(producedMS) || nowMS < sample.receivedMS || nowMS - sample.receivedMS > 60_000) return undefined
    const midpoint = (sample.sentMS + sample.receivedMS) / 2
    const estimateMS = nowMS + sample.serverMS - midpoint - producedMS + renderDelayMS
    // Drift allowance grows at 100 ppm. Large/negative uncertainty remains explicit.
    const uncertaintyMS = (sample.receivedMS - sample.sentMS) / 2 + (nowMS - sample.receivedMS) * .0001 + 1
    if (estimateMS + uncertaintyMS < 0) return undefined
    return { estimateMS: Math.max(0, estimateMS), uncertaintyMS, lowerMS: Math.max(0, estimateMS - uncertaintyMS), upperMS: Math.max(0, estimateMS + uncertaintyMS) }
  }
  get rttMS(): number | undefined { return this.sample && this.sample.receivedMS - this.sample.sentMS }
  snapshot(): ClockSample | undefined { return this.sample && { ...this.sample } }
  reset(): void { this.sample = undefined }
}
