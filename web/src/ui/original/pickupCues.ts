import type { Snapshot } from '../../network/playableTransport'

type Frame = Pick<Snapshot, 'match_id' | 'server_epoch_id' | 'sequence' | 'at_us' | 'phase' | 'pickup_totals'>
export type PickupCue = 'pickup-upgrade' | 'pickup-heal' | 'pickup-gold'
type Totals = Record<string, number>
const collected = ['capacity', 'range', 'speed', 'health', 'gold'] as const
const gains = ['capacity', 'power_cells', 'speed_milli_cells_per_second', 'healed_health', 'gold'] as const
function valid(value: unknown, keys: readonly string[]): value is Totals {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return false
  const object = value as Totals
  return keys.every(key => Number.isSafeInteger(object[key]) && object[key]! >= 0)
}

/** One bounded personal receipt cursor. No tile/object/health-change inference. */
export class PickupSoundCues {
  private scope = ''
  private sequence = -1
  private atUS = -1
  private phase = ''
  private mode = ''
  private high?: Totals
  private gap = false

  observe(frame: Frame, recipient: string, resuming = false): PickupCue[] {
    const scope = JSON.stringify([recipient, frame.server_epoch_id, frame.match_id])
    const same = this.scope === scope
    if (!Number.isSafeInteger(frame.sequence) || !Number.isSafeInteger(frame.at_us)
      || frame.sequence < 0 || frame.at_us < 0 || !['playing', 'result'].includes(frame.phase)) return []
    if (same && (frame.sequence <= this.sequence || frame.at_us < this.atUS)) return []
    const eligible = same && !resuming && this.phase === 'playing'
    this.scope = scope; this.sequence = frame.sequence; this.atUS = frame.at_us; this.phase = frame.phase
    if (!same) { this.high = undefined; this.mode = ''; this.gap = false }
    const counts = frame.pickup_totals?.collected
    const mode = counts === undefined ? 'legacy-gains' : 'collected'
    const keys = mode === 'collected' ? collected : gains
    const current: unknown = counts === undefined ? frame.pickup_totals : counts
    if (!valid(current, keys)) { this.gap = true; return [] }
    if (!same || this.mode !== mode || !this.high) {
      this.high = Object.fromEntries(keys.map(key => [key, current[key]!]))
      this.mode = mode; this.gap = false
      return []
    }
    const before = this.high
    const backwards = keys.some(key => current[key]! < before[key]!)
    const differences = keys.map(key => Math.max(0, current[key]! - before[key]!))
    // A rollback never lowers the high-water mark; restoring it cannot replay.
    this.high = Object.fromEntries(keys.map(key => [key, Math.max(before[key]!, current[key]!)]))
    const quiet = !eligible || backwards || this.gap
    this.gap = false
    if (quiet) return []
    // Families belong to the client. Several same-family pickups coalesce in
    // one accepted frame, never allocate or queue one voice per object/count.
    const cues: PickupCue[] = []
    if (differences.slice(0, 3).some(value => value > 0)) cues.push('pickup-upgrade')
    if (differences[3]! > 0) cues.push('pickup-heal')
    if (differences[4]! > 0) cues.push('pickup-gold')
    return cues
  }
}
