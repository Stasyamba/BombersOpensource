import { readFile } from 'node:fs/promises'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, expectTypeOf, it } from 'vitest'

import { advance, type AdvanceResult, type LocalGrid, type MovementState, type Point } from '../../../src/game/movement/model'
import { cardinalCornerCases, midAssistBlockerCase } from '../../../../tests/fixtures/W01/movement-model-contract'
import {
  applyOwnHeroInput,
  advanceOwnHeroPrediction,
  createOwnHeroPrediction,
  reconcileOwnHero,
  type AuthoritativeOwnHeroState,
  type OwnHeroInput,
  type OwnHeroPrediction,
  type OwnHeroPredictionAdapter,
  type ReconciliationResult,
} from '../../../src/game/prediction/model'

type RawPoint = { x: number; y: number }
type RawState = { cursor: number; at_us: number; world_revision: number; position: RawPoint; held: string[] }
type RawInput = { cursor: number; at_us: number; direction: string; pressed: boolean }
type RawFixture = {
  version: string
  units: { coordinate: string; time: string; coordinate_units_per_cell: number }
  actors: { own: string; other: string }
  open_grid: RawGrid
  detour_grid: RawGrid
  immediate: { initial: RawState; input: RawInput; target_us: number; speed_units_per_second: number; expected: { position: RawPoint; held: string[] } }
  historical_confirmation: {
    first_input: RawInput
    second_input: RawInput
    confirmation: RawState
    target_us: number
    old_speed_units_per_second: number
    new_speed_units_per_second: number
    expected: { historical_position: RawPoint; new_revision_position: RawPoint; raw_error: RawPoint; current_position: RawPoint; pending_cursors: number[]; replay_from_us: number }
  }
  world_change_replay: {
    initial: RawState
    first_input: RawInput
    confirmation: RawState
    second_input: RawInput
    target_us: number
    blocked_cell: { col: number; row: number }
    blocker_opens_at_us: number
    speed_changes_at_us: number
    speed_before_units_per_second: number
    speed_after_units_per_second: number
    expected: { position: RawPoint; pending_cursors: number[] }
  }
  safe_correction: {
    initial: RawState
    authoritative: RawState
    expected_raw_error: RawPoint
    expected_route: RawPoint[]
  }
}

type RawGrid = {
  origin: { col: number; row: number }
  width_cells: number
  height_cells: number
  passable: boolean[]
}

