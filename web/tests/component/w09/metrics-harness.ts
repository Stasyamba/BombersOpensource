import { createMovementMetrics, type MovementMetricSnapshot } from '../../../src/telemetry/movement/movementMetrics'

type HarnessResult = {
  provenance: 'programmatic-input-to-rAF-proxy'
  intentionalStallMS: number
  actualStallMS: number
  frameGapMS: number
  timestamps: { inputAtMS: number; handlerStartedMS: number; firstRafHandOffMS: number; previousRafMS: number }
  snapshot: MovementMetricSnapshot
  overhead: { sampleCount: number; baselineMS: number; collectorMS: number; additionalMS: number }
  longAnimationFrameSupported: boolean
}

declare global {
  interface Window {
    __w09Harness?: { runIntentionalStall(): Promise<HarnessResult> }
  }
}

const root = document.querySelector<HTMLElement>('#w09-harness')!
const trigger = document.querySelector<HTMLButtonElement>('#w09-stall')!
const output = document.querySelector<HTMLOutputElement>('#w09-result')!
const intentionalStallMS = 100
const overheadSampleCount = 20
let latestFrameMS = 0

const config = {
  coordinateUnitsPerCell: 40_000n,
  visibleJumpThresholdCells: 0.05,
  frameBudgetMS: 16.7,
  detailPolicy: { maxDetailsPerWindow: 1, sampleEvery: 1 },
  maxRetainedSummaries: 3,
}

function nextFrame(): Promise<number> {
  return new Promise((resolve) => requestAnimationFrame(() => resolve(performance.now())))
}

function frameLoop(frameMS: number) {
  latestFrameMS = frameMS
  requestAnimationFrame(frameLoop)
}

function measureCollectorOverhead(): HarnessResult['overhead'] {
  const baselineStartedMS = performance.now()
  for (let index = 0; index < overheadSampleCount; index++) {
    void index
  }
  const baselineMS = performance.now() - baselineStartedMS

  const collector = createMovementMetrics(config)
  const collectorStartedMS = performance.now()
  for (let index = 0; index < overheadSampleCount; index++) {
    collector.observeBatch({ actorId: 'hero-own', updateId: `browser-overhead-${index}`, observations: [{ kind: 'frame', actorId: 'hero-own', updateId: `browser-overhead-${index}`, previousRafMS: index, rafMS: index + 1 }] })
  }
  collector.snapshot()
  const collectorMS = performance.now() - collectorStartedMS
  return { sampleCount: overheadSampleCount, baselineMS, collectorMS, additionalMS: collectorMS - baselineMS }
}

requestAnimationFrame(frameLoop)
createMovementMetrics(config)
root.dataset.w09Api = 'ready'

async function runIntentionalStall(): Promise<HarnessResult> {
  if (latestFrameMS === 0) await nextFrame()
  const previousFrameMS = latestFrameMS
  return new Promise((resolve, reject) => {
    trigger.onclick = () => {
      const collector = createMovementMetrics(config)
      const inputAtMS = performance.now()
      const handlerStartedMS = performance.now()
      const stallStartedMS = performance.now()
      while (performance.now() - stallStartedMS < intentionalStallMS) {
        // Intentional local main-thread stall for MET-04 browser instrumentation.
      }
      const actualStallMS = performance.now() - stallStartedMS
      requestAnimationFrame(() => {
        const firstRafHandOffMS = performance.now()
        collector.observeBatch({ actorId: 'hero-own', updateId: 'browser-stall-1', observations: [
          { kind: 'frame', actorId: 'hero-own', updateId: 'browser-stall-1', previousRafMS: previousFrameMS, rafMS: firstRafHandOffMS },
          { kind: 'input-render', actorId: 'hero-own', updateId: 'browser-stall-1', inputAtMS, handlerStartedMS, firstRafHandOffMS },
        ] })
        let snapshot: MovementMetricSnapshot
        try {
          snapshot = collector.snapshot()
        } catch (error) {
          reject(error)
          return
        }
        const result: HarnessResult = {
          provenance: 'programmatic-input-to-rAF-proxy',
          intentionalStallMS,
          actualStallMS,
          frameGapMS: firstRafHandOffMS - previousFrameMS,
          timestamps: { inputAtMS, handlerStartedMS, firstRafHandOffMS, previousRafMS: previousFrameMS },
          snapshot,
          overhead: measureCollectorOverhead(),
          longAnimationFrameSupported: PerformanceObserver.supportedEntryTypes.includes('long-animation-frame'),
        }
        output.value = JSON.stringify(result)
        resolve(result)
      })
    }
    trigger.click()
  })
}

window.__w09Harness = { runIntentionalStall }
