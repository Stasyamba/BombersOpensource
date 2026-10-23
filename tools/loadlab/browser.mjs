import { chromium, expect } from '../../web/node_modules/@playwright/test/index.mjs';
import { mkdir, writeFile, access } from 'node:fs/promises';
import { dirname } from 'node:path';
import { installBrowserProbe } from './browser-probe.mjs';
import { saveBrowserObservation } from './browser-artifacts.mjs';

const args = new Map();
for (let i = 2; i < process.argv.length; i += 2) {
  if (!process.argv[i].startsWith('--') || process.argv[i + 1] === undefined) throw new Error('Expected --flag value pairs');
  args.set(process.argv[i].slice(2), process.argv[i + 1]);
}
const base = new URL(args.get('base-url') ?? 'http://127.0.0.1:4318');
if (!['127.0.0.1', 'localhost'].includes(base.hostname) || !base.port || base.port === '4303' || base.protocol !== 'http:' || base.username || base.password || base.pathname !== '/' || base.search || base.hash) throw new Error('Load browser requires an isolated loopback HTTP port other than4303');
const players = Number(args.get('players') ?? 2);
const matchSize = Number(args.get('match-size') ?? 2);
const durationMS = Number(args.get('duration-ms') ?? 30000);
const captureTrace = args.get('capture-trace') === 'true';
const prefix = args.get('prefix') ?? `Chrome${Date.now().toString(36)}`;
const output = args.get('output');
if (!output || !Number.isInteger(players) || players < 2 || players > 4 || ![2, 4].includes(matchSize) || players % matchSize || !Number.isFinite(durationMS) || durationMS < 1000 || durationMS > 120000 || !/^[A-Za-z][A-Za-z0-9]{1,17}$/.test(prefix)) throw new Error('Invalid players/match-size/duration-ms/prefix/output; only2–4 browser profiles are permitted');
await mkdir(dirname(output), { recursive: true });
const delay = ms => new Promise(resolve => setTimeout(resolve, ms));
const exists = async path => { try { await access(path); return true; } catch { return false; } };
async function api(page, path, body) {
  return page.evaluate(async ({ path, body }) => {
    const context = sessionStorage.getItem('bombers-playable-tab-context');
    if (!context) throw new Error('Missing playable browser context');
    const response = await fetch(`/c/${context}${path}`, { credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, ...(body === undefined ? {} : { method: 'POST', body: JSON.stringify(body) }) });
    const data = await response.json();
    if (!response.ok) throw new Error(`${path}: HTTP${response.status}: ${data.error}`);
    return data;
  }, { path, body });
}
const percentile = (values, q) => values.length ? values[Math.min(values.length - 1, Math.ceil(values.length * q) - 1)] : null;
function distribution(values) {
  values.sort((a, b) => a - b);
  return { count: values.length, min: values[0] ?? null, p50: percentile(values, .5), p95: percentile(values, .95), p99: percentile(values, .99), max: values.at(-1) ?? null };
}
const browser = await chromium.launch({ channel: 'chrome', headless: true,
  args: ['--disable-background-timer-throttling', '--disable-renderer-backgrounding', '--disable-backgrounding-occluded-windows',
    ...(process.platform === 'darwin' ? ['--disable-updater-scheduler'] : [])] });
