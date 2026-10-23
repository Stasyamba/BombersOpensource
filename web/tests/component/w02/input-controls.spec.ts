import { expect, test } from '@playwright/test'

type Direction = 'up' | 'down' | 'left' | 'right'
type InputAction = 'bomb' | 'item' | 'next-item'

type InputTestState = {
  actions: InputAction[]
  directions: Array<Direction | null>
}

type CaptureCall = {
  method: 'has' | 'release' | 'set'
  pointerId: number
  target: string
}

type CaptureSnapshot = {
  calls: CaptureCall[]
  captured: Array<{ pointerId: number; target: string }>
}

declare global {
  interface Window {
    __w02?: InputTestState
    __w02Dispose?: () => void
    __w02LastPointerId?: number
    __w02SyntheticCapture?: {
      restore: () => boolean
      snapshot: () => CaptureSnapshot
    }
  }
}

async function installControlFixture(page: import('@playwright/test').Page) {
  await page.goto('/')
  await page.evaluate(async () => {
    const { InputControls } = await import('/src/input/InputControls.ts')
    document.body.replaceChildren()

    const controls = document.createElement('section')
    controls.dataset.testid = 'controls'
    controls.style.cssText = 'position:relative;width:260px;height:260px'
    const positions = {
      down: 'left:100px;top:180px',
      left: 'left:20px;top:100px',
      right: 'left:180px;top:100px',
      up: 'left:100px;top:20px',
    }
    for (const direction of ['up', 'down', 'left', 'right'] as const) {
      const button = document.createElement('button')
      button.dataset.inputDirection = direction
      button.dataset.testid = direction
      button.style.cssText = `position:absolute;width:60px;height:60px;${positions[direction]}`
      controls.append(button)
    }
    for (const action of ['bomb', 'item', 'next-item'] as const) {
      const button = document.createElement('button')
      button.dataset.inputAction = action
      button.dataset.testid = action
      button.style.cssText = 'position:absolute;width:60px;height:30px;left:100px;top:230px'
      controls.append(button)
    }
    controls.addEventListener('pointerdown', (event) => {
      window.__w02LastPointerId = event.pointerId
    })
    document.body.append(controls)

    const arena = document.createElement('button')
    arena.dataset.testid = 'arena'
    document.body.append(arena)

    for (const tagName of ['input', 'textarea'] as const) {
      const editable = document.createElement(tagName)
      editable.dataset.testid = tagName
      document.body.append(editable)
    }
    const contenteditable = document.createElement('div')
    contenteditable.contentEditable = 'true'
    contenteditable.dataset.testid = 'contenteditable'
    contenteditable.tabIndex = 0
    document.body.append(contenteditable)

    const state: InputTestState = { actions: [], directions: [] }
    window.__w02 = state
    const controller = new InputControls({
      targets: { controls, keyboard: window, lifecycle: window, visibility: document },
      onAction: (action) => state.actions.push(action),
      onDirectionChange: (direction) => state.directions.push(direction),
    })
    window.__w02Dispose = () => controller.dispose()
  })
}

async function state(page: import('@playwright/test').Page) {
  return page.evaluate(() => window.__w02)
}

async function emitTouchPointer(
  page: import('@playwright/test').Page,
  testId: string,
  type: string,
  pointerId: number,
) {
  await page.locator(`[data-testid="${testId}"]`).dispatchEvent(type, {
    pointerId,
    pointerType: 'touch',
  })
}