describe('W05 own-hero prediction and reconciliation public contract', () => {
  it('W05 fixture decodes all independently specified fields, not only its scenario count', async () => {
    const fixture = await loadFixture()

    expect(fixture.version).toBe('w05-own-hero-reconciliation/v1')
    expect(fixture.units).toEqual({ coordinate: 'world-unit', time: 'microsecond', coordinate_units_per_cell: 40_000 })
    expect(fixture.actors).toEqual({ own: 'hero-ours', other: 'hero-rival' })
    expect(fixture.open_grid).toEqual({ origin: { col: 0, row: 0 }, width_cells: 4, height_cells: 1, passable: [true, true, true, true] })
    expect(fixture.detour_grid).toEqual({ origin: { col: 0, row: 0 }, width_cells: 3, height_cells: 2, passable: [true, false, true, true, true, true] })
    expect(fixture.immediate).toEqual({
      initial: { cursor: 0, at_us: 0, world_revision: 1, position: { x: 0, y: 0 }, held: [] },
      input: { cursor: 1, at_us: 0, direction: 'right', pressed: true },
      target_us: 100_000,
      speed_units_per_second: 100_000,
      expected: { position: { x: 10_000, y: 0 }, held: ['right'] },
    })
    expect(fixture.historical_confirmation).toEqual({
      first_input: { cursor: 1, at_us: 0, direction: 'right', pressed: true },
      second_input: { cursor: 2, at_us: 100_000, direction: 'left', pressed: true },
      confirmation: { cursor: 1, at_us: 100_000, world_revision: 2, position: { x: 8_000, y: 0 }, held: ['right'] },
      target_us: 200_000,
      old_speed_units_per_second: 100_000,
      new_speed_units_per_second: 80_000,
      expected: { historical_position: { x: 10_000, y: 0 }, new_revision_position: { x: 8_000, y: 0 }, raw_error: { x: -2_000, y: 0 }, current_position: { x: 0, y: 0 }, pending_cursors: [2], replay_from_us: 100_000 },
    })
    expect(fixture.world_change_replay).toEqual({
      initial: { cursor: 0, at_us: 100_000, world_revision: 1, position: { x: 10_000, y: 0 }, held: ['right'] },
      first_input: { cursor: 1, at_us: 100_000, direction: 'right', pressed: false },
      confirmation: { cursor: 1, at_us: 100_000, world_revision: 2, position: { x: 10_000, y: 0 }, held: [] },
      second_input: { cursor: 2, at_us: 100_000, direction: 'right', pressed: true },
      target_us: 350_000,
      blocked_cell: { col: 1, row: 0 },
      blocker_opens_at_us: 250_000,
      speed_changes_at_us: 300_000,
      speed_before_units_per_second: 100_000,
      speed_after_units_per_second: 200_000,
      expected: { position: { x: 25_000, y: 0 }, pending_cursors: [2] },
    })
    expect(fixture.safe_correction).toEqual({
      initial: { cursor: 0, at_us: 0, world_revision: 1, position: { x: 80_000, y: 0 }, held: [] },
      authoritative: { cursor: 0, at_us: 0, world_revision: 2, position: { x: 0, y: 0 }, held: [] },
      expected_raw_error: { x: -80_000, y: 0 },
      expected_route: [{ x: 80_000, y: 0 }, { x: 80_000, y: 40_000 }, { x: 0, y: 40_000 }, { x: 0, y: 0 }],
    })
  })

  it('W05-K01 fixes own-actor, exact logical-time, adapter, history, raw-error, and rejection ownership', () => {
    expectTypeOf<OwnHeroInput>().toMatchTypeOf<{ cursor: bigint; atUS: bigint; action: { direction: 'up' | 'down' | 'left' | 'right'; pressed: boolean } }>()
    expectTypeOf<AuthoritativeOwnHeroState>().toMatchTypeOf<{ actorID: string; cursor: bigint; atUS: bigint; worldRevision: bigint; state: MovementState }>()
    expectTypeOf<OwnHeroPredictionAdapter>().toMatchTypeOf<{
      advance: (request: { state: MovementState; fromUS: bigint; toUS: bigint; worldRevision: bigint }) => AdvanceResult
      planCorrection: (request: { from: Point; to: Point; worldRevision: bigint }) => unknown
    }>()
    expectTypeOf<OwnHeroPrediction>().toMatchTypeOf<{
      actorID: string
      confirmed: AuthoritativeOwnHeroState
      current: { atUS: bigint; state: MovementState }
      pendingInputs: readonly OwnHeroInput[]
      rejected: readonly { code: string; field: string }[]
    }>()
    expectTypeOf<ReconciliationResult>().toMatchTypeOf<{
      comparison?: { rawError: Point; predicted: MovementState; authoritative: MovementState }
      replay: { fromUS: bigint; toUS: bigint; inputCursors: readonly bigint[] }
    }>()
  })

  it('W05-K01 / SMO-22 partial: render-cadence projections retain one own-hero logical state', async () => {
    const fixture = await loadFixture()
    const base = {
      ...confirmation(fixture.actors.own, fixture.immediate.initial),
      state: state({ x: 0, y: 0 }, [], [{ col: 0n, row: 0n }]),
    }
    const localInput = input(fixture.immediate.input)
    const adapterResults: AdvanceResult[] = []
    const adapter = freezingAdapter(fixedAdapter(fixture.open_grid, fixture.immediate.speed_units_per_second), adapterResults)
    const inputApplied = applyOwnHeroInput(createOwnHeroPrediction(base), localInput, 0n, adapter)
    const cadenceStart = freezeDeep(structuredClone(inputApplied.prediction))
    const cadenceStartBefore = structuredClone(cadenceStart)
    const frequent25BeforeAdapter = adapterResults.length
    const frequent25 = advanceOwnHeroPrediction(cadenceStart, 25_000n, adapter)
    const frequent25Adapter = oneNewAdapterResult(adapterResults, frequent25BeforeAdapter)
    const frequent25Input = freezeDeep(structuredClone(frequent25.prediction))
    const frequent25Before = structuredClone(frequent25Input)
    const frequent50BeforeAdapter = adapterResults.length
    const frequent50 = advanceOwnHeroPrediction(frequent25Input, 50_000n, adapter)
    const frequent50Adapter = oneNewAdapterResult(adapterResults, frequent50BeforeAdapter)
    const frequent50Input = freezeDeep(structuredClone(frequent50.prediction))
    const frequent50Before = structuredClone(frequent50Input)
    const frequent75BeforeAdapter = adapterResults.length
    const frequent75 = advanceOwnHeroPrediction(frequent50Input, 75_000n, adapter)
    const frequent75Adapter = oneNewAdapterResult(adapterResults, frequent75BeforeAdapter)
    const frequent75Input = freezeDeep(structuredClone(frequent75.prediction))
    const frequent75Before = structuredClone(frequent75Input)
    const frequent100BeforeAdapter = adapterResults.length
    const frequent100 = advanceOwnHeroPrediction(frequent75Input, 100_000n, adapter)
    const frequent100Adapter = oneNewAdapterResult(adapterResults, frequent100BeforeAdapter)
    const sparseStart = freezeDeep(structuredClone(cadenceStart))
    const sparseStartBefore = structuredClone(sparseStart)
    const sparse100BeforeAdapter = adapterResults.length
    const sparse100 = advanceOwnHeroPrediction(sparseStart, 100_000n, adapter)
    const sparse100Adapter = oneNewAdapterResult(adapterResults, sparse100BeforeAdapter)

    expect(cadenceStart).toEqual(cadenceStartBefore)
    expect(frequent25Input).toEqual(frequent25Before)
    expect(frequent50Input).toEqual(frequent50Before)
    expect(frequent75Input).toEqual(frequent75Before)
    expect(sparseStart).toEqual(sparseStartBefore)
    expect(frequent25).toEqual({ prediction: predictionState(fixture.actors.own, base, { atUS: 25_000n, state: state({ x: 2_500, y: 0 }, ['right'], [{ col: 0n, row: 0n }]) }, [localInput]) })
    expect(frequent50).toEqual({ prediction: predictionState(fixture.actors.own, base, { atUS: 50_000n, state: state({ x: 5_000, y: 0 }, ['right'], [{ col: 0n, row: 0n }]) }, [localInput]) })
    expect(frequent75).toEqual({ prediction: predictionState(fixture.actors.own, base, { atUS: 75_000n, state: state({ x: 7_500, y: 0 }, ['right'], [{ col: 0n, row: 0n }]) }, [localInput]) })
    expect(frequent100).toEqual({ prediction: predictionState(fixture.actors.own, base, { atUS: 100_000n, state: state({ x: 10_000, y: 0 }, ['right'], [{ col: 0n, row: 0n }]) }, [localInput]) })
    expect(sparse100).toEqual({ prediction: predictionState(fixture.actors.own, base, { atUS: 100_000n, state: state({ x: 10_000, y: 0 }, ['right'], [{ col: 0n, row: 0n }]) }, [localInput]) })
    expect(frequent100.prediction).toEqual(sparse100.prediction)
    expect(frequent25.prediction).not.toBe(cadenceStart)
    expect(sparse100.prediction).not.toBe(sparseStart)
    expectDetachedCadenceCurrent(frequent25.prediction.current.state, frequent25Adapter)
    expectDetachedCadenceCurrent(frequent50.prediction.current.state, frequent50Adapter)
    expectDetachedCadenceCurrent(frequent75.prediction.current.state, frequent75Adapter)
    expectDetachedCadenceCurrent(frequent100.prediction.current.state, frequent100Adapter)
    expectDetachedCadenceCurrent(sparse100.prediction.current.state, sparse100Adapter)
    expect(adapterResults).not.toHaveLength(0)
    expect(adapterResults.every((result) => Object.isFrozen(result) && Object.isFrozen(result.state) && Object.isFrozen(result.state.position))).toBe(true)
  })

  it('W05-K01 / SMT-03 partial: the supplied W01 adapter preserves early/late corners and stops at an intermediate blocker', () => {
    for (const scenario of cardinalCornerCases) expect(advance(scenario.request)).toEqual(scenario.expected)
    expect(advance(midAssistBlockerCase.request)).toEqual(midAssistBlockerCase.expected)
  })

  it('W05 fixture keeps a blocker opening and speed change as independent exact W01 adapter data', async () => {
    const fixture = await loadFixture()
    const result = changedWorldAdapter(fixture).advance({
      state: state({ x: 10_000, y: 0 }, ['right']),
      fromUS: 100_000n,
      toUS: BigInt(fixture.world_change_replay.target_us),
      worldRevision: 2n,
    })

    expect(result.state).toEqual(state(fixture.world_change_replay.expected.position, ['right']))
    expect(result.segments.map((segment) => ({ from: segment.from, to: segment.to }))).toEqual([
      { from: { x: 10_000n, y: 0n }, to: { x: 15_000n, y: 0n } },
      { from: { x: 15_000n, y: 0n }, to: { x: 25_000n, y: 0n } },
    ])
  })

  it('W05 fixture gives distinct historical positions for old and new world revisions', async () => {
    const fixture = await loadFixture()
    const adapter = revisionAdapter(fixture)
    const oldRevision = adapter.advance({ state: state({ x: 0, y: 0 }, ['right']), fromUS: 0n, toUS: 100_000n, worldRevision: 1n })
    const newRevision = adapter.advance({ state: state({ x: 0, y: 0 }, ['right']), fromUS: 0n, toUS: 100_000n, worldRevision: 2n })

    expect(oldRevision.state).toEqual(state(fixture.historical_confirmation.expected.historical_position, ['right']))
    expect(newRevision.state).toEqual(state(fixture.historical_confirmation.expected.new_revision_position, ['right']))
    expect(oldRevision.state.position).not.toEqual(newRevision.state.position)
  })

  it('W05-K01: own hero reacts immediately to local input without a transport round trip', async () => {
    const fixture = await loadFixture()
    const base = confirmation(fixture.actors.own, fixture.immediate.initial)
    const prediction = createOwnHeroPrediction(base)
    const result = applyOwnHeroInput(prediction, input(fixture.immediate.input), BigInt(fixture.immediate.target_us), fixedAdapter(fixture.open_grid, fixture.immediate.speed_units_per_second))

    expect(result.accepted).toBe(true)
    expect(result.rejection).toBeUndefined()
    expect(result.prediction.current).toEqual({
      atUS: 100_000n,
      state: state(fixture.immediate.expected.position, fixture.immediate.expected.held),
    })
    expect(result.prediction.pendingInputs).toEqual([input(fixture.immediate.input)])
    expect(result.prediction.confirmed).toEqual(base)
  })

  it('W05-K01: confirmation compares the matching historical logical time, then replays only the unconfirmed remainder', async () => {
    const fixture = await loadFixture()
    const calls: Array<{ fromUS: bigint; toUS: bigint; worldRevision: bigint }> = []
    const adapter = recordingAdapter(revisionAdapter(fixture), calls)
    const first = input(fixture.historical_confirmation.first_input)
    const second = input(fixture.historical_confirmation.second_input)
    const base = confirmation(fixture.actors.own, fixture.immediate.initial)
    const afterFirst = applyOwnHeroInput(createOwnHeroPrediction(base), first, 100_000n, adapter)
    const afterSecond = applyOwnHeroInput(afterFirst.prediction, second, BigInt(fixture.historical_confirmation.target_us), adapter)
    calls.length = 0
    const result = reconcileOwnHero(afterSecond.prediction, confirmation(fixture.actors.own, fixture.historical_confirmation.confirmation), BigInt(fixture.historical_confirmation.target_us), adapter)

    expect(result.ignored).toBe(false)
    expect(result.comparison).toEqual({
      cursor: 1n,
      atUS: 100_000n,
      predicted: state(fixture.historical_confirmation.expected.historical_position, ['right']),
      authoritative: state(fixture.historical_confirmation.expected.new_revision_position, ['right']),
      rawError: bigPoint(fixture.historical_confirmation.expected.raw_error),
    })
    expect(result.prediction.current).toEqual({
      atUS: 200_000n,
      state: state(fixture.historical_confirmation.expected.current_position, ['right', 'left']),
    })
    expect(result.prediction.pendingInputs.map((entry) => entry.cursor)).toEqual([2n])
    expect(result.replay).toEqual({ fromUS: BigInt(fixture.historical_confirmation.expected.replay_from_us), toUS: 200_000n, inputCursors: [2n] })
    expect(calls).toContainEqual({ fromUS: 100_000n, toUS: 200_000n, worldRevision: 2n })
  })

  it('W05-K02 regression: nonzero historical error does not rewind display after pending replay converges at the current time', async () => {
    const fixture = await loadFixture()
    const correctionCalls: Array<{ from: Point; to: Point; worldRevision: bigint }> = []
    const revision = revisionAdapter(fixture)
    const adapter: OwnHeroPredictionAdapter = {
      advance: (request) => revision.advance(request),
      planCorrection(request) {
        correctionCalls.push(request)
        return { kind: 'smooth', path: [request.from, request.to] }
      },
    }
    const base = confirmation(fixture.actors.own, fixture.immediate.initial)
    const afterRight = applyOwnHeroInput(createOwnHeroPrediction(base), input(fixture.historical_confirmation.first_input), 100_000n, adapter)
    const afterLeft = applyOwnHeroInput(afterRight.prediction, input(fixture.historical_confirmation.second_input), 200_000n, adapter)
    const displayBeforeReconcile = structuredClone(afterLeft.prediction.display)
    const result = reconcileOwnHero(afterLeft.prediction, confirmation(fixture.actors.own, fixture.historical_confirmation.confirmation), 200_000n, adapter)

    expect(result.comparison?.rawError).toEqual(bigPoint(fixture.historical_confirmation.expected.raw_error))
    expect(result.prediction.current).toEqual({
      atUS: 200_000n,
      state: state(fixture.historical_confirmation.expected.current_position, ['right', 'left']),
    })
    expect(result.prediction.display).toEqual(displayBeforeReconcile)
    expect(result.prediction.display).toEqual({ position: { x: 0n, y: 0n } })
    expect(correctionCalls).toEqual([])
  })

  it('W05-K03: delayed duplicate and out-of-order confirmations are exactly-once no-ops', async () => {
    const fixture = await loadFixture()
    const adapter = revisionAdapter(fixture)
    const first = input(fixture.historical_confirmation.first_input)
    const second = input(fixture.historical_confirmation.second_input)
    const base = confirmation(fixture.actors.own, fixture.immediate.initial)
    const afterFirst = applyOwnHeroInput(createOwnHeroPrediction(base), first, 100_000n, adapter)
    const afterSecond = applyOwnHeroInput(afterFirst.prediction, second, 200_000n, adapter)
    const firstConfirmation = confirmation(fixture.actors.own, fixture.historical_confirmation.confirmation)
    const confirmedOnce = reconcileOwnHero(afterSecond.prediction, firstConfirmation, 200_000n, adapter)
    const duplicate = reconcileOwnHero(confirmedOnce.prediction, firstConfirmation, 200_000n, adapter)
    const confirmationTwo = confirmation(fixture.actors.own, {
      cursor: 2,
      at_us: 200_000,
      world_revision: 2,
      position: fixture.historical_confirmation.expected.current_position,
      held: ['right', 'left'],
    })
    const confirmedTwice = reconcileOwnHero(confirmedOnce.prediction, confirmationTwo, 200_000n, adapter)
    const outOfOrder = reconcileOwnHero(confirmedTwice.prediction, firstConfirmation, 200_000n, adapter)

    expect(duplicate).toEqual({
      ignored: true,
      comparison: undefined,
      prediction: confirmedOnce.prediction,
      replay: { fromUS: 200_000n, toUS: 200_000n, inputCursors: [] },
    })
    expect(confirmedTwice.prediction.pendingInputs).toEqual([])
    expect(outOfOrder).toEqual({
      ignored: true,
      comparison: undefined,
      prediction: confirmedTwice.prediction,
      replay: { fromUS: 200_000n, toUS: 200_000n, inputCursors: [] },
    })
  })

  it('W05-K03: a state-changing pending input replays across the supplied blocker, speed, and world-revision timeline', async () => {
    const fixture = await loadFixture()
    const world = fixture.world_change_replay
    const base = confirmation(fixture.actors.own, world.initial)
    const calls: Array<{ fromUS: bigint; toUS: bigint; worldRevision: bigint }> = []
    const adapter = recordingAdapter(changedWorldAdapter(fixture), calls)
    const afterFirst = applyOwnHeroInput(createOwnHeroPrediction(base), input(world.first_input), 100_000n, adapter)
    const afterSecond = applyOwnHeroInput(afterFirst.prediction, input(world.second_input), BigInt(world.target_us), adapter)
    const result = reconcileOwnHero(afterSecond.prediction, confirmation(fixture.actors.own, world.confirmation), BigInt(world.target_us), adapter)

    expect(result.comparison?.rawError).toEqual({ x: 0n, y: 0n })
    expect(result.replay).toEqual({ fromUS: 100_000n, toUS: 350_000n, inputCursors: [2n] })
    expect(result.prediction.current).toEqual({
      atUS: 350_000n,
      state: state(world.expected.position, ['right']),
    })
    expect(result.prediction.pendingInputs.map((entry) => entry.cursor)).toEqual([2n])
    expect(result.prediction.confirmed.worldRevision).toBe(2n)
    expect(calls).toContainEqual({ fromUS: 100_000n, toUS: 350_000n, worldRevision: 2n })
  })

  it('W05-K02: raw model error survives smoothing and correction takes the adapter-supplied passable detour', async () => {
    const fixture = await loadFixture()
    const correctionCalls: Array<{ from: Point; to: Point; worldRevision: bigint }> = []
    const route = fixture.safe_correction.expected_route.map(point)
    const adapter: OwnHeroPredictionAdapter = {
      advance: ({ state: current }) => ({ state: current, segments: [], contacts: [] }),
      planCorrection(request) {
        correctionCalls.push(request)
        return { kind: 'smooth', path: route }
      },
    }
    const prediction = createOwnHeroPrediction(confirmation(fixture.actors.own, fixture.safe_correction.initial))
    const result = reconcileOwnHero(prediction, confirmation(fixture.actors.own, fixture.safe_correction.authoritative), 0n, adapter)

    expect(result.comparison?.rawError).toEqual(bigPoint(fixture.safe_correction.expected_raw_error))
    expect(result.prediction.current.state.position).toEqual({ x: 0n, y: 0n })
    expect(result.prediction.display).toEqual({ position: { x: 80_000n, y: 0n }, correction: { kind: 'smooth', path: route } })
    expect(correctionCalls).toEqual([{ from: { x: 80_000n, y: 0n }, to: { x: 0n, y: 0n }, worldRevision: 2n }])
    expect(route).toEqual([{ x: 80_000n, y: 0n }, { x: 80_000n, y: 40_000n }, { x: 0n, y: 40_000n }, { x: 0n, y: 0n }])
    expect(route).not.toContainEqual({ x: 40_000n, y: 0n })
  })

  it('W05-K01/K03 returns complete detached success and ignored results without mutating caller inputs or adapter output', async () => {
    const fixture = await loadFixture()
    const base = freezeDeep(confirmation(fixture.actors.own, fixture.immediate.initial))
    const localInput = freezeDeep(input(fixture.immediate.input))
    const adapterResult = freezeDeep(advance({
      state: state({ x: 0, y: 0 }, ['right']),
      grid: grid(fixture.open_grid),
      speedUnitsPerSecond: 100_000n,
      elapsedUS: 100_000n,
      blockers: [],
      hazards: [],
    }))
    const adapter: OwnHeroPredictionAdapter = {
      advance: () => adapterResult,
      planCorrection: () => undefined,
    }
    const initial = createOwnHeroPrediction(base)
    const initialBefore = structuredClone(initial)
    freezeDeep(initial)
    const applied = applyOwnHeroInput(initial, localInput, 100_000n, adapter)
    const expectedApplied = predictionState(fixture.actors.own, base, { atUS: 100_000n, state: state({ x: 10_000, y: 0 }, ['right']) }, [localInput])

    expect(applied).toEqual({ accepted: true, prediction: expectedApplied })
    expect(initial).toEqual(initialBefore)
    expect(base).toEqual(confirmation(fixture.actors.own, fixture.immediate.initial))
    expect(localInput).toEqual(input(fixture.immediate.input))
    expect(adapterResult).toEqual({
      state: state({ x: 10_000, y: 0 }, ['right']),
      segments: [{ fromUS: 0n, toUS: 100_000n, from: { x: 0n, y: 0n }, to: { x: 10_000n, y: 0n }, direction: 'right' }],
      contacts: [],
    })
    expect(applied.prediction).not.toBe(initial)
    expect(applied.prediction.confirmed).not.toBe(base)
    expect(applied.prediction.pendingInputs[0]).not.toBe(localInput)
    expect(applied.prediction.current.state).not.toBe(adapterResult.state)

    const authoritative = freezeDeep(confirmation(fixture.actors.own, {
      cursor: 1,
      at_us: 100_000,
      world_revision: 2,
      position: { x: 10_000, y: 0 },
      held: ['right'],
    }))
    const accepted = reconcileOwnHero(applied.prediction, authoritative, 100_000n, adapter)
    const expectedAccepted = predictionState(fixture.actors.own, authoritative, { atUS: 100_000n, state: state({ x: 10_000, y: 0 }, ['right']) }, [])
    expect(accepted).toEqual({
      ignored: false,
      comparison: {
        cursor: 1n,
        atUS: 100_000n,
        predicted: state({ x: 10_000, y: 0 }, ['right']),
        authoritative: state({ x: 10_000, y: 0 }, ['right']),
        rawError: { x: 0n, y: 0n },
      },
      prediction: expectedAccepted,
      replay: { fromUS: 100_000n, toUS: 100_000n, inputCursors: [] },
    })
    expect(authoritative).toEqual(confirmation(fixture.actors.own, {
      cursor: 1,
      at_us: 100_000,
      world_revision: 2,
      position: { x: 10_000, y: 0 },
      held: ['right'],
    }))
    expect(accepted.prediction.confirmed).not.toBe(authoritative)

    const duplicate = reconcileOwnHero(accepted.prediction, authoritative, 100_000n, adapter)
    expect(duplicate).toEqual({
      ignored: true,
      comparison: undefined,
      prediction: expectedAccepted,
      replay: { fromUS: 100_000n, toUS: 100_000n, inputCursors: [] },
    })
    expect(duplicate.prediction).not.toBe(accepted.prediction)
    expect(duplicate.prediction.pendingInputs).not.toBe(accepted.prediction.pendingInputs)
  })

  it.each([
    ['already-confirmed cursor', (prediction: OwnHeroPrediction) => input({ cursor: 0, at_us: 0, direction: 'right', pressed: true }), 'invalid_input', 'input.cursor'],
    ['past input time', (prediction: OwnHeroPrediction) => input({ cursor: 1, at_us: -1, direction: 'right', pressed: true }), 'invalid_input', 'input.atUS'],
    ['invalid W01 direction', (prediction: OwnHeroPrediction) => input({ cursor: 1, at_us: 0, direction: 'diagonal', pressed: true }), 'invalid_input', 'input.action'],
  ] as const)('W05-K03 rejects %s independently and preserves the rejection state', (_name, makeInput, code, field) => {
    const base = confirmation('hero-ours', { cursor: 0, at_us: 0, world_revision: 1, position: { x: 0, y: 0 }, held: [] })
    const prediction = createOwnHeroPrediction(base)
    const rejectedInput = makeInput(prediction)
    const calls: Array<{ fromUS: bigint; toUS: bigint; worldRevision: bigint }> = []
    const result = applyOwnHeroInput(prediction, rejectedInput, 0n, recordingAdapter(fixedAdapter(openGrid(), 100_000), calls))

    expect(result).toEqual({
      accepted: false,
      rejection: { code, field },
      prediction: predictionState('hero-ours', base, { atUS: 0n, state: state({ x: 0, y: 0 }, []) }, [], [{ code, field, cursor: rejectedInput.cursor }]),
    })
    expect(calls).toEqual([])
  })

  it('W05-K03 keeps another actor confirmation outside this own-hero prediction session', () => {
    const base = confirmation('hero-ours', { cursor: 0, at_us: 0, world_revision: 1, position: { x: 0, y: 0 }, held: [] })
    const prediction = createOwnHeroPrediction(base)
    const result = reconcileOwnHero(prediction, confirmation('hero-rival', { cursor: 0, at_us: 0, world_revision: 1, position: { x: 0, y: 0 }, held: [] }), 0n, fixedAdapter(openGrid(), 100_000))

    expect(result).toEqual({
      ignored: true,
      comparison: undefined,
      prediction: predictionState('hero-ours', base, { atUS: 0n, state: state({ x: 0, y: 0 }, []) }, [], [{ code: 'actor_mismatch', field: 'confirmation.actorID', cursor: 0n }]),
      replay: { fromUS: 0n, toUS: 0n, inputCursors: [] },
    })
  })

  it.each([
    ['unknown future confirmation cursor', { cursor: 2, at_us: 0, world_revision: 1, position: { x: 0, y: 0 }, held: [] }, 'confirmation.cursor'],
    ['confirmation time after the known current frame', { cursor: 1, at_us: 1, world_revision: 1, position: { x: 0, y: 0 }, held: ['right'] }, 'confirmation.atUS'],
  ] as const)('W05-K03 rejects %s without projecting or changing the prior prediction', (_name, rawConfirmation, field) => {
    const base = confirmation('hero-ours', { cursor: 0, at_us: 0, world_revision: 1, position: { x: 0, y: 0 }, held: [] })
    const first = input({ cursor: 1, at_us: 0, direction: 'right', pressed: true })
    const calls: Array<{ fromUS: bigint; toUS: bigint; worldRevision: bigint }> = []
    const adapter = recordingAdapter(fixedAdapter(openGrid(), 100_000), calls)
    const afterInput = applyOwnHeroInput(createOwnHeroPrediction(base), first, 0n, adapter)
    calls.length = 0
    const prior = freezeDeep(afterInput.prediction)
    const rejected = reconcileOwnHero(prior, confirmation('hero-ours', rawConfirmation), 0n, adapter)
    const expectedPrior = predictionState('hero-ours', base, { atUS: 0n, state: state({ x: 0, y: 0 }, ['right']) }, [first])

    expect(rejected).toEqual({
      ignored: true,
      comparison: undefined,
      prediction: predictionState('hero-ours', base, expectedPrior.current, [first], [{ code: 'invalid_confirmation', field, cursor: BigInt(rawConfirmation.cursor) }]),
      replay: { fromUS: 0n, toUS: 0n, inputCursors: [] },
    })
    expect(prior).toEqual(expectedPrior)
    expect(calls).toEqual([])
  })

  it('W05-K03 accepts the exact known pending cursor as a confirmation boundary', () => {
    const base = confirmation('hero-ours', { cursor: 0, at_us: 0, world_revision: 1, position: { x: 0, y: 0 }, held: [] })
    const first = input({ cursor: 1, at_us: 0, direction: 'right', pressed: true })
    const adapter = fixedAdapter(openGrid(), 100_000)
    const afterInput = applyOwnHeroInput(createOwnHeroPrediction(base), first, 0n, adapter)
    const accepted = reconcileOwnHero(afterInput.prediction, confirmation('hero-ours', { cursor: 1, at_us: 0, world_revision: 1, position: { x: 0, y: 0 }, held: ['right'] }), 0n, adapter)

    expect(accepted).toEqual({
      ignored: false,
      comparison: {
        cursor: 1n,
        atUS: 0n,
        predicted: state({ x: 0, y: 0 }, ['right']),
        authoritative: state({ x: 0, y: 0 }, ['right']),
        rawError: { x: 0n, y: 0n },
      },
      prediction: predictionState('hero-ours', confirmation('hero-ours', { cursor: 1, at_us: 0, world_revision: 1, position: { x: 0, y: 0 }, held: ['right'] }), { atUS: 0n, state: state({ x: 0, y: 0 }, ['right']) }, []),
      replay: { fromUS: 0n, toUS: 0n, inputCursors: [] },
    })
  })

  it.each([
    ['duplicate pending cursor', { cursor: 1, at_us: 0, direction: 'left', pressed: true }, 'input.cursor'],
    ['non-monotonic pending time', { cursor: 2, at_us: -1, direction: 'left', pressed: true }, 'input.atUS'],
  ] as const)('W05-K03 rejects %s without projecting or changing the pending history', (_name, rawInput, field) => {
    const base = confirmation('hero-ours', { cursor: 0, at_us: 0, world_revision: 1, position: { x: 0, y: 0 }, held: [] })
    const first = input({ cursor: 1, at_us: 0, direction: 'right', pressed: true })
    const calls: Array<{ fromUS: bigint; toUS: bigint; worldRevision: bigint }> = []
    const adapter = recordingAdapter(fixedAdapter(openGrid(), 100_000), calls)
    const afterFirst = applyOwnHeroInput(createOwnHeroPrediction(base), first, 0n, adapter)
    calls.length = 0
    const prior = freezeDeep(afterFirst.prediction)
    const rejectedInput = input(rawInput)
    const rejected = applyOwnHeroInput(prior, rejectedInput, 0n, adapter)
    const expectedPrior = predictionState('hero-ours', base, { atUS: 0n, state: state({ x: 0, y: 0 }, ['right']) }, [first])

    expect(rejected).toEqual({
      accepted: false,
      rejection: { code: 'invalid_input', field, cursor: rejectedInput.cursor },
      prediction: predictionState('hero-ours', base, expectedPrior.current, [first], [{ code: 'invalid_input', field, cursor: rejectedInput.cursor }]),
    })
    expect(prior).toEqual(expectedPrior)
    expect(calls).toEqual([])
  })
})

