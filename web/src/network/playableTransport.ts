import type { ItemUses } from '../PlayableContent'
import type { WirePath } from '../game/runtime/playableMotion'
import type { PickupTotals, SpiralState } from '../ui/original/battleHud'

export type Player = { bot_type?: string; color_code?: string; ordinary_power_cells?: number; level?: number; path?: WirePath[]; path_complete?: boolean; applied_cursor?: number; applied_at_us?: number; invulnerable_until_us: number; character: string; camouflage: boolean; name: string; x: number; y: number; health: number; max_health: number; charges: number; capacity: number; alive: boolean; color: string; cursor: number; held: string[]; speed: number; carry: number }
export type Bomb = { kind: string; x: number; y: number; owner: string }
export type Fire = { x: number; y: number; sprite: 'cross' | 'horizontal' | 'vertical' | 'left' | 'right' | 'up' | 'down' }
export type Tile = { x: number; y: number; kind: 'floor' | 'crate' | 'hard_wall' | 'deadly_wall' | 'visible_bonus'; bonus?: string }
export type Snapshot = { protocol_version?: number; spiral?: SpiralState; pickup_totals?: PickupTotals; server_epoch_id?: string; produced_at_ms?: number; arena_code: string; equipment: { mine_triggers?: number; selected: string; items: (ItemUses & { total: number })[] | null; action: { cursor: number; error?: string } }; mines: { x: number; y: number; opacity: number }[]; smoke: { id: string; x: number; y: number; starts_at_us: number; expires_at_us: number }[]; type: string; phase: string; match_id: string; at_us: number; sequence: number; players: Player[]; bombs: Bomb[]; fires: Fire[]; tiles: Tile[]; winner?: string }

export const WIRE_VERSION = 1
export const MAX_SNAPSHOT_BYTES = 256 * 1024
export const MAX_BUFFERED_BYTES = 64 * 1024
export const MAX_COMMAND_BYTES = 4096
export class WireError extends Error {
  constructor(readonly kind: 'invalid' | 'version') { super(kind === 'version' ? 'Версия игры изменилась. Обнови страницу.' : 'Не удалось прочитать состояние матча.') }
}
type RecordValue = Record<string, unknown>
const record = (value: unknown): value is RecordValue => !!value && typeof value === 'object' && !Array.isArray(value)
const text = (value: unknown, maximum = 128): value is string => typeof value === 'string' && value.length <= maximum
const finite = (value: unknown): value is number => typeof value === 'number' && Number.isFinite(value)
const uint = (value: unknown): value is number => Number.isSafeInteger(value) && (value as number) >= 0
const bool = (value: unknown): value is boolean => typeof value === 'boolean'
const direction = (value: unknown) => ['up','down','left','right'].includes(value as string)
const list = (value: unknown, maximum: number, valid: (item: unknown) => boolean): value is unknown[] => Array.isArray(value) && value.length <= maximum && value.every(valid)
const optional = (value: unknown, valid: (value: unknown) => boolean) => value === undefined || valid(value)
// Both playable arenas are 17 x 11 cells. The half-cell margin admits their
// edge coordinates and keeps subsequent cell-to-world-unit scaling safe.
const position = (value: unknown): value is RecordValue => record(value)
  && finite(value.x) && value.x >= -.5 && value.x <= 16.5
  && finite(value.y) && value.y >= -.5 && value.y <= 10.5
const path = (value: unknown) => record(value) && uint(value.from_us) && uint(value.to_us) && value.to_us >= value.from_us && ['from_x','from_y','to_x','to_y'].every(key => finite(value[key]))
const player = (value: unknown) => position(value) && text(value.name,96) && text(value.character,64) && text(value.color,32)
  && ['health','max_health','charges','capacity','speed','carry','invulnerable_until_us','cursor'].every(key => uint(value[key]))
  && optional(value.bot_type, kind => text(kind,16))
  && optional(value.color_code, code => text(code,32))
  && bool(value.alive) && bool(value.camouflage) && list(value.held,4,direction)
  && optional(value.path, item => list(item,256,path)) && optional(value.path_complete,bool)
  && ['applied_cursor','applied_at_us','ordinary_power_cells','level'].every(key => optional(value[key],uint))