async function installSyntheticCaptureModel(page: import('@playwright/test').Page, pointerIds: number[]) {
  await page.evaluate((syntheticPointerIds) => {
    const syntheticIds = new Set(syntheticPointerIds)
    const calls: CaptureCall[] = []
    const captured = new Map<HTMLElement, Set<number>>()
    const prototype = HTMLElement.prototype
    const nativeSet = prototype.setPointerCapture
    const nativeRelease = prototype.releasePointerCapture
    const nativeHas = prototype.hasPointerCapture
    const descriptors = {
      has: Object.getOwnPropertyDescriptor(prototype, 'hasPointerCapture'),
      release: Object.getOwnPropertyDescriptor(prototype, 'releasePointerCapture'),
      set: Object.getOwnPropertyDescriptor(prototype, 'setPointerCapture'),
    }
    const target = (element: HTMLElement) => element.dataset.testid ?? element.tagName
    const record = (method: CaptureCall['method'], element: HTMLElement, pointerId: number) => {
      calls.push({ method, pointerId, target: target(element) })
    }

    Object.defineProperty(prototype, 'setPointerCapture', {
      configurable: true,
      value: function setPointerCapture(this: HTMLElement, pointerId: number) {
        if (!syntheticIds.has(pointerId)) {
          return nativeSet.call(this, pointerId)
        }
        record('set', this, pointerId)
        const pointers = captured.get(this) ?? new Set<number>()
        pointers.add(pointerId)
        captured.set(this, pointers)
      },
    })
    Object.defineProperty(prototype, 'releasePointerCapture', {
      configurable: true,
      value: function releasePointerCapture(this: HTMLElement, pointerId: number) {
        if (!syntheticIds.has(pointerId)) {
          return nativeRelease.call(this, pointerId)
        }
        record('release', this, pointerId)
        captured.get(this)?.delete(pointerId)
      },
    })
    Object.defineProperty(prototype, 'hasPointerCapture', {
      configurable: true,
      value: function hasPointerCapture(this: HTMLElement, pointerId: number) {
        if (!syntheticIds.has(pointerId)) {
          return nativeHas.call(this, pointerId)
        }
        record('has', this, pointerId)
        return captured.get(this)?.has(pointerId) ?? false
      },
    })

    window.__w02SyntheticCapture = {
      restore() {
        for (const [name, descriptor] of Object.entries(descriptors)) {
          if (descriptor === undefined) {
            delete (prototype as unknown as Record<string, unknown>)[`${name}PointerCapture`]
          } else {
            Object.defineProperty(prototype, `${name}PointerCapture`, descriptor)
          }
        }
        return prototype.setPointerCapture === nativeSet
          && prototype.releasePointerCapture === nativeRelease
          && prototype.hasPointerCapture === nativeHas
      },
      snapshot(): CaptureSnapshot {
        return {
          calls: [...calls],
          captured: [...captured.entries()].flatMap(([element, pointerIds]) =>
            [...pointerIds].map((pointerId) => ({ pointerId, target: target(element) }))),
        }
      },
    }
  }, pointerIds)

  return {
    restore: () => page.evaluate(() => window.__w02SyntheticCapture?.restore()),
    snapshot: () => page.evaluate(() => window.__w02SyntheticCapture?.snapshot()),
  }
}

test('W02 fixture: synthetic capture model records set, has, and release without replacing native capture permanently', async ({ page }) => {
  await page.goto('/')
  await page.evaluate(() => {
    document.body.replaceChildren()
    const probe = document.createElement('button')
    probe.dataset.testid = 'synthetic-capture-probe'
    document.body.append(probe)
  })
  const captureModel = await installSyntheticCaptureModel(page, [71])
  try {
    const observed = await page.evaluate(() => {
      const button = document.querySelector<HTMLElement>('[data-testid="synthetic-capture-probe"]')
      if (button === null) {
        throw new Error('W02 bomb control is missing')
      }
      let captured = false
      let released = true
      button.addEventListener('pointerdown', (event) => {
        button.setPointerCapture(event.pointerId)
        captured = button.hasPointerCapture(event.pointerId)
        button.releasePointerCapture(event.pointerId)
        released = button.hasPointerCapture(event.pointerId)
      }, { once: true })
      button.dispatchEvent(new PointerEvent('pointerdown', {
        bubbles: true,
        pointerId: 71,
        pointerType: 'touch',
      }))
      return { captured, released }
    })
    expect(observed).toEqual({ captured: true, released: false })
    expect(await captureModel.snapshot()).toEqual({
      calls: [
        { method: 'set', pointerId: 71, target: 'synthetic-capture-probe' },
        { method: 'has', pointerId: 71, target: 'synthetic-capture-probe' },
        { method: 'release', pointerId: 71, target: 'synthetic-capture-probe' },
        { method: 'has', pointerId: 71, target: 'synthetic-capture-probe' },
      ],
      captured: [],
    })
  } finally {
    expect(await captureModel.restore()).toBe(true)
  }
})

