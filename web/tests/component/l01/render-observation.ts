import type { RenderCorrection, RenderObservation, WorldPoint } from '../../../src/telemetry/movement/movementMetrics'

export type CandidateCorrection = {
  mode: RenderCorrection['mode']
  from: WorldPoint
  to: WorldPoint
}

/** Builds the correction polarity used by every L01 render-update observation. */
export function renderCorrectionEvidence(
  candidate: CandidateCorrection | undefined,
  ownership: RenderCorrection['ownership'],
): Pick<RenderObservation, 'authoritativeCorrectionApplied' | 'renderCorrection'> {
  if (!candidate || samePoint(candidate.from, candidate.to)) {
    return { authoritativeCorrectionApplied: false, renderCorrection: undefined }
  }
  return {
    authoritativeCorrectionApplied: true,
    renderCorrection: { ...candidate, ownership },
  }
}

function samePoint(left: WorldPoint, right: WorldPoint): boolean {
  return left.x === right.x && left.y === right.y
}
