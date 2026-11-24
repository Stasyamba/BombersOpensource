import { describe, expect, it } from 'vitest'
import { ExplosionPool } from '../../../src/ui/original/explosionPool'
class Media extends EventTarget {
  ended = false; error: { code: number } | null = null
  preload = ''; volume = 0; currentTime = 10; loads = 0; pauses = 0; calls = 0
  pending: { resolve: () => void; reject: () => void }[] = []
  load() { this.loads++ }
  pause() { this.pauses++ }
  play() { this.calls++; return new Promise<void>((resolve, reject) => this.pending.push({ resolve, reject: () => reject(new Error('denied')) })) }
}
function fixture() {
  const all: { url: string; media: Media }[] = []
  const pool = new ExplosionPool({ ordinary: '/v6', dynamite: '/v5' }, url => { const media = new Media(); all.push({ url, media }); return media as unknown as HTMLAudioElement })
  return { pool, all, voices: all.map(value => value.media) }
}
describe('bounded preloaded explosion pool', () => {
  it('prepares four voices once, routes by kind and drops excess without a queue', () => {
    const { pool, all, voices } = fixture()
    expect(all.map(value => value.url)).toEqual(['/v6','/v6','/v5','/v5'])
    expect(voices.every(value => value.loads === 1 && value.preload === 'auto')).toBe(true)
    for (let i = 0; i < 50; i++) { pool.play('ordinary'); pool.play('dynamite') }
    expect(voices.map(value => value.calls)).toEqual([1,1,1,1])
    voices[0]!.ended = true; voices[0]!.dispatchEvent(new Event('ended')); voices[0]!.ended = false
    expect(voices[0]!.calls).toBe(1)
    pool.play('ordinary'); expect(voices[0]!.calls).toBe(2)
  })
  it('release on rejection/error and stop synchronously without delayed replay', async () => {
    const { pool, voices } = fixture()
    pool.play('ordinary'); voices[0]!.pending[0]!.reject(); await Promise.resolve()
    pool.play('ordinary'); expect(voices[0]!.calls).toBe(2)
    voices[0]!.error = { code: 4 }; voices[0]!.dispatchEvent(new Event('error')); voices[0]!.error = null
    pool.play('ordinary'); expect(voices[0]!.calls).toBe(3)
    pool.stop(); expect(voices.every(value => value.pauses === 1 && value.currentTime === 0)).toBe(true)
    voices[0]!.pending[2]!.resolve(); await Promise.resolve()
    expect(voices[0]!.pauses).toBe(2)
  })
  it('queued old ended/error events cannot free the current healthy reused voice', () => {
    const { pool, voices } = fixture()
    pool.play('ordinary'); pool.stop(); pool.play('ordinary')
    voices[0]!.dispatchEvent(new Event('ended')); voices[0]!.dispatchEvent(new Event('error'))
    pool.play('ordinary'); pool.play('ordinary')
    expect(voices.map(value => value.calls)).toEqual([2,1,0,0])
    voices[0]!.ended = true; voices[0]!.dispatchEvent(new Event('ended')); voices[0]!.ended = false
    pool.play('ordinary'); expect(voices[0]!.calls).toBe(3)
    voices[0]!.error = { code: 4 }; voices[0]!.dispatchEvent(new Event('error')); voices[0]!.error = null
    pool.play('ordinary'); expect(voices[0]!.calls).toBe(4)
  })
  it('old pending play completion/rejection cannot release or pause a reused voice', async () => {
    const { pool, voices } = fixture()
    pool.play('ordinary'); pool.stop(); pool.play('ordinary')
    voices[0]!.pending[0]!.reject(); await Promise.resolve()
    pool.play('ordinary'); pool.play('ordinary')
    expect(voices.map(value => value.calls)).toEqual([2,1,0,0])
    voices[0]!.pending[1]!.resolve(); await Promise.resolve()
    expect(voices[0]!.pauses).toBe(1)
    pool.stop(); pool.play('ordinary'); pool.stop(); pool.play('ordinary')
    voices[0]!.pending[2]!.resolve(); await Promise.resolve()
    expect(voices[0]!.pauses).toBe(3)
  })
})