test('W02-K01 / UI-01: all aliases retain the last of two directions, keep a same-direction alias held, and ignore a third', async ({ page }) => {
  await installControlFixture(page)

  const actual = await page.evaluate(() => {
    const aliases: Array<[string, Direction]> = [
      ['KeyW', 'up'], ['ArrowUp', 'up'], ['KeyS', 'down'], ['ArrowDown', 'down'],
      ['KeyA', 'left'], ['ArrowLeft', 'left'], ['KeyD', 'right'], ['ArrowRight', 'right'],
    ]
    for (const [code] of aliases) {
      window.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, code }))
      window.dispatchEvent(new KeyboardEvent('keyup', { bubbles: true, code }))
    }
    window.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, code: 'KeyA' }))
    window.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, code: 'ArrowLeft' }))
    window.dispatchEvent(new KeyboardEvent('keyup', { bubbles: true, code: 'KeyA' }))
    window.dispatchEvent(new KeyboardEvent('keyup', { bubbles: true, code: 'ArrowLeft' }))
    window.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, code: 'KeyA' }))
    window.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, code: 'ArrowRight' }))
    window.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, code: 'KeyW' }))
    window.dispatchEvent(new KeyboardEvent('keyup', { bubbles: true, code: 'ArrowRight' }))
    window.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, code: 'KeyW' }))
    window.dispatchEvent(new KeyboardEvent('keyup', { bubbles: true, code: 'KeyA' }))
    window.dispatchEvent(new KeyboardEvent('keyup', { bubbles: true, code: 'KeyW' }))
    return window.__w02
  })

  expect(actual).toEqual({
    actions: [],
    directions: ['up', null, 'up', null, 'down', null, 'down', null, 'left', null, 'left', null, 'right', null, 'right', null, 'left', null, 'left', 'right', 'left', 'up', null],
  })
})

test('W02-K02 / UI-01 / UI-10: Space, X, and Z repeat only after a new keyboard press', async ({ page }) => {
  await installControlFixture(page)

  const actual = await page.evaluate(() => {
    for (const code of ['Space', 'KeyX', 'KeyZ'] as const) {
      window.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, code }))
      window.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, code, repeat: true }))
      window.dispatchEvent(new KeyboardEvent('keyup', { bubbles: true, code }))
      window.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, code }))
      window.dispatchEvent(new KeyboardEvent('keyup', { bubbles: true, code }))
    }
    return window.__w02
  })

  expect(actual).toEqual({
    actions: ['bomb', 'bomb', 'item', 'item', 'next-item', 'next-item'],
    directions: [],
  })
})

test('W02-K03 / UI-06 / UI-07: input, textarea, and contenteditable keep real focus text local and do not replay after blur or visibility recovery', async ({ page }) => {
  await installControlFixture(page)

  for (const testId of ['input', 'textarea', 'contenteditable']) {
    const editable = page.locator(`[data-testid="${testId}"]`)
    await editable.focus()
    await page.keyboard.press('a')
    await page.keyboard.press(' ')
    await page.keyboard.press('x')
    await page.keyboard.press('z')
  }
  await expect(page.locator('[data-testid="input"]')).toHaveValue('a xz')
  await expect(page.locator('[data-testid="textarea"]')).toHaveValue('a xz')
  await expect(page.locator('[data-testid="contenteditable"]')).toHaveText('a xz')
  expect(await state(page)).toEqual({ actions: [], directions: [] })

  await page.locator('[data-testid="arena"]').focus()
  await page.keyboard.down('a')
  expect(await state(page)).toEqual({ actions: [], directions: ['left'] })
  await page.evaluate(() => window.dispatchEvent(new Event('blur')))
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await page.keyboard.up('a')
  expect(await state(page)).toEqual({ actions: [], directions: ['left', null] })

  await page.keyboard.down('ArrowLeft')
  expect(await state(page)).toEqual({ actions: [], directions: ['left', null, 'left'] })
  await page.evaluate(() => {
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
    document.dispatchEvent(new Event('visibilitychange'))
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
    document.dispatchEvent(new Event('visibilitychange'))
  })
  await page.keyboard.up('ArrowLeft')
  expect(await state(page)).toEqual({ actions: [], directions: ['left', null, 'left', null] })

  await page.keyboard.press('a')
  expect(await state(page)).toEqual({ actions: [], directions: ['left', null, 'left', null, 'left', null] })
})

