import { expect, test } from '@playwright/test'

type ContractTarget = {
  label: string
  locator: import('@playwright/test').Locator
}

type ComputedMotion = {
  animationDuration: string
  animationName: string
  label: string
  transitionDelay: string
  transitionDuration: string
  transitionProperty: string
}

type ComputedBorder = {
  colors: string[]
  styles: string[]
  widths: string[]
}

async function events(page: import('@playwright/test').Page, id = '#w00-events') {
  return JSON.parse(await page.locator(id).textContent() ?? '[]') as string[]
}

async function expectEvents(page: import('@playwright/test').Page, expected: string[], id?: string) {
  await expect.poll(() => events(page, id)).toEqual(expected)
}

async function expectVisibleDescription(
  page: import('@playwright/test').Page,
  target: import('@playwright/test').Locator,
  expectedText: RegExp,
) {
  const ids = (await target.getAttribute('aria-describedby'))?.trim().split(/\s+/).filter(Boolean) ?? []
  expect(ids).not.toEqual([])
  for (const id of ids) {
    const description = page.locator(`[id="${id}"]`)
    await expect(description).toBeVisible()
    await expect(description).toContainText(expectedText)
  }
}

async function tap(page: import('@playwright/test').Page, selector: string) {
  const box = await page.locator(selector).boundingBox()
  if (box === null) throw new Error(`W00 touch target ${selector} is not visible`)
  await page.touchscreen.tap(box.x + box.width / 2, box.y + box.height / 2)
}

async function bounds(page: import('@playwright/test').Page, targets: readonly ContractTarget[]) {
  const geometry = await page.evaluate(() => {
    const visual = window.visualViewport
    if (visual === null) throw new Error('W00 requires VisualViewport in Chrome')
    return {
      layout: { height: window.innerHeight, width: window.innerWidth },
      viewport: {
        height: visual.height,
        left: visual.offsetLeft,
        scale: visual.scale,
        top: visual.offsetTop,
        width: visual.width,
      },
    }
  })
  const rectangles = await Promise.all(targets.map(async ({ label, locator }) => locator.evaluate((element, targetLabel) => {
    const { bottom, height, left, right, top, width } = element.getBoundingClientRect()
    return { bottom, height, label: targetLabel, left, right, top, width }
  }, label)))
  return { ...geometry, rectangles }
}

async function expectUsableInsideVisualViewport(
  page: import('@playwright/test').Page,
  action: ContractTarget,
  refusal: ContractTarget,
  requireActionMinimum = true,
) {
  await expect(action.locator).toBeVisible()
  await expect(refusal.locator).toBeVisible()
  const actual = await bounds(page, [action, refusal])
  for (const rectangle of actual.rectangles) {
    expect(rectangle.width, `${rectangle.label} width`).toBeGreaterThan(0)
    expect(rectangle.height, `${rectangle.label} height`).toBeGreaterThan(0)
    expect(rectangle.left, `${rectangle.label} left`).toBeGreaterThanOrEqual(actual.viewport.left)
    expect(rectangle.top, `${rectangle.label} top`).toBeGreaterThanOrEqual(actual.viewport.top)
    expect(rectangle.right, `${rectangle.label} right`).toBeLessThanOrEqual(actual.viewport.left + actual.viewport.width)
    expect(rectangle.bottom, `${rectangle.label} bottom`).toBeLessThanOrEqual(actual.viewport.top + actual.viewport.height)
  }
  if (requireActionMinimum) {
    const actionRectangle = actual.rectangles.find((rectangle) => rectangle.label === action.label)!
    expect(actionRectangle.width, `${action.label} width`).toBeGreaterThanOrEqual(44)
    expect(actionRectangle.height, `${action.label} height`).toBeGreaterThanOrEqual(44)
  }
  return actual
}

function rgb(value: string) {
  const match = value.match(/^rgb\((\d+),\s*(\d+),\s*(\d+)\)$/)
  if (match !== null) return match.slice(1).map(Number) as [number, number, number]
  const oklch = value.match(/^oklch\(([-\d.]+)\s+([-\d.]+)\s+([-\d.]+)\)$/)
  if (oklch === null) throw new Error(`W00 expected resolved rgb or oklch color, received ${value}`)
  const [lightness, chroma, hue] = oklch.slice(1).map(Number)
  const radians = hue * Math.PI / 180
  const a = chroma * Math.cos(radians)
  const b = chroma * Math.sin(radians)
  const l = (lightness + 0.3963377774 * a + 0.2158037573 * b) ** 3
  const m = (lightness - 0.1055613458 * a - 0.0638541728 * b) ** 3
  const s = (lightness - 0.0894841775 * a - 1.291485548 * b) ** 3
  const linear = [
    4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
  ]
  return linear.map((channel) => {
    const encoded = channel <= 0.0031308 ? 12.92 * channel : 1.055 * channel ** (1 / 2.4) - 0.055
    return Math.round(Math.min(1, Math.max(0, encoded)) * 255)
  }) as [number, number, number]
}

