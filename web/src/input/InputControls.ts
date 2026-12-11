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

function usesNativeSpace(event: KeyboardEvent): boolean {
  return event.code === 'Space' && event.target instanceof Element && event.target.closest('[data-native-space]') !== null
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
  control: HTMLElement
  pair?: HTMLElement
}

/** Turns browser events into player intentions without owning the game world. */
export class InputControls {
  private readonly onAction: (action: InputAction) => void
  private readonly onDirectionChange: (direction: Direction | null) => void
  private readonly targets: InputBindingTargets
  private readonly actionPointers = new Map<number, PointerControl>()
  private readonly directionPointers = new Map<number, PointerControl>()
  private readonly pressedActions = new Set<string>()
  private readonly ownershipObserver: MutationObserver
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
    // A captured element can be removed by React when control eligibility
    // changes. Capture-loss then targets Document rather than this subtree.
    this.targets.visibility.addEventListener('pointerup', this.handlePointerEnd)
    this.targets.visibility.addEventListener('pointercancel', this.handlePointerEnd)
    this.targets.visibility.addEventListener('lostpointercapture', this.handlePointerEnd)
    this.targets.controls.addEventListener('click', this.handleControlClick)
    this.targets.lifecycle.addEventListener('blur', this.handleBlur)
    this.targets.lifecycle.addEventListener('resize', this.handleResize)
    this.targets.lifecycle.addEventListener('orientationchange', this.handleResize)
    this.targets.visibility.addEventListener('focusin', this.handleFocusIn)
    this.targets.visibility.addEventListener('visibilitychange', this.handleVisibilityChange)
    this.ownershipObserver = new MutationObserver(() => {
      for (const [id, pointer] of this.directionPointers) {
        if (!this.targets.controls.contains(pointer.control) || this.isDisabled(pointer.control)) this.endDirectionPointer(id)
      }
      for (const [id, pointer] of this.actionPointers) {
        if (!this.targets.controls.contains(pointer.control) || this.isDisabled(pointer.control)) {
          this.actionPointers.delete(id)
          this.releasePointer(pointer.element, id)
        }
      }
    })
    this.ownershipObserver.observe(this.targets.controls, { subtree:true, childList:true, attributes:true, attributeFilter:['disabled','inert'] })
  }

  dispose() {
    if (this.disposed) {
      return
    }

    this.disposed = true
    this.ownershipObserver.disconnect()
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
    if (this.disposed || this.hasEditableFocus() || usesNativeSpace(event)) {
      return
    }

    if (event.repeat && event.code === 'Enter' && this.controlFromEventTarget(event.target)?.hasAttribute('data-native-space')) {
      event.preventDefault()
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
      this.pressedActions.delete(event.code)
      if (!usesNativeSpace(event)) event.preventDefault()
    }
  }

  private readonly handlePointerDown = (event: PointerEvent) => {
    if (this.disposed) {
      return
    }

    const control = this.controlFromEventTarget(event.target)
    if (control === null || this.isDisabled(control) || event.button !== 0) {
      return
    }

    const direction = this.directionOf(control)
    if (direction !== null) {
      if (this.directionPointers.has(event.pointerId) || this.actionPointers.has(event.pointerId)
        || this.directionHolds.length >= 2) {
        return
      }
      event.preventDefault()
      const source = `pointer:${event.pointerId}`
      const pair = control.closest<HTMLElement>('[data-input-direction-pair]') ?? undefined
      const element = pair ?? control
      this.directionPointers.set(event.pointerId, { element, source, control, pair })
      element.setPointerCapture(event.pointerId)
      this.addDirectionHold(source, direction)
      this.updatePressedDirections()
      return
    }

    const action = this.actionOf(control)
    if (action === null || this.actionPointers.has(event.pointerId)) {
      return
    }
    event.preventDefault()
    this.actionPointers.set(event.pointerId, { element: control, control, source: `pointer:${event.pointerId}` })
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

    event.preventDefault()
    if (!activePointer.element.hasPointerCapture(event.pointerId) || this.isDisabled(activePointer.control)
      || event.pointerType === 'mouse' && event.buttons === 0) {
      this.endDirectionPointer(event.pointerId)
      return
    }
    const control = activePointer.pair
      ? this.controlInPair(activePointer.pair, event.clientX, event.clientY)
      : this.controlAt(event.clientX, event.clientY)
    const direction = control && !this.isDisabled(control) ? this.directionOf(control) : null
    if (direction === null) { this.endDirectionPointer(event.pointerId); return }
    activePointer.control = control!
    this.changeDirectionHold(activePointer.source, direction)
    this.updatePressedDirections()
  }

  private readonly handlePointerEnd = (event: PointerEvent) => {
    if (this.disposed) {
      return
    }

    const directionPointer = this.directionPointers.get(event.pointerId)
    if (directionPointer !== undefined) {
      this.endDirectionPointer(event.pointerId)
      return
    }

    const actionPointer = this.actionPointers.get(event.pointerId)
    if (actionPointer !== undefined) {
      this.actionPointers.delete(event.pointerId)
      this.releasePointer(actionPointer.element, event.pointerId)
    }
  }

  // Pointer presses already acted on pointerdown. Enabled toolbar buttons
  // also accept a native keyboard or assistive-technology activation.
  private readonly handleControlClick = (event: MouseEvent) => {
    const control = this.controlFromEventTarget(event.target)
    if (control === null) return
    event.preventDefault()
    if (event.detail !== 0 || !control.hasAttribute('data-native-space') || this.isDisabled(control)) return
    const action = this.actionOf(control)
    if (action !== null) this.onAction(action)
  }

  private endDirectionPointer(pointerId: number) {
    const pointer = this.directionPointers.get(pointerId)
    if (!pointer) return
    this.directionPointers.delete(pointerId)
    this.removeDirectionHold(pointer.source)
    this.releasePointer(pointer.element, pointerId)
    this.updatePressedDirections()
  }

  private updatePressedDirections() {
    for (const button of this.targets.controls.querySelectorAll<HTMLElement>('[data-input-direction]')) {
      const pressed = [...this.directionPointers.values()].some(pointer => pointer.control === button)
      button.classList.toggle('is-held', pressed)
      button.setAttribute('aria-pressed', String(pressed))
    }
  }

  private isDisabled(control: HTMLElement) {
    return control.matches(':disabled, [aria-disabled="true"]') || !!control.closest('[inert]')
  }

  private controlInPair(pair: HTMLElement, x: number, y: number): HTMLElement | null {
    const rect = pair.getBoundingClientRect()
    if (x < rect.left || x > rect.right || y < rect.top || y > rect.bottom) return null
    const vertical = pair.dataset.inputDirectionPair === 'vertical'
    let nearest: HTMLElement | null = null, distance = Infinity
    for (const button of pair.querySelectorAll<HTMLElement>('[data-input-direction]')) {
      if (this.isDisabled(button)) continue
      const box = button.getBoundingClientRect()
      if (box.width === 0 || box.height === 0) continue
      const delta = Math.abs((vertical ? y : x) - (vertical ? box.y + box.height / 2 : box.x + box.width / 2))
      if (delta < distance) { nearest = button; distance = delta }
    }
    return nearest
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
    const pointers = [...this.directionPointers, ...this.actionPointers]
    // Clear ownership before releasing capture: lostpointercapture may be
    // dispatched synchronously and must not publish another direction edge.
    this.directionPointers.clear()
    this.actionPointers.clear()
    for (const [pointerId, pointer] of pointers) this.releasePointer(pointer.element, pointerId)
    this.updatePressedDirections()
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

  private controlAt(clientX: number, clientY: number) {
    const target = this.targets.visibility.elementFromPoint(clientX, clientY)
    return this.controlFromEventTarget(target)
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
    this.targets.visibility.removeEventListener('pointerup', this.handlePointerEnd)
    this.targets.visibility.removeEventListener('pointercancel', this.handlePointerEnd)
    this.targets.visibility.removeEventListener('lostpointercapture', this.handlePointerEnd)
    this.targets.controls.removeEventListener('click', this.handleControlClick)
    this.targets.lifecycle.removeEventListener('blur', this.handleBlur)
    this.targets.lifecycle.removeEventListener('resize', this.handleResize)
    this.targets.lifecycle.removeEventListener('orientationchange', this.handleResize)
    this.targets.visibility.removeEventListener('focusin', this.handleFocusIn)
    this.targets.visibility.removeEventListener('visibilitychange', this.handleVisibilityChange)
  }
}