test('W02-C-REV-01 / KEY-02 / UI-06 / HOLD-06: editable focus clears already-held game direction and action before the next press', async ({ page }) => {
  await installControlFixture(page)
  const arena = page.locator('[data-testid="arena"]')
  const expectedActions: InputAction[] = []
  const expectedDirections: Array<Direction | null> = []

  for (const testId of ['input', 'textarea', 'contenteditable']) {
    const editable = page.locator(`[data-testid="${testId}"]`)
    await arena.focus()
    await page.keyboard.down('a')
    await page.keyboard.down(' ')
    expectedDirections.push('left')
    expectedActions.push('bomb')
    expect(await state(page)).toEqual({ actions: expectedActions, directions: expectedDirections })

    await editable.focus()
    expectedDirections.push(null)
    expect(await state(page)).toEqual({ actions: expectedActions, directions: expectedDirections })
    await page.keyboard.up('a')
    await page.keyboard.up(' ')
    expect(await state(page)).toEqual({ actions: expectedActions, directions: expectedDirections })

    await arena.focus()
    await page.keyboard.press('a')
    await page.keyboard.press(' ')
    expectedDirections.push('left', null)
    expectedActions.push('bomb')
    expect(await state(page)).toEqual({ actions: expectedActions, directions: expectedDirections })
  }
})

test('W02-K03 / UI-05: pointercancel and resize clear local holds without replay', async ({ page }) => {
  await installControlFixture(page)
  const captureModel = await installSyntheticCaptureModel(page, [31, 32])
  try {
    await emitTouchPointer(page, 'left', 'pointerdown', 31)
    await emitTouchPointer(page, 'left', 'pointercancel', 31)
    await emitTouchPointer(page, 'up', 'pointerdown', 32)
    await page.evaluate(() => window.dispatchEvent(new Event('resize')))
    expect(await state(page)).toEqual({ actions: [], directions: ['left', null, 'up', null] })
    expect(await captureModel.snapshot()).toMatchObject({
      calls: expect.arrayContaining([
        { method: 'set', pointerId: 31, target: 'left' },
        { method: 'release', pointerId: 31, target: 'left' },
        { method: 'set', pointerId: 32, target: 'up' },
        { method: 'release', pointerId: 32, target: 'up' },
      ]),
      captured: [],
    })
  } finally {
    expect(await captureModel.restore()).toBe(true)
  }
})

test('W02-K02 / UI-03 / UI-04 / SMO-23: a real captured mouse drag changes left to up before release', async ({ page }) => {
  await installControlFixture(page)
  const leftBox = await page.locator('[data-testid="left"]').boundingBox()
  const upBox = await page.locator('[data-testid="up"]').boundingBox()
  if (leftBox === null || upBox === null) {
    throw new Error('W02 controls must be visible in the browser fixture')
  }

  await page.mouse.move(leftBox.x + leftBox.width / 2, leftBox.y + leftBox.height / 2)
  await page.mouse.down()
  const captured = await page.evaluate(() => {
    const pointerId = window.__w02LastPointerId
    return pointerId !== undefined && document.querySelector<HTMLElement>('[data-testid="left"]')?.hasPointerCapture(pointerId)
  })
  expect(captured).toBe(true)
  await page.mouse.move(upBox.x + upBox.width / 2, upBox.y + upBox.height / 2)
  expect(await state(page)).toEqual({ actions: [], directions: ['left', 'up'] })
  await page.mouse.up()
  expect(await state(page)).toEqual({ actions: [], directions: ['left', 'up', null] })
})