function contrast(first: string, second: string) {
  const luminance = (color: [number, number, number]) => {
    const [red, green, blue] = color.map((channel) => {
    const normalized = channel / 255
    return normalized <= 0.04045 ? normalized / 12.92 : ((normalized + 0.055) / 1.055) ** 2.4
    })
    return 0.2126 * red + 0.7152 * green + 0.0722 * blue
  }
  const [firstLuminance, secondLuminance] = [luminance(rgb(first)), luminance(rgb(second))]
  return (Math.max(firstLuminance, secondLuminance) + 0.05) / (Math.min(firstLuminance, secondLuminance) + 0.05)
}

function milliseconds(values: string) {
  return values.split(',').map((value) => value.trim()).map((value) => {
    if (value.endsWith('ms')) return Number(value.slice(0, -2))
    if (value.endsWith('s')) return Number(value.slice(0, -1)) * 1_000
    throw new Error(`W00 unsupported computed duration ${value}`)
  })
}

async function computedMotion(target: ContractTarget): Promise<ComputedMotion> {
  await expect(target.locator, `${target.label} is rendered exactly once`).toHaveCount(1)
  return target.locator.evaluate((element, label) => {
    const style = getComputedStyle(element)
    return {
      animationDuration: style.animationDuration,
      animationName: style.animationName,
      label,
      transitionDelay: style.transitionDelay,
      transitionDuration: style.transitionDuration,
      transitionProperty: style.transitionProperty,
    }
  }, target.label)
}

async function computedBorder(locator: import('@playwright/test').Locator): Promise<ComputedBorder> {
  return locator.evaluate((element) => {
    const style = getComputedStyle(element)
    return {
      colors: [style.borderTopColor, style.borderRightColor, style.borderBottomColor, style.borderLeftColor],
      styles: [style.borderTopStyle, style.borderRightStyle, style.borderBottomStyle, style.borderLeftStyle],
      widths: [style.borderTopWidth, style.borderRightWidth, style.borderBottomWidth, style.borderLeftWidth],
    }
  })
}

function normalMotionViolations(style: ComputedMotion) {
  const violations: string[] = []
  const transitionDurations = milliseconds(style.transitionDuration)
  const transitionDelays = milliseconds(style.transitionDelay)
  const transitionProperties = style.transitionProperty.split(',').map((property) => property.trim())
  for (const [index, property] of transitionProperties.entries()) {
    const duration = transitionDurations[index % transitionDurations.length]
    const delay = transitionDelays[index % transitionDelays.length]
    if (duration > 120) violations.push(`${style.label} transition duration ${duration}ms exceeds 120ms`)
    if (duration > 0 && !['opacity', 'transform'].includes(property)) {
      violations.push(`${style.label} transitions forbidden property ${property} after ${delay}ms delay`)
    }
  }

  const animationDurations = milliseconds(style.animationDuration)
  const animationNames = style.animationName.split(',').map((name) => name.trim())
  for (const [index, name] of animationNames.entries()) {
    const duration = animationDurations[index % animationDurations.length]
    if (name !== 'none' && duration > 120) violations.push(`${style.label} animation ${name} duration ${duration}ms exceeds 120ms`)
  }
  return violations
}

function reducedMotionViolations(style: ComputedMotion) {
  const violations: string[] = []
  if (milliseconds(style.transitionDuration).some((duration) => duration > 0)) {
    violations.push(`${style.label} retains a transition under reduced motion`)
  }
  if (style.animationName.split(',').some((name) => name.trim() !== 'none')) {
    violations.push(`${style.label} retains an animation under reduced motion`)
  }
  return violations
}

function visibleBorderViolations(style: ComputedBorder, expectedColor: string, label: string) {
  const violations: string[] = []
  for (const [index, side] of ['top', 'right', 'bottom', 'left'].entries()) {
    if (Number.parseFloat(style.widths[index]) <= 0) violations.push(`${label} ${side} border has zero width`)
    if (['none', 'hidden'].includes(style.styles[index])) violations.push(`${label} ${side} border style is ${style.styles[index]}`)
    if (style.colors[index] !== expectedColor) violations.push(`${label} ${side} border color does not match its token`)
  }
  return violations
}

