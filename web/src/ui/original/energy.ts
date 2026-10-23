export type EnergyRecovery = {
  free_cap: number; reserved_units: number; available_units: number; refill_interval_ms: number;
  next_unit_in_ms: number | null; enough_for_entry_in_ms: number;
}

/** Display-only countdown. A zero deadline is never a credit or readiness signal. */
export function remainingEnergyMS(milliseconds: number | null, elapsedMS: number): number | null {
  return milliseconds === null ? null : Math.max(0, milliseconds - Math.max(0, elapsedMS))
}
export function energyDuration(milliseconds: number): string {
  const seconds = Math.max(0, Math.ceil(milliseconds / 1000))
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`
}
