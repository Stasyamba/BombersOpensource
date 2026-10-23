import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

type Cleanup = () => void

const state = vi.hoisted(() => ({
  canvas: {} as HTMLCanvasElement,
  destroy: vi.fn(),
  destroyBeforeRenderer: vi.fn(),
  effect: undefined as (() => Cleanup | undefined) | undefined,
  host: undefined as HTMLDivElement | undefined,
  init: vi.fn(),
  rendererInitialized: false,
}))

vi.mock('pixi.js', () => ({
  Application: class {
    canvas = state.canvas

    destroy(...args: unknown[]) {
      if (state.rendererInitialized) {
        state.destroy(...args)
      } else {
        state.destroyBeforeRenderer(...args)
      }
    }

    async init(...args: unknown[]) {
      await state.init(...args)
      state.rendererInitialized = true
    }
  },
}))

vi.mock('react', () => ({
  useEffect(effect: () => Cleanup | undefined) {
    state.effect = effect
  },
  useRef() {
    return { current: state.host }
  },
}))

import { WebBootstrap } from '../../../src/bootstrap/WebBootstrap'

function deferred<T>() {
  let reject!: (reason?: unknown) => void
  let resolve!: (value: T | PromiseLike<T>) => void
  const promise = new Promise<T>((promiseResolve, promiseReject) => {
    resolve = promiseResolve
    reject = promiseReject
  })

  return { promise, reject, resolve }
}

async function flushAsyncWork() {
  await Promise.resolve()
  await Promise.resolve()
}

function mount() {
  const rootElement = {
    dataset: { webBootstrap: 'loading' },
  } as unknown as HTMLElement
  const replaceChildren = vi.fn()
  state.host = { replaceChildren } as unknown as HTMLDivElement

  WebBootstrap({ rootElement })

  if (state.effect === undefined) {
    throw new Error('WebBootstrap did not register its effect')
  }

  const cleanup = state.effect()
  if (cleanup === undefined) {
    throw new Error('WebBootstrap effect did not return cleanup')
  }

  return { cleanup, replaceChildren, rootElement }
}

describe('WebBootstrap lifecycle', () => {
  beforeEach(() => {
    state.destroy.mockReset()
    state.destroyBeforeRenderer.mockReset()
    state.effect = undefined
    state.host = undefined
    state.init.mockReset()
    state.rendererInitialized = false
    vi.stubGlobal('window', {})
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('sets ready and attaches the Pixi canvas only after initialization completes', async () => {
    const initialization = deferred<void>()
    state.init.mockReturnValueOnce(initialization.promise)

    const { cleanup, replaceChildren, rootElement } = mount()

    expect(rootElement.dataset.webBootstrap).toBe('loading')
    expect(replaceChildren).not.toHaveBeenCalled()

    initialization.resolve()
    await flushAsyncWork()

    expect(replaceChildren).toHaveBeenCalledExactlyOnceWith(state.canvas)
    expect(rootElement.dataset.webBootstrap).toBe('ready')

    cleanup()
    expect(rootElement.dataset.webBootstrap).toBe('stopped')
    expect(state.destroy).toHaveBeenCalledExactlyOnceWith(true)
  })

  it('handles rejected initialization before unmount without destroying an uninitialized renderer', async () => {
    const initializationError = new Error('F02 Pixi initialization failed')
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => undefined)
    state.init.mockRejectedValueOnce(initializationError)

    const { cleanup, replaceChildren, rootElement } = mount()
    await flushAsyncWork()

    expect(rootElement.dataset.webBootstrap).toBe('error')
    expect(replaceChildren).not.toHaveBeenCalled()
    expect(consoleError).toHaveBeenCalledWith('Web bootstrap failed', initializationError)

    cleanup()
    expect(rootElement.dataset.webBootstrap).toBe('stopped')
    expect(state.destroy).not.toHaveBeenCalled()
    expect(state.destroyBeforeRenderer).not.toHaveBeenCalled()
    consoleError.mockRestore()
  })

  it('handles unmount before rejected initialization without a second destroy attempt', async () => {
    const initialization = deferred<void>()
    state.init.mockReturnValueOnce(initialization.promise)

    const { cleanup, replaceChildren, rootElement } = mount()
    cleanup()
    initialization.reject(new Error('F02 renderer is unavailable'))
    await flushAsyncWork()

    expect(rootElement.dataset.webBootstrap).toBe('stopped')
    expect(replaceChildren).not.toHaveBeenCalled()
    expect(state.destroy).not.toHaveBeenCalled()
    expect(state.destroyBeforeRenderer).not.toHaveBeenCalled()
  })

  it('defers one destroy until a pending initialization settles after unmount', async () => {
    const initialization = deferred<void>()
    state.init.mockReturnValueOnce(initialization.promise)

    const { cleanup, replaceChildren, rootElement } = mount()
    cleanup()

    expect(rootElement.dataset.webBootstrap).toBe('stopped')
    expect(state.destroy).not.toHaveBeenCalled()

    initialization.resolve()
    await flushAsyncWork()

    expect(replaceChildren).not.toHaveBeenCalled()
    expect(rootElement.dataset.webBootstrap).toBe('stopped')
    expect(state.destroy).toHaveBeenCalledExactlyOnceWith(true)
  })

  it('makes repeated cleanup safe and destroys one initialized application once', async () => {
    state.init.mockResolvedValueOnce(undefined)
    const { cleanup, rootElement } = mount()
    await flushAsyncWork()

    cleanup()
    cleanup()

    expect(rootElement.dataset.webBootstrap).toBe('stopped')
    expect(state.destroy).toHaveBeenCalledExactlyOnceWith(true)
  })
})