async function loadFixture(): Promise<RawFixture> {
  const raw = await readFile(resolve(dirname(fileURLToPath(import.meta.url)), '../../../../tests/fixtures/W05/v1/own-hero-reconciliation.json'), 'utf8')
  return JSON.parse(raw) as RawFixture
}

function point(value: RawPoint): Point {
  return { x: BigInt(value.x), y: BigInt(value.y) }
}

function bigPoint(value: RawPoint): Point {
  return point(value)
}

function state(position: RawPoint, held: readonly string[], escapeCells: readonly { col: bigint; row: bigint }[] = []): MovementState {
  return { position: point(position), carry: 0n, held: held as MovementState['held'], escapeCells: escapeCells.map((cell) => ({ ...cell })) }
}

function confirmation(actorID: string, value: RawState): AuthoritativeOwnHeroState {
  return { actorID, cursor: BigInt(value.cursor), atUS: BigInt(value.at_us), worldRevision: BigInt(value.world_revision), state: state(value.position, value.held) }
}

function input(value: RawInput): OwnHeroInput {
  return { cursor: BigInt(value.cursor), atUS: BigInt(value.at_us), action: { direction: value.direction as OwnHeroInput['action']['direction'], pressed: value.pressed } }
}

function predictionState(
  actorID: string,
  confirmed: AuthoritativeOwnHeroState,
  current: { atUS: bigint; state: MovementState },
  pendingInputs: readonly OwnHeroInput[],
  rejected: readonly { code: 'invalid_input' | 'invalid_confirmation' | 'actor_mismatch'; field: string; cursor?: bigint }[] = [],
): OwnHeroPrediction {
  return {
    actorID,
    confirmed: { ...confirmed, state: cloneState(confirmed.state) },
    current: { atUS: current.atUS, state: cloneState(current.state) },
    display: { position: { ...current.state.position } },
    pendingInputs: pendingInputs.map((entry) => ({ cursor: entry.cursor, atUS: entry.atUS, action: { ...entry.action } })),
    rejected: rejected.map((entry) => ({ ...entry })),
  }
}

