export type Direction = 'up' | 'down' | 'left' | 'right'

export type InputAction = 'bomb' | 'item' | 'next-item'

export type InputBindingTargets = {
  controls: HTMLElement
  keyboard: Window
  lifecycle: Window
  visibility: Document
}

export type InputControlsOptions = {
  onAction: (action: InputAction) => void
  onDirectionChange: (direction: Direction | null) => void
  targets: InputBindingTargets
}

const keyboardDirections: Readonly<Record<string, Direction>> = {
  ArrowDown: 'down',
  ArrowLeft: 'left',
  ArrowRight: 'right',
  ArrowUp: 'up',
  KeyA: 'left',
  KeyD: 'right',
  KeyS: 'down',
  KeyW: 'up',
}

const keyboardActions: Readonly<Record<string, InputAction>> = {
  KeyX: 'item',
  KeyZ: 'next-item',
  Space: 'bomb',
}

const directions = new Set<Direction>(['up', 'down', 'left', 'right'])
const actions = new Set<InputAction>(['bomb', 'item', 'next-item'])

type DirectionHold = {
  source: string
  direction: Direction
}

type PointerControl = {
  element: HTMLElement
  source: string
}

/** Turns browser events into player intentions without owning the game world. */
export class InputControls {
  private readonly onAction: (action: InputAction) => void
  private readonly onDirectionChange: (direction: Direction | null) => void
  private readonly targets: InputBindingTargets
  private readonly actionPointers = new Map<number, PointerControl>()
  private readonly directionPointers = new Map<number, PointerControl>()
  private readonly pressedActions = new Set<string>()
  private directionHolds: DirectionHold[] = []
  private disposed = false

  constructor(options: InputControlsOptions) {
    this.onAction = options.onAction
    this.onDirectionChange = options.onDirectionChange
    this.targets = options.targets

    this.targets.keyboard.addEventListener('keydown', this.handleKeyDown)
    this.targets.keyboard.addEventListener('keyup', this.handleKeyUp)
    this.targets.controls.addEventListener('pointerdown', this.handlePointerDown)
    this.targets.controls.addEventListener('pointermove', this.handlePointerMove)
    this.targets.controls.addEventListener('pointerup', this.handlePointerEnd)
    this.targets.controls.addEventListener('pointercancel', this.handlePointerEnd)
    this.targets.lifecycle.addEventListener('blur', this.handleBlur)
    this.targets.lifecycle.addEventListener('resize', this.handleResize)
    this.targets.lifecycle.addEventListener('orientationchange', this.handleResize)
    this.targets.visibility.addEventListener('focusin', this.handleFocusIn)
    this.targets.visibility.addEventListener('visibilitychange', this.handleVisibilityChange)
  }

  dispose() {
    if (this.disposed) {
      return
    }

    this.disposed = true
    this.removeListeners()
    const wasMoving = this.effectiveDirection()
    this.releaseAllPointers()
    this.directionHolds = []
    this.pressedActions.clear()
    if (wasMoving !== null) {
      this.onDirectionChange(null)
    }
  }

  private readonly handleKeyDown = (event: KeyboardEvent) => {
    if (this.disposed || this.hasEditableFocus()) {
      return
    }

    const direction = keyboardDirections[event.code]
    if (direction !== undefined) {
      event.preventDefault()
      this.addDirectionHold(`key:${event.code}`, direction)
      return
    }

    const action = keyboardActions[event.code]
    if (action === undefined) {
      return
    }

    event.preventDefault()
    if (event.repeat || this.pressedActions.has(event.code)) {
      return
    }
    this.pressedActions.add(event.code)
    this.onAction(action)
  }

  private readonly handleKeyUp = (event: KeyboardEvent) => {
    if (this.disposed || this.hasEditableFocus()) {
      return
    }

    if (keyboardDirections[event.code] !== undefined) {
      event.preventDefault()
      this.removeDirectionHold(`key:${event.code}`)
      return
    }

    if (keyboardActions[event.code] !== undefined) {
      event.preventDefault()
      this.pressedActions.delete(event.code)
    }
  }

  private readonly handlePointerDown = (event: PointerEvent) => {
    if (this.disposed) {
      return
    }

    const control = this.controlFromEventTarget(event.target)
    if (control === null) {
      return
    }

    const direction = this.directionOf(control)
    if (direction !== null) {
      if (this.directionPointers.has(event.pointerId)) {
        return
      }
      event.preventDefault()
      const source = `pointer:${event.pointerId}`
      this.directionPointers.set(event.pointerId, { element: control, source })
      control.setPointerCapture(event.pointerId)
      this.addDirectionHold(source, direction)
      return
    }

    const action = this.actionOf(control)
    if (action === null || this.actionPointers.has(event.pointerId)) {
      return
    }
    event.preventDefault()
    this.actionPointers.set(event.pointerId, { element: control, source: `pointer:${event.pointerId}` })
    control.setPointerCapture(event.pointerId)
    this.onAction(action)
  }

  private readonly handlePointerMove = (event: PointerEvent) => {
    if (this.disposed) {
      return
    }

    const activePointer = this.directionPointers.get(event.pointerId)
    if (activePointer === undefined) {
      return
    }

    const direction = this.directionAt(event.clientX, event.clientY)
    if (direction !== null) {
      this.changeDirectionHold(activePointer.source, direction)
    }
  }