function productMotionTargets(page: import('@playwright/test').Page): ContractTarget[] {
  return [
    { label: 'enabled ActionButton', locator: page.getByRole('button', { name: 'Войти', exact: true }) },
    { label: 'disabled ActionButton', locator: page.getByRole('button', { name: 'Играть', exact: true }) },
    { label: 'busy ActionButton', locator: page.getByRole('button', { name: 'Найти матч', exact: true }) },
    { label: 'error TextField', locator: page.locator('#nickname') },
    { label: 'disabled TextField', locator: page.locator('#disabled-nickname') },
    { label: 'titled Panel', locator: page.getByRole('region', { name: 'Вход', exact: true }) },
    { label: 'error FeedbackState', locator: page.locator('#refusal') },
    { label: 'FeedbackState action', locator: page.getByRole('button', { name: 'Вернуться', exact: true }) },
    { label: 'loading FeedbackState', locator: page.locator('#loading') },
    { label: 'empty FeedbackState', locator: page.locator('#empty') },
  ]
}

test('W00 browser adapter positive control: native Chrome mouse and keyboard produce one activation each', async ({ page }) => {
  await page.goto('/tests/component/w00/shared-components.harness.html')
  const control = page.locator('#adapter-positive-control')

  await page.keyboard.press('Tab')
  await page.keyboard.press('Enter')
  await control.click()

  await expectEvents(page, ['click', 'pointer:mouse', 'pointerup:mouse', 'click'], '#w00-control-events')
})

test('W00 browser adapter positive control: native Tab proceeds forward and skips a disabled native control', async ({ page }) => {
  await page.goto('/tests/component/w00/shared-components.harness.html')
  const start = page.locator('#adapter-tab-start')
  await start.click()
  await expect(start).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(page.locator('#adapter-tab-next')).toBeFocused()
})

test.describe('W00 browser-emulated touch', () => {
  test.use({ hasTouch: true })

  test('positive control: hasTouch plus touchscreen.tap produces Chrome touch pointerdown/up and one click', async ({ page }) => {
    await page.goto('/tests/component/w00/shared-components.harness.html')
    expect(await page.evaluate(() => navigator.maxTouchPoints)).toBeGreaterThan(0)

    await tap(page, '#adapter-positive-control')

    await expectEvents(page, ['pointer:touch', 'pointerup:touch', 'click'], '#w00-control-events')
  })

  test('W00-K01: browser-emulated native touch tap invokes an enabled supplied ActionButton handler once', async ({ page }) => {
    await page.goto('/tests/component/w00/shared-components.harness.html')
    expect(await page.evaluate(() => navigator.maxTouchPoints)).toBeGreaterThan(0)

    await tap(page, '#primary-action')

    await expectEvents(page, ['primary'])
  })
})

test('W00-K01: an enabled button activates through native mouse and Tab/Enter; visible labels, error associations, and disabled reason are exposed', async ({ page }) => {
  await page.goto('/tests/component/w00/shared-components.harness.html')
  const nickname = page.locator('#nickname')
  const primary = page.getByRole('button', { name: 'Войти' })

  await page.keyboard.press('Tab')
  await expect(page.locator('#adapter-positive-control')).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(page.locator('#adapter-tab-start')).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(page.locator('#adapter-tab-next')).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(page.locator('#adapter-viewport-action')).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(nickname).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(primary).toBeFocused()
  await page.keyboard.press('Enter')
  await primary.click()
  await page.keyboard.press('Tab')
  await expect(page.getByRole('button', { name: 'Вернуться', exact: true })).toBeFocused()
  await expectEvents(page, ['primary', 'primary'])

  await expect(page.locator('label[for="nickname"]')).toBeVisible()
  await expect(nickname).toHaveAccessibleDescription(/ник уже занят/i)
  await expectVisibleDescription(page, nickname, /ник уже занят/i)
  await expect(nickname).toHaveAttribute('aria-invalid', 'true')
  const disabledAction = page.getByRole('button', { name: 'Играть' })
  await expect(disabledAction).toBeVisible()
  await expect(disabledAction).toBeDisabled()
  await expect(disabledAction).toHaveAccessibleDescription(/недостаточно энергии: нужно 3/i)
  await expectVisibleDescription(page, disabledAction, /недостаточно энергии: нужно 3/i)
})