function cloneState(value: MovementState): MovementState {
  return {
    position: { ...value.position },
    carry: value.carry,
    held: [...value.held],
    escapeCells: value.escapeCells.map((cell) => ({ ...cell })),
  }
}

function freezeDeep<T>(value: T): T {
  if (value !== null && typeof value === 'object') {
    for (const child of Object.values(value as Record<string, unknown>)) freezeDeep(child)
    Object.freeze(value)
  }
  return value
}

function grid(value: RawGrid): LocalGrid {
  return {
    origin: { col: BigInt(value.origin.col), row: BigInt(value.origin.row) },
    widthCells: BigInt(value.width_cells),
    heightCells: BigInt(value.height_cells),
    passable: value.passable,
  }
}

function openGrid(): RawGrid {
  return { origin: { col: 0, row: 0 }, width_cells: 4, height_cells: 1, passable: [true, true, true, true] }
}

function fixedAdapter(rawGrid: RawGrid, speed: number): OwnHeroPredictionAdapter {
  const localGrid = grid(rawGrid)
  return {
    advance: ({ state: current, fromUS, toUS }) => advance({ state: current, grid: localGrid, speedUnitsPerSecond: BigInt(speed), elapsedUS: toUS - fromUS, blockers: [], hazards: [] }),
    planCorrection: () => undefined,
  }
}