const cohort = [];
const errors = [];
const setupAt = Date.now();
let measuring = false;
let stopInputs = false;
let inputTasks = [];
let inputOutcomes;
let observationComplete = false;
try {
  for (let first = 0; first < players; first += matchSize) {
    const group = [];
    for (let index = first; index < first + matchSize; index++) {
      const context = await browser.newContext({ viewport: { width: 1280, height: 780 } });
      const page = await context.newPage();
      page.setDefaultTimeout(15000);
      const nickname = `${prefix}${index}`;
      await page.addInitScript(installBrowserProbe, { nickname, captureTrace });
      page.on('pageerror', error => errors.push({ nickname, message: error.message, phase: measuring ? 'observation' : 'setup' }));
      await page.goto(base.href);
      await page.locator('#nick').fill(nickname);
      await page.getByRole('button', { name: 'Войти', exact: true }).click();
      await expect(page.getByRole('button', { name: 'Создать комнату', exact: true })).toBeVisible();
      const item = { context, page, nickname, index };
      cohort.push(item); group.push(item);
    }
    const created = await api(group[0].page, '/api/rooms/create', { title: `${prefix}room${first}`, location_code: 'fields', capacity: matchSize });
    const roomID = created.room?.id ?? created.id;
    if (!roomID) throw new Error('No created room ID');
    for (const item of group.slice(1)) await api(item.page, '/api/rooms/join', { room_id: roomID });
    for (const item of group) {
      await expect(item.page.getByRole('button', { name: 'Готов', exact: true })).toBeVisible({ timeout: 15000 });
      await item.page.getByRole('button', { name: 'Готов', exact: true }).click();
    }
  }
  for (const item of cohort) {
    await expect(item.page.locator('.game')).toHaveAttribute('data-connection', 'connected', { timeout: 30000 });
    await expect(item.page.locator('.hero')).toHaveCount(matchSize);
    await item.page.evaluate(() => document.activeElement?.blur());
    item.directions = await item.page.evaluate(nickname => {
      const frame = window.__bombersLoad.latest;
      const own = frame.players.find(player => player.name === nickname);
      const preferences = own.x > 8 ? [['ArrowLeft', -1, 0, 'ArrowRight'], ['ArrowUp', 0, -1, 'ArrowDown'], ['ArrowDown', 0, 1, 'ArrowUp']] : [['ArrowRight', 1, 0, 'ArrowLeft'], ['ArrowDown', 0, 1, 'ArrowUp'], ['ArrowUp', 0, -1, 'ArrowDown']];
      const selected = preferences.find(([, dx, dy]) => frame.tiles.some(tile => tile.x === Math.round(own.x) + dx && tile.y === Math.round(own.y) + dy && ['floor', 'visible_bonus'].includes(tile.kind)));
      if (!selected) throw new Error('No safe adjacent starting cell');
      return [selected[0], selected[3]];
    }, item.nickname);
  }
  const readiness = { players, matches: players / matchSize, match_size: matchSize, setup_ms: Date.now() - setupAt, ready_at: new Date().toISOString() };
  if (args.has('ready-file')) await writeFile(args.get('ready-file'), JSON.stringify(readiness) + '\n');
  console.log(JSON.stringify({ event: 'browser_ready', ...readiness }));
  if (args.has('start-file')) {
    const until = Date.now() + Number(args.get('barrier-wait-ms') ?? 120000);
    while (!await exists(args.get('start-file'))) {
      if (Date.now() > until) throw new Error('Browser start barrier timed out');
      await delay(100);
    }
  }
  const start = Date.now();
  const starts = await Promise.all(cohort.map(item => item.page.evaluate(() => window.__bombersLoad.start())));
  measuring = true;
  inputTasks = cohort.map(async item => {
    let bombSent = false;
    while (!stopInputs && Date.now() - start < durationMS - 1000) {
      if (!bombSent && item.index % matchSize === 0 && Date.now() - start > 5000) {
        await item.page.keyboard.press('Space'); bombSent = true;
      }
      for (const direction of item.directions) {
        if (stopInputs || Date.now() - start >= durationMS - 1000) break;
        await item.page.keyboard.down(direction);
        await delay(220);
        await item.page.keyboard.up(direction);
        await delay(180);
      }
      await delay(320);
    }
  });
  inputOutcomes = Promise.allSettled(inputTasks);
  await delay(durationMS);
  stopInputs = true;
  const outcomes = await inputOutcomes;
  const failure = outcomes.find(outcome => outcome.status === 'rejected');
  if (failure) throw failure.reason;
  const pages = await Promise.all(cohort.map(async item => ({ nickname: item.nickname, ...await item.page.evaluate(() => window.__bombersLoad.stop()) })));
  measuring = false;
  const metrics = {};
  for (const key of ['raf_ms', 'snapshot_gap_ms', 'input_ack_ms', 'input_dom_ms', 'http_headers_ms', 'long_task_ms']) metrics[key] = distribution(pages.flatMap(page => page[key]));
  const quality = {
    all_connected_alive: pages.every(page => page.connection === 'connected' && page.own_alive && page.phase === 'playing' &&
      page.online_at_start && page.online && page.offline_events === 0),
    all_received_snapshots: pages.every(page => page.snapshots > 0),
    all_moved: pages.every(page => page.authoritative_position_changes > 0 && page.dom_changes > 0 && page.dom_resolved_inputs > 0),
    all_visible: pages.every(page => page.hidden_raf === 0 && page.visible_raf > 0),
    samples_complete: pages.every(page => Object.keys(page.dropped_samples).length === 0 && page.pending_overflows === 0 &&
      (!captureTrace || (page.motion_trace?.events.length > 0 && page.motion_trace.dropped_events === 0 && page.observation_started))),
    unexpected_ws_closes: pages.reduce((sum, page) => sum + page.unexpected_closes.length, 0),
    http_errors: pages.reduce((sum, page) => sum + page.http_errors + Object.entries(page.http_statuses).reduce((n, [status, count]) => n + (Number(status) >= 400 ? count : 0), 0), 0),
  };
  const report = { schema_version: 1, runtime_source: args.get('source') ?? null, browser_version: browser.version(), browser_engine: 'native Chrome headless',
    url: base.href, players, matches: players / matchSize, match_size: matchSize, requested_duration_ms: durationMS, motion_trace_enabled: captureTrace,
    start_at: new Date(start).toISOString(), end_at: new Date().toISOString(), starts, readiness,
    metrics, quality, errors, pages,
    limitations: ['Same Mac hosts browser, generator and Docker.', 'rAF intervals measure callback opportunities, not compositor-presented FPS.', 'Input DOM latency ends when the hero inline position changes in a requested direction.', 'HTTP timing ends at response headers; Go load reports complete-body latency separately.', 'Instrumentation parses snapshots and samples DOM; its overhead is included.', 'Motion traces sample applied DOM positions on the probe rAF callback, not the internal renderer handoff or physical presentation.', 'Motion trace server and DOM positions have different time references; their direct difference is not prediction error.', 'Physical phone is not measured.'] };
  observationComplete = true;
  await saveBrowserObservation(output, report, args.has('screenshot')
    ? () => cohort[0].page.screenshot({ path: args.get('screenshot'), timeout: 10000 })
    : undefined);
  console.log(JSON.stringify({ event: 'browser_finished', output, metrics, quality, page_errors: errors.length }));
  if (!quality.all_connected_alive || !quality.all_received_snapshots || !quality.all_moved || !quality.all_visible || !quality.samples_complete || quality.unexpected_ws_closes || quality.http_errors || errors.length) process.exitCode = 1;
} catch (error) {
  if (observationComplete) throw error;
  stopInputs = true;
  await Promise.allSettled(inputTasks);
  const partial = await Promise.allSettled(cohort.map(async item => ({ nickname: item.nickname, ...await item.page.evaluate(() => window.__bombersLoad.stop()) })));
  const pages = partial.map((item, index) => item.status === 'fulfilled' ? item.value : { nickname: cohort[index].nickname, capture_error: String(item.reason) });
  await writeFile(output, JSON.stringify({ schema_version: 1, runtime_source: args.get('source') ?? null, setup_or_execution_error: error.message, requested_players: players, created_players: cohort.length, motion_trace_enabled: captureTrace, errors, pages }, null, 2) + '\n');
  throw error;
} finally {
  await Promise.allSettled(cohort.map(item => item.context.close()));
  await browser.close();
}