test('W00-K01: every declared busy and disabled state remains textual and blocks its own supplied handler', async ({ page }) => {
  await page.goto('/tests/component/w00/shared-components.harness.html')
  const disabledAction = page.locator('#disabled-action')
  const busyAction = page.locator('#busy-action')
  const disabledField = page.locator('#disabled-nickname')

  await expect(disabledAction).toBeVisible()
  await expect(disabledAction).toBeDisabled()
  await expect(disabledAction).toHaveAccessibleDescription(/недостаточно энергии: нужно 3/i)
  await expectVisibleDescription(page, disabledAction, /недостаточно энергии: нужно 3/i)
  await disabledAction.evaluate((element) => (element as HTMLButtonElement).click())

  await expect(busyAction).toBeVisible()
  await expect(busyAction).toBeDisabled()
  await expect(busyAction).toHaveAttribute('aria-busy', 'true')
  await expect(busyAction).toContainText('Загрузка…')
  await busyAction.evaluate((element) => (element as HTMLButtonElement).click())

  await expect(page.locator('label[for="disabled-nickname"]')).toBeVisible()
  await expect(disabledField).toBeVisible()
  await expect(disabledField).toBeDisabled()
  await expect(disabledField).toHaveAttribute('type', 'password')
  await expect(disabledField).toHaveAccessibleDescription(/ник нельзя менять во время поиска матча/i)
  await expectVisibleDescription(page, disabledField, /ник нельзя менять во время поиска матча/i)
  await disabledField.evaluate((element) => (element as HTMLInputElement).focus())
  expect(await page.evaluate(() => document.activeElement?.id)).not.toBe('disabled-nickname')
  await expectEvents(page, [])
})

test('W00-K01: panels and all error/loading/empty feedback primitives expose text and semantic state without relying on color', async ({ page }) => {
  await page.goto('/tests/component/w00/shared-components.harness.html')

  await expect(page.getByRole('region', { name: 'Вход' })).toBeVisible()
  await expect(page.locator('#refusal')).toHaveAttribute('role', 'alert')
  await expect(page.locator('#refusal')).toContainText('Недостаточно энергии')
  await expect(page.locator('#loading')).toHaveAttribute('role', 'status')
  await expect(page.locator('#loading')).toContainText('Обновляем доступные комнаты')
  await expect(page.locator('#empty')).toHaveAttribute('role', 'status')
  await expect(page.locator('#empty')).toContainText('Нет свободных комнат')
})

test.describe('W00-K02: actual small viewport, reflow-equivalent scaling, and pinch calibration', () => {
  const layoutViewport = { width: 320, height: 568 }
  const reflowViewport = { width: 256, height: 454 }
  const scaleFactor = 1.25
  test.use({ viewport: layoutViewport })

  test('browser calibration distinguishes auto-width reflow from non-gating pinch-like CDP visual scaling', async ({ page }) => {
    await page.goto('/tests/component/w00/shared-components.harness.html')
    expect(page.viewportSize()).toEqual(layoutViewport)
    expect(await page.evaluate(() => ({ height: window.innerHeight, width: window.innerWidth }))).toEqual(layoutViewport)

    const action = { label: 'calibration action', locator: page.locator('#adapter-viewport-action') }
    const refusal = { label: 'calibration refusal', locator: page.locator('#adapter-viewport-refusal') }
    const initial = await expectUsableInsideVisualViewport(page, action, refusal)
    expect(initial.viewport.scale).toBe(1)

    await page.setViewportSize(reflowViewport)
    const reflowed = await expectUsableInsideVisualViewport(page, action, refusal)
    expect(reflowed.layout).toEqual(reflowViewport)
    expect(reflowed.viewport.scale).toBe(1)
    expect(reflowed.rectangles.find((rectangle) => rectangle.label === refusal.label)!.width)
      .toBeLessThan(initial.rectangles.find((rectangle) => rectangle.label === refusal.label)!.width)

    await page.setViewportSize(layoutViewport)
    const cdp = await page.context().newCDPSession(page)
    try {
      await cdp.send('Emulation.setPageScaleFactor', { pageScaleFactor: scaleFactor })
      await expect.poll(async () => (await bounds(page, [action])).viewport.scale).toBeCloseTo(scaleFactor)
      const pinchLike = await bounds(page, [action, refusal])
      expect(pinchLike.layout).toEqual(layoutViewport)
      expect(pinchLike.viewport.width).toBeLessThan(initial.viewport.width)
      expect(pinchLike.viewport.height).toBeLessThan(initial.viewport.height)
      const pinchRefusal = pinchLike.rectangles.find((rectangle) => rectangle.label === refusal.label)!
      expect(pinchRefusal.right).toBeGreaterThan(pinchLike.viewport.left + pinchLike.viewport.width)
    } finally {
      await cdp.send('Emulation.setPageScaleFactor', { pageScaleFactor: 1 })
    }
  })

  test('primary action and refusal remain usable at 320 by 568 and a 125-percent reflow-equivalent layout viewport', async ({ page }) => {
    await page.goto('/tests/component/w00/viewport-consumer.harness.html')
    const consumer = page.getByRole('region', { name: 'Вход в матч', exact: true })
    const action = { label: 'consumer primary action', locator: consumer.getByRole('button', { name: 'Войти', exact: true }) }
    const refusal = { label: 'consumer refusal explanation', locator: consumer.getByRole('alert').filter({ hasText: 'Нужно 3 энергии' }) }

    const initial = await expectUsableInsideVisualViewport(page, action, refusal)
    expect(initial.layout).toEqual(layoutViewport)
    expect(initial.viewport.scale).toBe(1)

    await page.setViewportSize(reflowViewport)
    const reflowed = await expectUsableInsideVisualViewport(page, action, refusal)
    expect(reflowed.layout).toEqual(reflowViewport)
    expect(reflowed.viewport.scale).toBe(1)
  })
})

