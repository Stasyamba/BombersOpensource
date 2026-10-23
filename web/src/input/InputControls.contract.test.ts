import { describe, expect, it, expectTypeOf } from 'vitest'

import { inputContract } from '../../../tests/fixtures/W02/input-contract'
import type {
  Direction,
  InputAction,
  InputBindingTargets,
  InputControlsOptions,
} from './InputControls'
import { InputControls } from './InputControls'

describe('W02 input controls public contract', () => {
  it('maps the accepted WASD, arrow, and action aliases without overlapping actions', () => {
    expect(inputContract.keyboard.directions).toEqual({
      ArrowDown: 'down',
      ArrowLeft: 'left',
      ArrowRight: 'right',
      ArrowUp: 'up',
      KeyA: 'left',
      KeyD: 'right',
      KeyS: 'down',
      KeyW: 'up',
    })
    expect(inputContract.keyboard.actions).toEqual({
      KeyX: 'item',
      KeyZ: 'next-item',
      Space: 'bomb',
    })
  })

  it('exposes parameterized binding targets and the direction/action callbacks for W02-C', () => {
    expect(inputContract.limits.simultaneousDirections).toBe(2)
    expectTypeOf<Direction>().toEqualTypeOf<'up' | 'down' | 'left' | 'right'>()
    expectTypeOf<InputAction>().toEqualTypeOf<'bomb' | 'item' | 'next-item'>()
    expectTypeOf<InputBindingTargets>().toMatchTypeOf<{
      controls: HTMLElement
      keyboard: Window
      lifecycle: Window
      visibility: Document
    }>()
    expectTypeOf<InputControlsOptions>().toMatchTypeOf<{
      onAction: (action: InputAction) => void
      onDirectionChange: (direction: Direction | null) => void
      targets: InputBindingTargets
    }>()
    expectTypeOf(InputControls.prototype.dispose).toEqualTypeOf<() => void>()
  })
})
