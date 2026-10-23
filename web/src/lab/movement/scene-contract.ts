export type LabScenePoint = { x: string; y: string; mode?: 'interpolate' | 'extrapolate' | 'hold' | 'recovery' }
export type LabSceneActorRole = 'controller' | 'observer'

export type LabSceneFrame = {
  update_id: string
  actor_role: LabSceneActorRole
  own_predicted: LabScenePoint
  opponent_interpolated: LabScenePoint
}

export type LabSceneRenderedFrame = LabSceneFrame & {
  rendered_own: LabScenePoint
  rendered_opponent: LabScenePoint
}

export type MovementLabScene = {
  canvas: HTMLCanvasElement
  render(frame: LabSceneFrame): LabSceneRenderedFrame
}

export type MovementLabSceneModule = {
  createMovementLabScene(options: {
    mount: HTMLElement
    actor_role: LabSceneActorRole
    coordinate_units_per_cell: string
  }): MovementLabScene
}
