export type PickupCollections = { capacity: number; range: number; speed: number; health: number; gold: number }
export type PickupTotals = { capacity: number; power_cells: number; speed_milli_cells_per_second: number; healed_health: number; gold: number; collected?: PickupCollections }
export type SpiralState = { starts_at_us: number; active: boolean }
const keys = ['capacity', 'power_cells', 'speed_milli_cells_per_second', 'healed_health', 'gold'] as const
const zero: PickupTotals = { capacity:0, power_cells:0, speed_milli_cells_per_second:0, healed_health:0, gold:0 }
function valid(value?: PickupTotals): value is PickupTotals { return !!value && keys.every(key => Number.isSafeInteger(value[key]) && value[key] >= 0) }

/** Match-local receipt cursor. Snapshot loss coalesces gains; replay never repeats them. */
export class PickupTimeline {
  private match = ''
  private sequence = -1
  private totals?: PickupTotals
  observe(frame: { match_id: string; sequence: number; phase: string; pickup_totals?: PickupTotals }): string | undefined {
    const current = frame.pickup_totals
    if (frame.match_id !== this.match) {
      this.match = frame.match_id; this.sequence = -1; this.totals = undefined
    }
    if (frame.phase === 'countdown') {
      if (this.sequence > 0) return
      this.totals = valid(current) ? { ...current } : { ...zero }
      this.sequence = 0
      return
    }
    if (!Number.isSafeInteger(frame.sequence) || frame.sequence <= this.sequence) return
    this.sequence = frame.sequence
    if (!valid(current)) return
    const previous = this.totals
    if (previous && keys.some(key => current[key] < previous[key])) return
    this.totals = { ...current }
    // A fresh attach/reload takes the current totals as its baseline. The
    // displayed cumulative loot still includes gains before this client joined.
    if (!previous) return
    const parts: string[] = []
    const delta = (key: typeof keys[number]) => current[key] - previous[key]
    if (delta('capacity')) parts.push(`Вместимость +${delta('capacity')}`)
    if (delta('power_cells')) parts.push(`Мощность +${delta('power_cells')}`)
    if (delta('speed_milli_cells_per_second')) parts.push(`Скорость +${delta('speed_milli_cells_per_second') * .04} пикс/с`)
    if (delta('healed_health')) parts.push(`Здоровье +${delta('healed_health')}`)
    if (delta('gold')) parts.push(`Золото +${delta('gold')}`)
    return parts.length ? `Подобрано: ${parts.join(' · ')}` : undefined
  }
}

export function spiralLabel(atUS?: number, spiral?: SpiralState, phase?: string): string {
  if (phase === 'result') return '—'
  if (!spiral || !Number.isSafeInteger(spiral.starts_at_us) || spiral.starts_at_us < 0 || !Number.isSafeInteger(atUS) || atUS! < 0) return '—'
  if (spiral.active) return 'Идёт'
  const seconds = Math.ceil(Math.max(0, spiral.starts_at_us-atUS!) / 1_000_000)
  return `${Math.floor(seconds/60)}:${String(seconds%60).padStart(2,'0')}`
}

// BomberType.getViewSpeed: round(pixelSpeed/5)-19; one cell is 40 pixels.
export function speedRank(milliCells?: number): number | string {
  return milliCells !== undefined && Number.isSafeInteger(milliCells) && milliCells > 0 ? Math.round(milliCells/125)-19 : '—'
}