  private readonly handlePointerEnd = (event: PointerEvent) => {
    if (this.disposed) {
      return
    }

    const directionPointer = this.directionPointers.get(event.pointerId)
    if (directionPointer !== undefined) {
      this.directionPointers.delete(event.pointerId)
      this.releasePointer(directionPointer.element, event.pointerId)
      this.removeDirectionHold(directionPointer.source)
      return
    }

    const actionPointer = this.actionPointers.get(event.pointerId)
    if (actionPointer !== undefined) {
      this.actionPointers.delete(event.pointerId)
      this.releasePointer(actionPointer.element, event.pointerId)
    }
  }

  private readonly handleBlur = () => {
    this.clearLocalInput()
  }

  private readonly handleResize = () => {
    this.clearLocalInput()
  }

  private readonly handleFocusIn = (event: FocusEvent) => {
    if (this.isEditableElement(event.target)) {
      this.clearLocalInput()
    }
  }

  private readonly handleVisibilityChange = () => {
    if (this.targets.visibility.visibilityState === 'hidden') {
      this.clearLocalInput()
    }
  }

  private addDirectionHold(source: string, direction: Direction) {
    if (this.directionHolds.some((hold) => hold.source === source) || this.directionHolds.length === 2) {
      return
    }

    const before = this.effectiveDirection()
    this.directionHolds.push({ source, direction })
    this.publishDirectionChange(before)
  }

  private changeDirectionHold(source: string, direction: Direction) {
    const hold = this.directionHolds.find((candidate) => candidate.source === source)
    if (hold === undefined || hold.direction === direction) {
      return
    }

    const before = this.effectiveDirection()
    hold.direction = direction
    this.publishDirectionChange(before)
  }

  private removeDirectionHold(source: string) {
    const index = this.directionHolds.findIndex((hold) => hold.source === source)
    if (index === -1) {
      return
    }

    const before = this.effectiveDirection()
    this.directionHolds.splice(index, 1)
    this.publishDirectionChange(before)
  }

  private clearLocalInput() {
    if (this.disposed) {
      return
    }

    const before = this.effectiveDirection()
    this.releaseAllPointers()
    this.directionHolds = []
    this.pressedActions.clear()
    this.publishDirectionChange(before)
  }

  private releaseAllPointers() {
    for (const [pointerId, pointer] of this.directionPointers) {
      this.releasePointer(pointer.element, pointerId)
    }
    for (const [pointerId, pointer] of this.actionPointers) {
      this.releasePointer(pointer.element, pointerId)
    }
    this.directionPointers.clear()
    this.actionPointers.clear()
  }

  private releasePointer(element: HTMLElement, pointerId: number) {
    if (element.hasPointerCapture(pointerId)) {
      element.releasePointerCapture(pointerId)
    }
  }

  private effectiveDirection(): Direction | null {
    return this.directionHolds.at(-1)?.direction ?? null
  }

  private publishDirectionChange(before: Direction | null) {
    const after = this.effectiveDirection()
    if (before !== after) {
      this.onDirectionChange(after)
    }
  }

  private hasEditableFocus() {
    return this.isEditableElement(this.targets.visibility.activeElement)
  }

  private isEditableElement(target: EventTarget | null) {
    return target instanceof HTMLInputElement
      || target instanceof HTMLTextAreaElement
      || (target instanceof HTMLElement && target.isContentEditable)
  }

  private controlFromEventTarget(target: EventTarget | null) {
    if (!(target instanceof Element)) {
      return null
    }

    const control = target.closest<HTMLElement>('[data-input-direction], [data-input-action]')
    return control !== null && this.targets.controls.contains(control) ? control : null
  }

  private directionAt(clientX: number, clientY: number) {
    const target = this.targets.visibility.elementFromPoint(clientX, clientY)
    const control = this.controlFromEventTarget(target)
    return control === null ? null : this.directionOf(control)
  }

  private directionOf(element: HTMLElement): Direction | null {
    const direction = element.dataset.inputDirection
    return direction !== undefined && directions.has(direction as Direction) ? direction as Direction : null
  }

  private actionOf(element: HTMLElement): InputAction | null {
    const action = element.dataset.inputAction
    return action !== undefined && actions.has(action as InputAction) ? action as InputAction : null
  }

  private removeListeners() {
    this.targets.keyboard.removeEventListener('keydown', this.handleKeyDown)
    this.targets.keyboard.removeEventListener('keyup', this.handleKeyUp)
    this.targets.controls.removeEventListener('pointerdown', this.handlePointerDown)
    this.targets.controls.removeEventListener('pointermove', this.handlePointerMove)
    this.targets.controls.removeEventListener('pointerup', this.handlePointerEnd)
    this.targets.controls.removeEventListener('pointercancel', this.handlePointerEnd)
    this.targets.lifecycle.removeEventListener('blur', this.handleBlur)
    this.targets.lifecycle.removeEventListener('resize', this.handleResize)
    this.targets.lifecycle.removeEventListener('orientationchange', this.handleResize)
    this.targets.visibility.removeEventListener('focusin', this.handleFocusIn)
    this.targets.visibility.removeEventListener('visibilitychange', this.handleVisibilityChange)
  }
}