function revisionAdapter(fixture: RawFixture): OwnHeroPredictionAdapter {
  const history = fixture.historical_confirmation
  const localGrid = grid(fixture.open_grid)
  return {
    advance: ({ state: current, fromUS, toUS, worldRevision }) => advance({
      state: current,
      grid: localGrid,
      speedUnitsPerSecond: worldRevision === 1n
        ? BigInt(history.old_speed_units_per_second)
        : BigInt(history.new_speed_units_per_second),
      elapsedUS: toUS - fromUS,
      blockers: [],
      hazards: [],
    }),
    planCorrection: () => undefined,
  }
}

function freezingAdapter(adapter: OwnHeroPredictionAdapter, results: AdvanceResult[]): OwnHeroPredictionAdapter {
  return {
    advance(request) {
      const result = freezeDeep(adapter.advance(request))
      results.push(result)
      return result
    },
    planCorrection(request) {
      return adapter.planCorrection(request)
    },
  }
}

function oneNewAdapterResult(results: readonly AdvanceResult[], before: number): AdvanceResult {
  expect(results).toHaveLength(before + 1)
  return results[before]!
}

function expectDetachedCadenceCurrent(current: MovementState, adapterResult: AdvanceResult): void {
  expect(current).toEqual(adapterResult.state)
  expect(current).not.toBe(adapterResult.state)
  expect(current.position).not.toBe(adapterResult.state.position)
  expect(current.held).not.toBe(adapterResult.state.held)
  expect(current.escapeCells).toHaveLength(1)
  expect(adapterResult.state.escapeCells).toHaveLength(1)
  expect(current.escapeCells).toEqual(adapterResult.state.escapeCells)
  expect(current.escapeCells).not.toBe(adapterResult.state.escapeCells)
  expect(current.escapeCells[0]).not.toBe(adapterResult.state.escapeCells[0])
}