test('W00-K03 guard positive control: only Vite HMR handshake provenance is exempt; an ordinary root socket is detected', async ({ page }) => {
  await page.addInitScript(() => {
    const calls: string[] = []
    const nativeWebSocket = window.WebSocket
    window.WebSocket = function guardedWebSocket(url: string | URL, protocols?: string | string[]) {
      const endpoint = new URL(String(url), location.href)
      const requestedProtocols = protocols === undefined ? [] : Array.isArray(protocols) ? protocols : [protocols]
      const isViteHMR = endpoint.hostname === location.hostname
        && endpoint.port === location.port
        && endpoint.pathname === '/'
        && endpoint.searchParams.has('token')
        && requestedProtocols.length === 1
        && ['vite-hmr', 'vite-ping'].includes(requestedProtocols[0])
      if (isViteHMR) return protocols === undefined ? new nativeWebSocket(url) : new nativeWebSocket(url, protocols)
      calls.push(`WebSocket:${endpoint.pathname}`)
      throw new Error('W00 ordinary WebSocket is forbidden')
    } as unknown as typeof WebSocket
    Object.defineProperty(window, '__w00HMRGuardCalls', { configurable: true, value: calls })
  })
  await page.goto('/tests/component/w00/shared-components.harness.html')

  const actual = await page.evaluate(() => {
    const productRoot = new URL(location.href)
    productRoot.protocol = productRoot.protocol === 'https:' ? 'wss:' : 'ws:'
    productRoot.pathname = '/'
    productRoot.search = ''
    let rejected = false
    try {
      new WebSocket(productRoot.toString())
    } catch {
      rejected = true
    }
    return { calls: (window as unknown as { __w00HMRGuardCalls: string[] }).__w00HMRGuardCalls, rejected }
  })
  expect(actual).toEqual({ calls: ['WebSocket:/'], rejected: true })
})

test('W00-K03: primitives communicate only through supplied props and create no native transport, storage, cookie, IndexedDB, or navigation side effect', async ({ page }) => {
  await page.addInitScript(() => {
    const calls: string[] = []
    const forbidden = (name: string) => () => {
      calls.push(name)
      throw new Error(`W00 primitive unexpectedly used ${name}`)
    }
    const storage = ['localStorage', 'sessionStorage'] as const

    const nativeWebSocket = window.WebSocket
    window.fetch = forbidden('fetch') as typeof window.fetch
    window.XMLHttpRequest = class { constructor() { return forbidden('XMLHttpRequest')() } } as unknown as typeof XMLHttpRequest
    window.WebSocket = function guardedWebSocket(url: string | URL, protocols?: string | string[]) {
      const endpoint = new URL(String(url), location.href)
      const requestedProtocols = protocols === undefined ? [] : Array.isArray(protocols) ? protocols : [protocols]
      const isViteHMR = endpoint.hostname === location.hostname
        && endpoint.port === location.port
        && endpoint.pathname === '/'
        && endpoint.searchParams.has('token')
        && requestedProtocols.length === 1
        && ['vite-hmr', 'vite-ping'].includes(requestedProtocols[0])
      if (isViteHMR) return protocols === undefined ? new nativeWebSocket(url) : new nativeWebSocket(url, protocols)
      return forbidden(`WebSocket:${endpoint.pathname}`)()
    } as unknown as typeof WebSocket
    window.EventSource = class { constructor() { return forbidden('EventSource')() } } as unknown as typeof EventSource
    Object.defineProperty(Navigator.prototype, 'sendBeacon', { configurable: true, value: forbidden('sendBeacon') })
    Object.defineProperty(window, 'indexedDB', { configurable: true, get: forbidden('indexedDB') })
    Object.defineProperty(window, 'open', { configurable: true, value: forbidden('window.open') })
    Object.defineProperty(history, 'pushState', { configurable: true, value: forbidden('history.pushState') })
    Object.defineProperty(history, 'replaceState', { configurable: true, value: forbidden('history.replaceState') })
    for (const name of storage) Object.defineProperty(window, name, { configurable: true, get: forbidden(name) })
    Object.defineProperty(Document.prototype, 'cookie', {
      configurable: true,
      get: forbidden('document.cookie'),
      set: forbidden('document.cookie'),
    })
    Object.defineProperty(window, '__w00BoundaryCalls', { configurable: true, value: calls })
  })
  await page.goto('/tests/component/w00/shared-components.harness.html')
  const loadedURL = page.url()
  const mainFrameNavigations: string[] = []
  page.on('framenavigated', (frame) => {
    if (frame === page.mainFrame() && frame.url() !== loadedURL) mainFrameNavigations.push(frame.url())
  })

  await page.locator('#nickname').fill('Новый ник')
  await page.getByRole('button', { name: 'Войти' }).click()
  await page.getByRole('button', { name: 'Вернуться' }).click()

  const actual = await page.evaluate(() => ({
    events: JSON.parse(document.querySelector('#w00-events')?.textContent ?? '[]'),
    sideEffects: (window as unknown as { __w00BoundaryCalls: string[] }).__w00BoundaryCalls,
  }))
  expect(actual).toEqual({
    events: ['value:Новый ник', 'primary', 'recover'],
    sideEffects: [],
  })
  expect(mainFrameNavigations).toEqual([])
})

