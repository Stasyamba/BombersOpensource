import type {
  BrowserConnectionEvent,
  BrowserDeliveryObservation,
  BrowserEvidence,
  BrowserMessageObservation,
  DeliveryInstruction,
  ExperimentInput,
  LabIntervalMessage,
  LabJoin,
  LabScenarioStart,
  LabStart,
  ScenarioID,
  ServerMessage,
  WireIdentity,
  WireInterval,
} from './protocol'

export type ScheduledTransportOptions = {
  endpoint: string
  actorID: string
  identity: WireIdentity
  input: ExperimentInput
  onMessage(message: ServerMessage, handledAtMS: number): void
}

export type ScheduledTransport = {
  connect(): Promise<void>
  startExperimentSchedule(): Promise<number>
  requestConstantInterval(intervalID: string, inputAtMS: number, inputEventID: string): void
  finishExperimentSchedule(): Promise<void>
  evidence(): Pick<BrowserEvidence, 'connections' | 'deliveries' | 'messages'>
  bufferedAmount(): number
  currentEpoch(): string | undefined
}

/** Browser-owned native WebSocket boundary for constant-RTT and fault runs. */
export function createScheduledTransport(options: ScheduledTransportOptions): ScheduledTransport {
  const connections: BrowserConnectionEvent[] = []
  const deliveries: BrowserDeliveryObservation[] = []
  const messages: BrowserMessageObservation[] = []
  const scenarioInitWaiters = new Map<ScenarioID, Array<() => void>>()
  let socket: WebSocket | undefined
  let serverEpoch: string | undefined
  let currentScenario: 'constant-rtt' | 'faulted' | undefined
  let connectionSequence = 0
  let experimentStart: Promise<number> | undefined
  let constantStartedAtMS: number | undefined
  const constantRequests = new Map<string, Promise<void>>()
  let finish: Promise<void> | undefined

  async function connect(): Promise<void> {
    if (socket?.readyState === WebSocket.OPEN) return
    const clientConnectionID = `${options.actorID}-socket-${++connectionSequence}`
    const next = new WebSocket(options.endpoint)
    socket = next
    serverEpoch = undefined
    currentScenario = undefined

    let resolveInit!: () => void
    let rejectInit!: (error: Error) => void
    const initialized = new Promise<void>((resolve, reject) => {
      resolveInit = resolve
      rejectInit = reject
    })

    next.onmessage = ({ data }) => {
      const receivedAtMS = performance.now()
      const message = JSON.parse(String(data)) as ServerMessage
      const observation = messageObservation(message, receivedAtMS)
      messages.push(observation)
      const inboundDelayMS = constantRTTMessage(message) ? Number(options.input.constant_rtt.one_way_delay_ms) : 0
      const deliver = () => {
        observation.handled_at_ms = performance.now()
        if (message.type === 'lab.init') {
          serverEpoch = message.connection_epoch
          currentScenario = message.scenario_id
          const opened = [...connections].reverse().find((item) => item.kind === 'open' && item.client_connection_id === clientConnectionID)
          if (opened) opened.server_epoch = serverEpoch
          resolveInit()
          scenarioInitWaiters.get(message.scenario_id)?.shift()?.()
        }
        options.onMessage(message, observation.handled_at_ms)
      }
      if (inboundDelayMS > 0) setTimeout(deliver, inboundDelayMS)
      else deliver()
    }
    next.onerror = () => rejectInit(new Error(`WebSocket failed before lab.init for ${clientConnectionID}`))

    await new Promise<void>((resolve, reject) => {
      next.addEventListener('open', () => {
        connections.push({ kind: 'open', client_connection_id: clientConnectionID, at_ms: performance.now() })
        const join: LabJoin = { type: 'lab.join', actor_id: options.actorID, client_connection_id: clientConnectionID, ...options.identity }
        next.send(JSON.stringify(join))
        resolve()
      }, { once: true })
      next.addEventListener('error', () => reject(new Error(`WebSocket open failed for ${clientConnectionID}`)), { once: true })
    })
    await initialized
  }

  async function closeCurrent(): Promise<void> {
    const current = socket
    if (!current || current.readyState === WebSocket.CLOSED) return
    const clientConnectionID = `${options.actorID}-socket-${connectionSequence}`
    await new Promise<void>((resolve) => {
      current.addEventListener('close', () => {
        connections.push({ kind: 'close', client_connection_id: clientConnectionID, server_epoch: serverEpoch, at_ms: performance.now() })
        resolve()
      }, { once: true })
      current.close(1000, 'l01 scheduled reconnect')
    })
  }

  async function startExperimentSchedule(): Promise<number> {
    if (experimentStart) return experimentStart
    experimentStart = prepareConstantScenario()
    return experimentStart
  }

  async function prepareConstantScenario(): Promise<number> {
    if (!socket || socket.readyState !== WebSocket.OPEN) throw new Error('L01 transport is not connected')
    const start: LabStart = { type: 'lab.run.start', actor_id: options.actorID, ...options.identity }
    socket.send(JSON.stringify(start))
    await startScenario('constant-rtt', options.input.constant_rtt.profile_id)
    // The driver must receive the schedule and arm the first native key before time zero.
    constantStartedAtMS = performance.now() + 100
    return constantStartedAtMS
  }

  function requestConstantInterval(intervalID: string, inputAtMS: number, inputEventID: string): void {
    if (constantStartedAtMS === undefined) throw new Error('constant RTT scenario is not prepared')
    const instruction = options.input.constant_rtt.delivery.find(({ interval_id: candidate }) => candidate === intervalID)
    const interval = options.input.baseline.intervals.find(({ id }) => id === intervalID)
    if (!instruction || !interval) throw new Error(`constant RTT interval ${intervalID} is not configured`)
    if (constantRequests.has(instruction.id)) throw new Error(`constant RTT interval ${intervalID} was requested twice`)
    const request = waitUntil(inputAtMS + Number(options.input.constant_rtt.one_way_delay_ms))
      .then(() => applyInstruction(
        'constant-rtt', instruction, [{ ...interval, input_epoch: options.input.constant_rtt.input_epoch }],
        constantStartedAtMS!, inputAtMS, inputEventID,
      ))
    constantRequests.set(instruction.id, request)
  }

  async function finishExperimentSchedule(): Promise<void> {
    if (finish) return finish
    finish = runRemainingSchedule()
    return finish
  }

  async function runRemainingSchedule(): Promise<void> {
    if (constantRequests.size !== options.input.constant_rtt.delivery.length) {
      throw new Error(`constant RTT has ${constantRequests.size} native requests, expected ${options.input.constant_rtt.delivery.length}`)
    }
    await Promise.all(constantRequests.values())
    const latestSend = Math.max(...deliveries.filter(({ scenario_id: scenario }) => scenario === 'constant-rtt').map(({ sent_at_ms: sentAtMS }) => sentAtMS ?? 0))
    await waitUntil(latestSend + Number(options.input.constant_rtt.settle_after_ms))

    await startScenario('faulted')
    const faultStartedAtMS = performance.now()
    await runDeliverySchedule('faulted', options.input.faulted.delivery, options.input.faulted.intervals, faultStartedAtMS)
    const faultLastRelease = Math.max(...options.input.faulted.delivery.map(({ release_after_ms: value }) => Number(value)))
    await waitUntil(faultStartedAtMS + faultLastRelease + Number(options.input.faulted.settle_after_ms))
  }

  async function startScenario(scenarioID: 'constant-rtt' | 'faulted', profileID?: string): Promise<void> {
    if (!socket || socket.readyState !== WebSocket.OPEN) throw new Error(`cannot start ${scenarioID} without a live socket`)
    const ready = currentScenario === scenarioID ? Promise.resolve() : new Promise<void>((resolve) => {
        const waiters = scenarioInitWaiters.get(scenarioID) ?? []
        waiters.push(resolve)
        scenarioInitWaiters.set(scenarioID, waiters)
      })
    const message: LabScenarioStart = {
      type: 'lab.scenario.start', actor_id: options.actorID, scenario_id: scenarioID,
      ...(profileID ? { profile_id: profileID } : {}),
      ...options.identity,
    }
    socket.send(JSON.stringify(message))
    await ready
  }

  async function runDeliverySchedule(
    scenarioID: 'constant-rtt' | 'faulted',
    instructions: readonly DeliveryInstruction[],
    intervals: readonly WireInterval[],
    startedAtMS: number,
  ): Promise<void> {
    for (const group of groupByRelease(instructions)) {
      await waitUntil(startedAtMS + group.releaseAfterMS)
      for (const instruction of group.instructions) {
        await applyInstruction(scenarioID, instruction, intervals, startedAtMS, startedAtMS)
      }
    }
  }

  async function applyInstruction(
    scenarioID: 'constant-rtt' | 'faulted',
    instruction: DeliveryInstruction,
    intervals: readonly WireInterval[],
    startedAtMS: number,
    requestedAtMS: number,
    inputEventID?: string,
  ): Promise<void> {
    const common: BrowserDeliveryObservation = {
      scenario_id: scenarioID,
      delivery_id: instruction.id,
      kind: instruction.kind,
      interval_id: instruction.interval_id,
      input_epoch: instruction.input_epoch,
      input_event_id: inputEventID,
      scheduled_after_ms: Number(instruction.release_after_ms),
      queued_at_ms: startedAtMS,
      requested_at_ms: requestedAtMS,
      dropped: false,
    }
    if (instruction.kind === 'drop') {
      deliveries.push({ ...common, dropped: true })
      return
    }
    if (instruction.kind === 'disconnect') {
      deliveries.push({ ...common, sent_at_ms: performance.now(), socket_epoch: serverEpoch })
      await closeCurrent()
      return
    }
    if (instruction.kind === 'reconnect') {
      await connect()
      deliveries.push({ ...common, sent_at_ms: performance.now(), socket_epoch: serverEpoch })
      return
    }

    const interval = intervals.find(({ id }) => id === instruction.interval_id)
    if (!interval) throw new Error(`L01 delivery ${instruction.id} references unknown interval ${instruction.interval_id}`)
    if (!socket || socket.readyState !== WebSocket.OPEN || !serverEpoch) throw new Error(`L01 delivery ${instruction.id} has no live initialized socket`)
    const frame: LabIntervalMessage = {
      type: 'lab.input.interval', actor_id: options.actorID, scenario_id: scenarioID,
      delivery_id: instruction.id, input_epoch: instruction.input_epoch, interval,
      client_timestamp_us: options.input.movement.malicious_client_timestamp_us,
      ...options.identity,
    }
    const sentAtMS = performance.now()
    socket.send(JSON.stringify(frame))
    deliveries.push({ ...common, sent_at_ms: sentAtMS, socket_epoch: serverEpoch })
  }

  return {
    connect,
    startExperimentSchedule,
    requestConstantInterval,
    finishExperimentSchedule,
    evidence: () => ({
      connections: connections.map((item) => ({ ...item })),
      deliveries: deliveries.map((item) => ({ ...item })),
      messages: messages.map((item) => ({
        ...item,
        acknowledgement: item.acknowledgement ? structuredClone(item.acknowledgement) : undefined,
        snapshot: item.snapshot ? structuredClone(item.snapshot) : undefined,
      })),
    }),
    bufferedAmount: () => socket?.bufferedAmount ?? 0,
    currentEpoch: () => serverEpoch,
  }
}

