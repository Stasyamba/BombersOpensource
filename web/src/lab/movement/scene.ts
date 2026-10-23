import type {
  LabSceneFrame,
  LabScenePoint,
  LabSceneRenderedFrame,
  MovementLabScene,
} from './scene-contract'

const WIDTH = 240
const HEIGHT = 180
const CELL_PX = 48
const PADDING_X = 48
const PADDING_Y = 18

export function createMovementLabScene(options: {
  mount: HTMLElement
  actor_role: 'controller' | 'observer'
  coordinate_units_per_cell: string
}): MovementLabScene {
  const unitsPerCell = decimal(options.coordinate_units_per_cell)
  if (unitsPerCell <= 0n) throw new Error('coordinate_units_per_cell must be positive')

  const canvas = document.createElement('canvas')
  canvas.width = WIDTH
  canvas.height = HEIGHT
  canvas.dataset.testid = 'l01-movement-scene'
  canvas.setAttribute('aria-label', `L01 ${options.actor_role} movement scene`)
  options.mount.replaceChildren(canvas)

  const context = canvas.getContext('2d')
  if (!context) throw new Error('2D canvas context is unavailable')
	let opponentMode: LabScenePoint['mode']

  const render = (frame: LabSceneFrame): LabSceneRenderedFrame => {
    if (frame.actor_role !== options.actor_role) throw new Error('scene actor role changed')
    const own = point(frame.own_predicted)
    const opponent = point(frame.opponent_interpolated)

    paintMap(context)
    paintActor(context, own, unitsPerCell, '#ffca58', -5, 'own')
    paintActor(context, opponent, unitsPerCell, '#4ed7c8', 5, 'opponent')
	const requestedMode = frame.update_id.match(/-(interpolate|extrapolate|hold)$/)?.[1]
	if (requestedMode === 'interpolate' || requestedMode === 'extrapolate' || requestedMode === 'hold') opponentMode = requestedMode

    return {
      ...frame,
      own_predicted: { ...frame.own_predicted },
      opponent_interpolated: { ...frame.opponent_interpolated },
      rendered_own: { ...frame.own_predicted },
      rendered_opponent: { ...frame.opponent_interpolated, ...(opponentMode ? { mode: opponentMode } : {}) },
    }
  }

  render({
    update_id: 'scene-initial-paint',
    actor_role: options.actor_role,
    own_predicted: { x: '0', y: '0' },
    opponent_interpolated: { x: '0', y: '0' },
  })

  return { canvas, render }
}

function paintMap(context: CanvasRenderingContext2D): void {
  context.fillStyle = '#111a28'
  context.fillRect(0, 0, WIDTH, HEIGHT)
  context.fillStyle = '#1d2b3c'
  context.fillRect(PADDING_X, PADDING_Y, CELL_PX * 3, CELL_PX * 3)

  context.strokeStyle = '#476078'
  context.lineWidth = 1
  for (let cell = 0; cell <= 3; cell += 1) {
    context.beginPath()
    context.moveTo(PADDING_X + cell * CELL_PX, PADDING_Y)
    context.lineTo(PADDING_X + cell * CELL_PX, PADDING_Y + CELL_PX * 3)
    context.stroke()
    context.beginPath()
    context.moveTo(PADDING_X, PADDING_Y + cell * CELL_PX)
    context.lineTo(PADDING_X + CELL_PX * 3, PADDING_Y + cell * CELL_PX)
    context.stroke()
  }

  context.fillStyle = '#7a4050'
  context.fillRect(PADDING_X + CELL_PX * 2 + 4, PADDING_Y + 4, CELL_PX - 8, CELL_PX - 8)
}

function paintActor(
  context: CanvasRenderingContext2D,
  actor: { x: bigint; y: bigint },
  unitsPerCell: bigint,
  color: string,
  offset: number,
  label: string,
): void {
  const x = PADDING_X + Number(actor.x) / Number(unitsPerCell) * CELL_PX + CELL_PX / 2 + offset
  const y = PADDING_Y + Number(actor.y) / Number(unitsPerCell) * CELL_PX + CELL_PX / 2 - offset
  context.beginPath()
  context.arc(x, y, 8, 0, Math.PI * 2)
  context.fillStyle = color
  context.fill()
  context.strokeStyle = '#07111c'
  context.lineWidth = 2
  context.stroke()
  context.fillStyle = '#f4f7fb'
  context.font = '10px system-ui, sans-serif'
  context.fillText(label, x - 15, y + 21)
}

function point(value: LabScenePoint): { x: bigint; y: bigint } {
  return { x: decimal(value.x), y: decimal(value.y) }
}

function decimal(value: string): bigint {
  if (!/^(0|-?[1-9][0-9]*)$/.test(value)) throw new Error(`non-canonical coordinate ${value}`)
  return BigInt(value)
}