test('W00-K01/K02: browser loads all approved local font files with the declared face families and weights', async ({ page }) => {
  const fontResponses: string[] = []
  page.on('response', (response) => {
    if (response.url().endsWith('.ttf')) fontResponses.push(response.url())
  })
  await page.goto('/tests/component/w00/shared-components.harness.html')
  const requiredFaces = await page.evaluate(async () => {
    await Promise.all([
      document.fonts.load('400 16px "Russo One"'),
      document.fonts.load('400 16px "PT Sans"'),
      document.fonts.load('700 16px "PT Sans"'),
    ])
    await document.fonts.ready
    return [...document.fonts].map((face) => ({ family: face.family.replaceAll('"', ''), status: face.status, weight: face.weight }))
  })
  for (const required of [
    { family: 'Russo One', file: 'russoone-RussoOne-Regular.ttf', weight: '400' },
    { family: 'PT Sans', file: 'ptsans-PT_Sans-Web-Regular.ttf', weight: '400' },
    { family: 'PT Sans', file: 'ptsans-PT_Sans-Web-Bold.ttf', weight: '700' },
  ]) {
    expect(requiredFaces).toContainEqual({ family: required.family, status: 'loaded', weight: required.weight })
    const responseURL = fontResponses.find((url) => url.includes(required.file))
    expect(responseURL).toBeDefined()
    expect(new URL(responseURL!).origin).toBe(page.url().split('/').slice(0, 3).join('/'))
  }

})

