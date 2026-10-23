// Runs before the application. Extra parsing/sampling is part of measured load.
export function installBrowserProbe(options) {
  const nickname = typeof options === 'string' ? options : options.nickname;
  const captureTrace = typeof options === 'object' && options.captureTrace === true;
  const limit = 25000;
  const encoder = new TextEncoder();
  let active = false;
  let startedAt = 0;
  let lastRAF = 0;
  let lastSnapshot = 0;
  let previousOwn;
  let pendingPress;
  let lastDOM;
  const pending = new Map();
  const traceEvents = [];
  let traceDropped = 0;
  let traceOpen = captureTrace;
  const trace = (kind, fields, at = performance.now()) => {
    if (!traceOpen) return;
    if (traceEvents.length < limit) traceEvents.push({ kind, at_ms: at, ...fields });
    else traceDropped++;
  };
  const fresh = () => ({
    raf_ms: [], snapshot_gap_ms: [], input_ack_ms: [], input_dom_ms: [],
    http_headers_ms: [], long_task_ms: [], dropped_samples: {},
    snapshots: 0, snapshot_bytes: 0, movement_sent: 0, movement_confirmed: 0,
    pressed_inputs: 0, dom_resolved_inputs: 0, dom_changes: 0,
    authoritative_position_changes: 0, frames_with_bombs: 0,
    http_statuses: {}, http_errors: 0, unexpected_closes: [],
    visible_raf: 0, hidden_raf: 0, pending_overflows: 0,
    online_at_start: navigator.onLine, offline_events: 0,
    first_world: null, last_world: null,
  });
  let data = fresh();
  const probe = window.__bombersLoad = {
    latest: null,
    start() {
      data = fresh(); pending.clear(); pendingPress = undefined;
      previousOwn = undefined; lastDOM = undefined;
      lastRAF = 0; lastSnapshot = 0; startedAt = performance.now(); active = true;
      trace('phase', { phase: 'observation_start' }, startedAt);
      return { wall_start: new Date().toISOString(), visibility: document.visibilityState, online: navigator.onLine };
    },
    stop() {
      active = false;
      const stoppedAt = performance.now();
      trace('phase', { phase: startedAt ? 'observation_end' : 'setup_abort' }, stoppedAt);
      traceOpen = false;
      const own = probe.latest?.players.find(player => player.name === nickname);
      return { ...data, observation_started: startedAt > 0, observed_ms: startedAt ? stoppedAt - startedAt : 0,
        ...(captureTrace ? { motion_trace: { schema_version: 1, clock: 'page-local performance.now milliseconds',
          position_unit: 'cells', observation_start_ms: startedAt || null, observation_end_ms: startedAt ? stoppedAt : null,
          max_events: limit, dropped_events: traceDropped, events: traceEvents } } : {}),
        pending_inputs: pending.size, long_tasks_supported: PerformanceObserver.supportedEntryTypes.includes('longtask'),
        phase: probe.latest?.phase, match_id: probe.latest?.match_id,
        own_alive: own?.alive, health: own?.health, visibility: document.visibilityState,
        online: navigator.onLine, connection: document.querySelector('.game')?.dataset.connection };
    },
  };
  const add = (key, value) => {
    if (data[key].length < limit) data[key].push(value);
    else data.dropped_samples[key] = (data.dropped_samples[key] ?? 0) + 1;
  };
  const ownElement = () => [...document.querySelectorAll('.hero')].find(element => element.querySelector('b')?.textContent === nickname);
  const domPosition = () => {
    const element = ownElement();
    return element ? { x: parseFloat(element.style.left), y: parseFloat(element.style.top) } : null;
  };
  const renderedPlayers = () => [...document.querySelectorAll('.hero')].map(element => ({
    name: element.querySelector('b')?.textContent,
    x: parseFloat(element.style.left) * 17 / 100 - .5,
    y: parseFloat(element.style.top) * 11 / 100 - .5,
    alive: !element.classList.contains('hero-dead'),
  })).filter(player => player.name && Number.isFinite(player.x) && Number.isFinite(player.y));
  const vector = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] };
  window.addEventListener('offline', () => { if (active) data.offline_events++; trace('network_state', { online: false }); });
  window.addEventListener('online', () => trace('network_state', { online: true }));
  window.addEventListener('keydown', event => {
    if (vector[event.code] && !event.repeat) trace('key', { code: event.code, pressed: true, event_ms: event.timeStamp });
    if (!active || !vector[event.code] || event.repeat) return;
    const position = domPosition();
    if (!position) return;
    data.pressed_inputs++;
    pendingPress = { at: performance.now(), position, vector: vector[event.code] };
  }, true);
  window.addEventListener('keyup', event => {
    if (vector[event.code]) trace('key', { code: event.code, pressed: false, event_ms: event.timeStamp });
    if (vector[event.code]) pendingPress = undefined;
  }, true);
  const nativeFetch = window.fetch;
  window.fetch = async (...args) => {
    const measured = active;
    const start = performance.now();
    try {
      const response = await nativeFetch(...args);
      if (measured && active) {
        add('http_headers_ms', performance.now() - start);
        data.http_statuses[response.status] = (data.http_statuses[response.status] ?? 0) + 1;
      }
      return response;
    } catch (error) {
      if (measured && active && error?.name !== 'AbortError') data.http_errors++;
      throw error;
    }
  };
  const NativeSocket = window.WebSocket;
  window.WebSocket = class MeasuredSocket extends NativeSocket {
    constructor(...args) {
      super(...args);
      this.addEventListener('close', event => {
        if (active) data.unexpected_closes.push({ code: event.code, at_ms: performance.now() - startedAt });
      });
      this.addEventListener('message', event => {
        let frame;
        try { frame = JSON.parse(event.data); } catch { return; }
        if (frame.type !== 'snapshot') return;
        probe.latest = frame;
        trace('snapshot', { frame });
        if (!active) return;
        const now = performance.now();
        data.snapshots++; data.snapshot_bytes += encoder.encode(event.data).length;
        if (lastSnapshot) add('snapshot_gap_ms', now - lastSnapshot);
        lastSnapshot = now;
        const world = { match_id: frame.match_id, sequence: frame.sequence, at_us: frame.at_us, received_ms: now - startedAt };
        data.first_world ??= world; data.last_world = world;
        if (frame.bombs.length) data.frames_with_bombs++;
        const own = frame.players.find(player => player.name === nickname);
        if (!own) return;
        if (previousOwn && (previousOwn.x !== own.x || previousOwn.y !== own.y)) data.authoritative_position_changes++;
        previousOwn = { x: own.x, y: own.y };
        for (const [cursor, sentAt] of pending) {
          if (cursor > own.cursor) continue;
          add('input_ack_ms', now - sentAt); data.movement_confirmed++; pending.delete(cursor);
        }
      });
    }
    send(value) {
      const result = super.send(value);
      if ((!active && !traceOpen) || typeof value !== 'string') return result;
      let message;
      try { message = JSON.parse(value); } catch { return result; }
      if (['move', 'bomb', 'select_item', 'use_item', 'heartbeat'].includes(message.type)) {
        trace('input', { type: message.type, direction: message.direction, pressed: message.pressed,
          cursor: message.cursor, item: message.item });
      }
      if (!active) return result;
      if (message.type === 'move' && Number.isSafeInteger(message.cursor)) {
        data.movement_sent++;
        if (pending.size < 512) pending.set(message.cursor, performance.now());
        else data.pending_overflows++;
      }
      return result;
    }
  };
  if (PerformanceObserver.supportedEntryTypes.includes('longtask')) {
    new PerformanceObserver(list => {
      if (!active) return;
      for (const entry of list.getEntries()) if (entry.startTime >= startedAt) add('long_task_ms', entry.duration);
    }).observe({ type: 'longtask', buffered: false });
  }
  function sample(now) {
    if (traceOpen && probe.latest) {
      trace('render', { raf_ms: now, match_id: probe.latest.match_id, snapshot_sequence: probe.latest.sequence,
        server_at_us: probe.latest.at_us, visibility: document.visibilityState, players: renderedPlayers() });
    }
    if (active) {
      if (document.visibilityState === 'visible') data.visible_raf++; else data.hidden_raf++;
      if (lastRAF) add('raf_ms', now - lastRAF);
      lastRAF = now;
      const position = domPosition();
      if (position) {
        if (lastDOM && (lastDOM.x !== position.x || lastDOM.y !== position.y)) data.dom_changes++;
        lastDOM = position;
        if (pendingPress) {
          const dx = position.x - pendingPress.position.x;
          const dy = position.y - pendingPress.position.y;
          if (dx * pendingPress.vector[0] + dy * pendingPress.vector[1] > 0.0001) {
            add('input_dom_ms', now - pendingPress.at); data.dom_resolved_inputs++;
            pendingPress = undefined;
          }
        }
      }
    }
    requestAnimationFrame(sample);
  }
  requestAnimationFrame(sample);
}