function recordingAdapter(
  adapter: OwnHeroPredictionAdapter,
  calls: Array<{ fromUS: bigint; toUS: bigint; worldRevision: bigint }>,
): OwnHeroPredictionAdapter {
  return {
    advance(request) {
      calls.push({ fromUS: request.fromUS, toUS: request.toUS, worldRevision: request.worldRevision })
      return adapter.advance(request)
    },
    planCorrection(request) {
      return adapter.planCorrection(request)
    },
  }
}

function changedWorldAdapter(fixture: RawFixture): OwnHeroPredictionAdapter {
  const change = fixture.world_change_replay
  const gridBeforeOpen: LocalGrid = {
    origin: { col: 0n, row: 0n },
    widthCells: 4n,
    heightCells: 1n,
    passable: [true, false, true, true],
  }
  const gridAfterOpen: LocalGrid = { ...gridBeforeOpen, passable: [true, true, true, true] }
  const openAt = BigInt(change.blocker_opens_at_us)
  const speedAt = BigInt(change.speed_changes_at_us)

  return {
    advance: ({ state: start, fromUS, toUS }) => {
      let current = start
      let now = fromUS
      const segments: Array<AdvanceResult['segments'][number]> = []
      const contacts: Array<AdvanceResult['contacts'][number]> = []
      while (now < toUS) {
        const next = [openAt, speedAt, toUS].filter((boundary) => boundary > now).reduce((earliest, boundary) => boundary < earliest ? boundary : earliest, toUS)
        const result = advance({
          state: current,
          grid: now < openAt ? gridBeforeOpen : gridAfterOpen,
          speedUnitsPerSecond: now < speedAt ? BigInt(change.speed_before_units_per_second) : BigInt(change.speed_after_units_per_second),
          elapsedUS: next - now,
          blockers: [],
          hazards: [],
        })
        current = result.state
        segments.push(...result.segments)
        contacts.push(...result.contacts)
        now = next
      }
      return { state: current, segments, contacts }
    },
    planCorrection: () => undefined,
  }
}
