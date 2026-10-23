import { QUALITY_REASONS, type QualityReason, type QualityTotals } from './types'

export function emptyQuality(): QualityTotals {
  return { good_ms: 0, bad_ms: 0, unknown_ms: 0, eligible_ms: 0, hidden_ms: 0,
    reason_counts: Object.fromEntries(QUALITY_REASONS.map(reason => [reason, 0])) as Record<QualityReason, number> }
}

type Slot = { eligible: number; hidden: number; unknown: boolean; reasons: Set<QualityReason> }
export type QualityState = { eligible: boolean; known: boolean; reasons?: readonly QualityReason[] }

/** One-second bins, weighted by eligible exposure; work stays bounded after long pauses. */
export class QualityTimeline {
  private at: number
  private slot: Slot = { eligible: 0, hidden: 0, unknown: false, reasons: new Set() }
  private closedAt: number
  private totals = emptyQuality()
  constructor(startMS: number) { this.at = startMS; this.closedAt = startMS }

  get completedThroughMS(): number { return this.closedAt }

  advance(toMS: number, state: QualityState): void {
    if (!Number.isFinite(toMS) || toMS < this.at) return
    const nextBoundary = (Math.floor(this.at / 1000) + 1) * 1000
    const firstEnd = Math.min(toMS, nextBoundary)
    this.part(firstEnd - this.at, state)
    this.at = firstEnd
    if (firstEnd === nextBoundary) this.closeSlot()
    const whole = Math.floor((toMS - this.at) / 1000)
    if (whole > 0) {
      if (state.eligible) {
        const duration = whole * 1000
        this.totals.eligible_ms += duration
        if (state.reasons?.length) {
          this.totals.bad_ms += duration
          for (const reason of new Set(state.reasons)) this.totals.reason_counts[reason] += whole
        } else if (!state.known) this.totals.unknown_ms += duration
        else this.totals.good_ms += duration
      } else this.totals.hidden_ms += whole * 1000
      this.at += whole * 1000
      this.closedAt = this.at
    }
    this.part(toMS - this.at, state)
    this.at = toMS
  }

  /** Marks the current interval; multiple detectors share one bad second. */
  incident(reasons: readonly QualityReason[]): void {
    for (const reason of reasons) this.slot.reasons.add(reason)
  }

  unknown(): void { this.slot.unknown = true }

  take(): QualityTotals {
    const result = this.totals
    this.totals = emptyQuality()
    return result
  }

  finish(): QualityTotals {
    this.closeSlot()
    return this.take()
  }

  private part(duration: number, state: QualityState): void {
    if (duration <= 0) return
    if (!state.eligible) { this.slot.hidden += duration; return }
    this.slot.eligible += duration
    this.slot.unknown ||= !state.known
    for (const reason of state.reasons ?? []) this.slot.reasons.add(reason)
  }

  private closeSlot(): void {
    this.totals.eligible_ms += this.slot.eligible
    this.totals.hidden_ms += this.slot.hidden
    if (this.slot.reasons.size && this.slot.eligible > 0) {
      this.totals.bad_ms += this.slot.eligible
      for (const reason of this.slot.reasons) this.totals.reason_counts[reason]++
    } else if (this.slot.unknown) this.totals.unknown_ms += this.slot.eligible
    else this.totals.good_ms += this.slot.eligible
    this.slot = { eligible: 0, hidden: 0, unknown: false, reasons: new Set() }
    this.closedAt = this.at
  }
}