test('W00-K01/K02: browser applies accepted semantic tokens and contrast pairs to ActionButton, Panel, TextField, and error FeedbackState', async ({ page }) => {
  await page.goto('/tests/component/w00/shared-components.harness.html')
  const primary = page.getByRole('button', { name: 'Войти', exact: true })
  const field = page.getByLabel('Имя игрока', { exact: true })
  const panel = page.getByRole('region', { name: 'Вход', exact: true })
  const feedback = page.getByRole('alert').filter({ hasText: 'Недостаточно энергии' })
  const panelTitle = panel.getByRole('heading', { name: 'Вход', exact: true })
  for (const [label, locator] of [
    ['ActionButton', primary],
    ['TextField', field],
    ['Panel', panel],
    ['error FeedbackState', feedback],
    ['Panel title', panelTitle],
  ] as const) {
    await expect(locator, `${label} is rendered exactly once`).toHaveCount(1)
  }
  const [button, input, panelStyle, feedbackStyle, heading, buttonBorder, inputBorder, panelBorder, tokens] = await Promise.all([
    primary.evaluate((element) => {
      const style = getComputedStyle(element)
      return {
        backgroundColor: style.backgroundColor,
        color: style.color,
        fontFamily: style.fontFamily,
        minHeight: style.minHeight,
        minWidth: style.minWidth,
      }
    }),
    field.evaluate((element) => {
      const style = getComputedStyle(element)
      return {
        backgroundColor: style.backgroundColor,
        color: style.color,
        fontFamily: style.fontFamily,
        fontVariantNumeric: style.fontVariantNumeric,
      }
    }),
    panel.evaluate((element) => {
      const style = getComputedStyle(element)
      return { backgroundColor: style.backgroundColor }
    }),
    feedback.evaluate((element) => {
      const style = getComputedStyle(element)
      return { backgroundColor: style.backgroundColor, color: style.color }
    }),
    panelTitle.evaluate((element) => ({ fontFamily: getComputedStyle(element).fontFamily })),
    computedBorder(primary),
    computedBorder(field),
    computedBorder(panel),
    page.evaluate(() => {
      const root = getComputedStyle(document.documentElement)
      const resolve = (name: string) => {
        const probe = document.createElement('span')
        probe.style.color = `var(${name})`
        document.body.append(probe)
        const value = getComputedStyle(probe).color
        probe.remove()
        return value
      }
      return {
        resolved: Object.fromEntries(['--ui-bg', '--ui-surface', '--ui-fg', '--ui-accent', '--ui-accent-fg', '--ui-border', '--ui-control-border', '--ui-error'].map((name) => [name, resolve(name)])),
        rawTokens: ['--ui-bg', '--ui-surface', '--ui-fg', '--ui-accent', '--ui-error', '--ui-space'].map((name) => [name, root.getPropertyValue(name).trim()]),
      }
    }),
  ])
  expect(tokens.rawTokens).toEqual(expect.arrayContaining([
    ['--ui-bg', 'oklch(0.21 0.018 255)'],
    ['--ui-surface', 'oklch(0.27 0.018 255)'],
    ['--ui-fg', 'oklch(0.94 0.006 100)'],
    ['--ui-accent', 'oklch(0.82 0.16 85)'],
    ['--ui-error', 'oklch(0.76 0.15 25)'],
    ['--ui-space', '4px'],
  ]))
  expect(button.fontFamily).toMatch(/PT Sans/i)
  expect(heading.fontFamily).toMatch(/Russo One/i)
  expect(input.fontFamily).toMatch(/PT Sans/i)
  expect(input.fontVariantNumeric).toContain('tabular-nums')
  expect(Number.parseFloat(button.minWidth)).toBeGreaterThanOrEqual(44)
  expect(Number.parseFloat(button.minHeight)).toBeGreaterThanOrEqual(44)
  expect(button.backgroundColor).toBe(tokens.resolved['--ui-accent'])
  expect(button.color).toBe(tokens.resolved['--ui-accent-fg'])
  expect(visibleBorderViolations(buttonBorder, tokens.resolved['--ui-accent'], 'ActionButton')).toEqual([])
  expect(panelStyle.backgroundColor).toBe(tokens.resolved['--ui-surface'])
  expect(visibleBorderViolations(panelBorder, tokens.resolved['--ui-border'], 'Panel')).toEqual([])
  expect(input.backgroundColor).toBe(tokens.resolved['--ui-bg'])
  expect(input.color).toBe(tokens.resolved['--ui-fg'])
  expect(visibleBorderViolations(inputBorder, tokens.resolved['--ui-control-border'], 'TextField')).toEqual([])
  expect(feedbackStyle.backgroundColor).toBe(tokens.resolved['--ui-surface'])
  expect(feedbackStyle.color).toBe(tokens.resolved['--ui-error'])
  expect(contrast(button.color, button.backgroundColor)).toBeGreaterThanOrEqual(4.5)
  expect(contrast(input.color, input.backgroundColor)).toBeGreaterThanOrEqual(4.5)
  expect(contrast(feedbackStyle.color, feedbackStyle.backgroundColor)).toBeGreaterThanOrEqual(4.5)
})

test('W00 border checker calibration accepts visible borders and rejects none and zero-width borders', async ({ page }) => {
  await page.goto('/tests/component/w00/shared-components.harness.html')
  const [visible, none, zero] = await Promise.all([
    computedBorder(page.locator('#adapter-border-visible')),
    computedBorder(page.locator('#adapter-border-none')),
    computedBorder(page.locator('#adapter-border-zero')),
  ])
  const expectedColor = 'rgb(18, 52, 86)'
  expect(visibleBorderViolations(visible, expectedColor, 'visible calibration')).toEqual([])
  expect(visibleBorderViolations(none, expectedColor, 'none calibration')).toEqual(expect.arrayContaining([
    expect.stringContaining('border style is none'),
  ]))
  expect(visibleBorderViolations(zero, expectedColor, 'zero calibration')).toEqual(expect.arrayContaining([
    expect.stringContaining('border has zero width'),
  ]))
})