test('W02-K02 / UI-03 / UI-10: DOM bomb, item, and next-item pointers are one-shot, recover after cancel, and preserve a held direction', async ({ page }) => {
  await installControlFixture(page)
  const captureModel = await installSyntheticCaptureModel(page, [41, 50, 51, 52])
  try {
    await emitTouchPointer(page, 'left', 'pointerdown', 41)
    for (const [index, action] of ['bomb', 'item', 'next-item'].entries()) {
      const pointerId = 50 + index
      await emitTouchPointer(page, action, 'pointerdown', pointerId)
      await emitTouchPointer(page, action, 'pointerdown', pointerId)
      await emitTouchPointer(page, action, 'pointercancel', pointerId)
      await emitTouchPointer(page, action, 'pointerdown', pointerId)
      await emitTouchPointer(page, action, 'pointerup', pointerId)
    }
    await emitTouchPointer(page, 'left', 'pointerup', 41)

    expect(await state(page)).toEqual({
      actions: ['bomb', 'bomb', 'item', 'item', 'next-item', 'next-item'],
      directions: ['left', null],
    })
    expect(await captureModel.snapshot()).toMatchObject({
      calls: expect.arrayContaining([
        { method: 'set', pointerId: 41, target: 'left' },
        { method: 'release', pointerId: 41, target: 'left' },
        { method: 'set', pointerId: 50, target: 'bomb' },
        { method: 'release', pointerId: 50, target: 'bomb' },
        { method: 'set', pointerId: 51, target: 'item' },
        { method: 'release', pointerId: 51, target: 'item' },
        { method: 'set', pointerId: 52, target: 'next-item' },
        { method: 'release', pointerId: 52, target: 'next-item' },
      ]),
      captured: [],
    })
  } finally {
    expect(await captureModel.restore()).toBe(true)
  }
})

test('W02-K04 / UI-02: a distant arena click emits no movement or action', async ({ page }) => {
  await installControlFixture(page)
  await page.locator('[data-testid="arena"]').click()
  expect(await state(page)).toEqual({ actions: [], directions: [] })
})

test('W02 lifecycle: dispose publishes one active-direction stop, is idempotent, releases capture, and leaves later events inert', async ({ page }) => {
  await installControlFixture(page)
  const left = page.locator('[data-testid="left"]')
  const leftBox = await left.boundingBox()
  if (leftBox === null) {
    throw new Error('W02 left control must be visible in the browser fixture')
  }

  await page.mouse.move(leftBox.x + leftBox.width / 2, leftBox.y + leftBox.height / 2)
  await page.mouse.down()
  const captureModel = await installSyntheticCaptureModel(page, [61])
  try {
    await page.evaluate(() => {
      window.__w02Dispose?.()
      window.__w02Dispose?.()
    })
    const afterDispose = await page.evaluate(() => {
      const pointerId = window.__w02LastPointerId
      return {
        captured: pointerId !== undefined && document.querySelector<HTMLElement>('[data-testid="left"]')?.hasPointerCapture(pointerId),
        state: window.__w02,
      }
    })
    await page.mouse.up()
    await page.keyboard.press('a')
    await emitTouchPointer(page, 'bomb', 'pointerdown', 61)
    await page.evaluate(() => {
      window.dispatchEvent(new Event('blur'))
      window.dispatchEvent(new Event('resize'))
      document.dispatchEvent(new Event('visibilitychange'))
    })

    expect(afterDispose).toEqual({ captured: false, state: { actions: [], directions: ['left', null] } })
    expect(await state(page)).toEqual({ actions: [], directions: ['left', null] })
    expect(await captureModel.snapshot()).toEqual({ calls: [], captured: [] })
  } finally {
    expect(await captureModel.restore()).toBe(true)
  }
})