/** Validate before handing network values to the renderer or BigInt movement model. */
export function decodeSnapshot(raw: unknown): Snapshot {
  if (typeof raw !== 'string' || raw.length > MAX_SNAPSHOT_BYTES || new TextEncoder().encode(raw).length > MAX_SNAPSHOT_BYTES) throw new WireError('invalid')
  let value: unknown
  try { value = JSON.parse(raw) } catch { throw new WireError('invalid') }
  if (!record(value)) throw new WireError('invalid')
  if (value.protocol_version !== undefined && value.protocol_version !== WIRE_VERSION) throw new WireError('version')
  if (value.type !== 'snapshot' || !['playing','result'].includes(value.phase as string)
    || !text(value.match_id,128) || !value.match_id || !text(value.arena_code,64) || !uint(value.at_us) || !uint(value.sequence)
    || !list(value.players,4,player) || value.players.length < 1
    || new Set(value.players.map(item => (item as RecordValue).name)).size !== value.players.length
    || !list(value.bombs,512,item => position(item) && text(item.kind,64) && text(item.owner,128))
    || !list(value.fires,187,item => position(item) && ['cross','horizontal','vertical','left','right','up','down'].includes(item.sprite as string))
    || !list(value.tiles,187,item => position(item) && ['floor','crate','hard_wall','deadly_wall','visible_bonus'].includes(item.kind as string) && optional(item.bonus,v=>text(v,64)))
    || !list(value.mines,512,item => position(item) && finite(item.opacity))
    || !list(value.smoke,512,item => position(item) && text(item.id,128) && uint(item.starts_at_us) && uint(item.expires_at_us))
    || !record(value.equipment) || !text(value.equipment.selected,64) || !record(value.equipment.action) || !uint(value.equipment.action.cursor)
    || !optional(value.equipment.action.error,v=>text(v,4096))
    || !optional(value.equipment.mine_triggers,uint)
    || !(value.equipment.items === null || list(value.equipment.items,64,item=>record(item) && text(item.code,64) && uint(item.uses) && uint(item.total)))
    || !optional(value.server_epoch_id,v=>text(v,128)) || !optional(value.produced_at_ms,uint) || !optional(value.winner,v=>text(v,96))) throw new WireError('invalid')
  // Optional HUD extensions already have their own validation/fallback paths.
  return value as Snapshot
}

export type WritableSocket = Pick<WebSocket,'readyState'|'bufferedAmount'|'send'>
/** No secondary send queue: a congested connection must be closed and resumed. */
export function sendBounded(socket: WritableSocket | null, value: object): boolean {
  if (!socket || socket.readyState !== 1) return false
  const body=JSON.stringify(value)
  const bytes=new TextEncoder().encode(body).length
  if (bytes > MAX_COMMAND_BYTES || socket.bufferedAmount + bytes > MAX_BUFFERED_BYTES) return false
  try { socket.send(body); return true } catch { return false }
}

/** Failed attaches back off; one valid snapshot resets the caller's attempt count. */
export function reconnectDelay(attempt: number, random = Math.random()): number {
  return Math.min(5000,250 * 2 ** Math.min(5,Math.max(0,attempt))) + Math.floor(Math.max(0,Math.min(1,random))*250)
}

export function retryAfterDelay(header: string | null, now = Date.now()): number {
  if (!header || (!/^\d+$/.test(header) && !header.endsWith(' GMT'))) return 1000
  const duration = /^\d+$/.test(header) ? Number(header)*1000 : Date.parse(header)-now
  return Number.isFinite(duration) ? Math.max(1000,Math.min(60_000,duration)) : 1000
}