test('W00-K01: keyboard Tab reaches a visible label and receives a visible focus indicator', async ({ page }) => {
  await page.goto('/tests/component/w00/shared-components.harness.html')
  await page.keyboard.press('Tab')
  await expect(page.locator('#adapter-positive-control')).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(page.locator('#adapter-tab-start')).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(page.locator('#adapter-tab-next')).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(page.locator('#adapter-viewport-action')).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(page.locator('#nickname')).toBeFocused()
  await expect(page.locator('label[for="nickname"]')).toBeVisible()
  const focus = await page.evaluate(() => {
    const element = document.activeElement as HTMLElement
    const style = getComputedStyle(element)
    return { boxShadow: style.boxShadow, outlineStyle: style.outlineStyle, outlineWidth: style.outlineWidth }
  })
  expect((focus.outlineStyle !== 'none' && Number.parseFloat(focus.outlineWidth) > 0) || focus.boxShadow !== 'none').toBe(true)
})

test('W00 motion checker calibration resolves variables and rejects excessive duration and forbidden properties', async ({ page }) => {
  await page.goto('/tests/component/w00/shared-components.harness.html')
  const validTargets = await page.locator('[data-motion-calibration="valid"]').all()
  const valid = await Promise.all(validTargets.map((locator, index) => computedMotion({ label: `valid motion calibration ${index + 1}`, locator })))
  expect(valid.length).toBe(10)
  for (const style of valid) expect(normalMotionViolations(style)).toEqual([])

  const tooSlow = await computedMotion({ label: 'slow motion calibration', locator: page.locator('#adapter-motion-too-slow') })
  const forbidden = await computedMotion({ label: 'forbidden property calibration', locator: page.locator('#adapter-motion-forbidden-property') })
  const cyclicValid = await computedMotion({ label: 'cyclic valid motion calibration', locator: page.locator('#adapter-motion-mismatched-valid') })
  const cyclicForbidden = await computedMotion({ label: 'cyclic forbidden motion calibration', locator: page.locator('#adapter-motion-mismatched-forbidden') })
  expect(normalMotionViolations(tooSlow)).toEqual(expect.arrayContaining([expect.stringContaining('exceeds 120ms')]))
  expect(normalMotionViolations(forbidden)).toEqual(expect.arrayContaining([expect.stringContaining('forbidden property width')]))
  expect(cyclicValid.transitionProperty.split(',')).toHaveLength(2)
  expect(cyclicValid.transitionDuration.split(',')).toHaveLength(1)
  expect(cyclicValid.transitionDelay.split(',')).toHaveLength(2)
  expect(normalMotionViolations(cyclicValid)).toEqual([])
  expect(cyclicForbidden.transitionProperty.split(',')).toHaveLength(2)
  expect(cyclicForbidden.transitionDuration.split(',')).toHaveLength(1)
  expect(cyclicForbidden.transitionDelay.split(',')).toHaveLength(1)
  expect(normalMotionViolations(cyclicForbidden)).toEqual(expect.arrayContaining([
    expect.stringContaining('forbidden property width'),
  ]))
})

test('W00 motion checker calibration verifies reduced motion and detects retained motion', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto('/tests/component/w00/shared-components.harness.html')
  const validTargets = await page.locator('[data-motion-calibration="valid"]').all()
  const valid = await Promise.all(validTargets.map((locator, index) => computedMotion({ label: `reduced motion calibration ${index + 1}`, locator })))
  expect(valid.length).toBe(10)
  for (const style of valid) expect(reducedMotionViolations(style)).toEqual([])

  const retained = await computedMotion({ label: 'retained reduced-motion calibration', locator: page.locator('#adapter-motion-retained') })
  expect(reducedMotionViolations(retained)).toEqual(expect.arrayContaining([
    expect.stringContaining('retains a transition'),
    expect.stringContaining('retains an animation'),
  ]))
})

test('W00-K02: normal computed motion resolves variables and permits only transform/opacity at 120ms or less on every shared primitive and state', async ({ page }) => {
  await page.goto('/tests/component/w00/shared-components.harness.html')
  const motion = await Promise.all(productMotionTargets(page).map(computedMotion))
  expect(motion).toHaveLength(10)
  for (const style of motion) expect(normalMotionViolations(style)).toEqual([])
})

test('W00-K02: reduced motion disables transitions and animations on every shared primitive and state', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto('/tests/component/w00/shared-components.harness.html')
  const motion = await Promise.all(productMotionTargets(page).map(computedMotion))
  expect(motion).toHaveLength(10)
  for (const style of motion) expect(reducedMotionViolations(style)).toEqual([])
})