function messageObservation(message: ServerMessage, receivedAtMS: number): BrowserMessageObservation {
  const common = { type: message.type, received_at_ms: receivedAtMS, handled_at_ms: receivedAtMS }
  if (message.type === 'lab.delivery.observed') {
    return {
      ...common,
      run_id: message.run_id,
      variant_id: message.variant_id,
      trace: structuredClone(message.trace),
      actor_id: message.actor_id,
      scenario_id: message.scenario_id,
      connection_epoch: message.connection_epoch,
      delivery_id: message.delivery_id,
      input_epoch: message.input_epoch,
      cursor: message.cursor,
      server_received_at_us: message.received_at_us,
    }
  }
  if (message.type === 'lab.ack') {
    return {
      ...common,
      run_id: message.run_id,
      variant_id: message.variant_id,
      trace: structuredClone(message.trace),
      actor_id: message.actor_id,
      scenario_id: message.acknowledgement.scenario_id,
      connection_epoch: message.connection_epoch,
      delivery_id: message.acknowledgement.delivery_id,
      interval_id: message.acknowledgement.interval_id,
      input_epoch: message.acknowledgement.input_epoch,
      acknowledgement: structuredClone(message.acknowledgement),
    }
  }
  if (message.type === 'lab.init' || message.type === 'lab.snapshot') {
    return {
      ...common,
      run_id: message.run_id,
      variant_id: message.variant_id,
      trace: structuredClone(message.trace),
      actor_id: message.actor_id,
      scenario_id: message.scenario_id,
      connection_epoch: message.connection_epoch,
      logical_reference: message.type === 'lab.snapshot' && message.logical_reference ? structuredClone(message.logical_reference) : undefined,
      snapshot: message.type === 'lab.snapshot'
        ? { own: structuredClone(message.own), opponent: structuredClone(message.opponent) }
        : undefined,
    }
  }
  return common
}

function constantRTTMessage(message: ServerMessage): boolean {
  return (message.type === 'lab.ack' && message.acknowledgement.scenario_id === 'constant-rtt')
    || (message.type === 'lab.snapshot' && message.scenario_id === 'constant-rtt')
}

function groupByRelease(delivery: readonly DeliveryInstruction[]): Array<{ releaseAfterMS: number; instructions: DeliveryInstruction[] }> {
  const groups: Array<{ releaseAfterMS: number; instructions: DeliveryInstruction[] }> = []
  for (const instruction of delivery) {
    const releaseAfterMS = Number(instruction.release_after_ms)
    const previous = groups.at(-1)
    if (previous?.releaseAfterMS === releaseAfterMS) previous.instructions.push(instruction)
    else groups.push({ releaseAfterMS, instructions: [instruction] })
  }
  return groups
}

async function waitUntil(targetMS: number): Promise<void> {
  const remaining = targetMS - performance.now()
  if (remaining > 0) await new Promise<void>((resolve) => setTimeout(resolve, remaining))
}
