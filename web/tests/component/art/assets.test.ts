import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createHash } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import manifest from '../../../public/generated/art/hd-v1/manifest.json'
import { legacyHeroAssets } from '../../../src/ui/original/legacyHeroAssets.generated'

const entries = manifest.assets
beforeEach(() => { vi.resetModules() })
afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks(); vi.unstubAllGlobals() })

it('ships the complete approved hero/world pack with immutable matching bytes and dimensions', () => {
  const expected: string[] = []
  for (const hero of ['fury-joe','r2-d3','zombie']) for (const direction of ['down','left','up','right'])
    for (const color of ['default','scarlet','azure','violet']) expected.push(`hero.${hero}.${direction}.${color}`)
  for (const theme of ['fields','castle']) for (const kind of ['ground','wall','crate']) expected.push(`world.${theme}.${kind}`)
  for (const kind of ['bomb','dynamite','mine','smoke']) expected.push(`world.${kind}`)
  for (const bonus of ['capacity','power','speed','heal','gold']) expected.push(`world.bonus.${bonus}`)
  for (const part of ['cross','horizontal','vertical','left','right','up','down']) expected.push(`world.fire.${part}`)
  expect(entries.map(a => a.id).sort()).toEqual(expected.sort())
  expect(new Set(entries.map(a => a.url)).size).toBe(70)
  for (const entry of entries) {
    const bytes = readFileSync(resolve('public',entry.url.slice(1)))
    expect(createHash('sha256').update(bytes).digest('hex')).toBe(entry.sha256)
    expect(entry.url).toContain(entry.sha256.slice(0,12))
    expect([bytes.readUInt32BE(16),bytes.readUInt32BE(20)]).toEqual([entry.width,entry.height])
  }
  for (const [name,data] of Object.entries(legacyHeroAssets))
    expect(Buffer.from(data.split(',')[1]!, 'base64')).toEqual(readFileSync(resolve('public/sprites',name+'.png')))
})

function fakeIO(options: { fail?: string; hangDecode?: boolean; hangBody?: boolean } = {}) {
  let active = 0, maximum = 0, created = 0
  const revoked = new Set<string>(), byURL = new Map<string, (typeof entries)[number]>(), images: FakeImage[] = []
  class FakeImage {
    src = ''; naturalWidth = 0; naturalHeight = 0
    constructor() { images.push(this) }
    decode() {
      if (options.hangDecode) return new Promise<void>(() => {})
      const entry = byURL.get(this.src)!
      this.naturalWidth = entry.width; this.naturalHeight = entry.height
      return Promise.resolve()
    }
  }
  vi.stubGlobal('Image',FakeImage)
  vi.spyOn(URL,'createObjectURL').mockImplementation(blob => {
    const url = `blob:test-${++created}`
    byURL.set(url,(blob as unknown as { entry: (typeof entries)[number] }).entry)
    return url
  })
  vi.spyOn(URL,'revokeObjectURL').mockImplementation(url => { revoked.add(url) })
  const fetchMock = vi.fn(async (url: string, init: RequestInit) => {
    const entry = entries.find(a => a.url === url)!
    expect((init as RequestInit & { priority: string }).priority).toBe('low')
    active++; maximum = Math.max(maximum,active)
    return { ok: entry.id !== options.fail, status: entry.id === options.fail ? 404 : 200,
      blob: async () => {
        if (options.hangBody) return new Promise(() => {})
        await Promise.resolve(); active--
        return { entry }
      } }
  })
  vi.stubGlobal('fetch',fetchMock)
  return { fetchMock, revoked, images, maximum: () => maximum, created: () => created }
}

it('prepares at most two resources at a time, publishes atomically and retains decoded URLs', async () => {
  const io = fakeIO(), art = await import('../../../src/ui/original/artAssets')
  const first = art.prepareArtwork()
  expect(art.prepareArtwork()).toBe(first)
  expect(art.artworkReady()).toBe(false)
  expect(() => art.artworkURL(entries[0]!.id)).toThrow()
  expect(await first).toBe(true)
  expect(io.maximum()).toBeLessThanOrEqual(2)
  expect(io.fetchMock).toHaveBeenCalledTimes(70)
  expect(art.artworkReady()).toBe(true)
  expect(entries.every(a => art.artworkURL(a.id).startsWith('blob:'))).toBe(true)
  expect(io.revoked.size).toBe(0)
  expect(await art.prepareArtwork()).toBe(true)
  expect(io.fetchMock).toHaveBeenCalledTimes(70)
})

it('discards a nearly complete failed pack and never retries per render or match', async () => {
  const io = fakeIO({ fail: entries.at(-1)!.id }), art = await import('../../../src/ui/original/artAssets')
  expect(await art.prepareArtwork()).toBe(false)
  expect(art.artworkReady()).toBe(false)
  expect(() => art.artworkURL(entries[0]!.id)).toThrow()
  expect(io.revoked.size).toBe(io.created())
  expect(io.images.every(i => !i.src)).toBe(true)
  const calls = io.fetchMock.mock.calls.length
  expect(await art.prepareArtwork()).toBe(false)
  expect(io.fetchMock).toHaveBeenCalledTimes(calls)
  expect(art.artworkSource('world.bomb','legacy')).toMatch(/^data:image\/png;base64,/)
})

for (const stage of ['hangBody','hangDecode'] as const) it(`bounds ${stage} and cancels both workers without publishing or leaking URLs`, async () => {
  vi.useFakeTimers()
  const io = fakeIO({ [stage]: true }), art = await import('../../../src/ui/original/artAssets')
  const result = art.prepareArtwork()
  await vi.advanceTimersByTimeAsync(15_001)
  expect(await result).toBe(false)
  expect(io.fetchMock).toHaveBeenCalledTimes(2)
  expect(io.revoked.size).toBe(io.created())
  expect(art.artworkReady()).toBe(false)
  expect(art.artworkSource('world.fire.cross','legacy')).toMatch(/^data:image\/png;base64,/)
})
