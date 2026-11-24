import { createContext, useContext, useSyncExternalStore } from 'react'
import manifest from '../../../public/generated/art/hd-v1/manifest.json'
import { legacyWorldAssets } from './legacyWorldAssets.generated'

export type ArtMode = 'legacy' | 'hd'
type ImageAsset = { id: string; url: string; width: number; height: number }
type PreparedImage = { image: HTMLImageElement; url: string; background: string }

const assets: readonly ImageAsset[] = manifest.assets
const prepared = new Map<string, PreparedImage>()
const listeners = new Set<() => void>()
const legacyBackgrounds = Object.fromEntries(Object.entries(legacyWorldAssets).map(([id, url]) => [id, `url("${url}")`]))
const timeoutMS = 15_000
let ready = false
let attempt: Promise<boolean> | undefined

export const ArtModeContext = createContext<ArtMode | 'auto'>('auto')
export const artworkReady = () => ready

const subscribe = (listener: () => void) => {
  listeners.add(listener)
  return () => { listeners.delete(listener) }
}

export function useArtMode(): ArtMode {
  const mode = useContext(ArtModeContext)
  const complete = useSyncExternalStore(subscribe, artworkReady, () => false)
  return mode === 'auto' ? (complete ? 'hd' : 'legacy') : mode
}

export function artworkURL(id: string): string {
  const entry = prepared.get(id)
  if (!ready || !entry) throw new Error(`Artwork is not prepared: ${id}`)
  return entry.url
}

export function artworkSource(id: string, mode: ArtMode): string {
  if (mode === 'hd') return artworkURL(id)
  const url = legacyWorldAssets[id]
  if (!url) throw new Error(`Unknown legacy artwork: ${id}`)
  return url
}

export function artworkBackground(id: string, mode: ArtMode): string {
  if (mode === 'legacy') return legacyBackgrounds[id]!
  const entry = prepared.get(id)
  if (!ready || !entry) throw new Error(`Artwork is not prepared: ${id}`)
  return entry.background
}

export function useArtworkSource(id: string): string {
  return artworkSource(id, useArtMode())
}

async function decodeAsset(asset: ImageAsset, signal: AbortSignal): Promise<PreparedImage> {
  const image = new Image()
  let url: string | undefined
  let rejectAbort: (error: Error) => void = () => {}
  const aborted = new Promise<never>((_, reject) => { rejectAbort = reject })
  const onAbort = () => {
    image.src = ''
    rejectAbort(new Error('Artwork preparation aborted'))
  }
  signal.addEventListener('abort', onAbort, { once: true })
  try {
    if (signal.aborted) throw new Error('Artwork preparation aborted')
    const fetchAndDecode = async () => {
      const response = await fetch(asset.url, { signal, priority: 'low' })
      if (!response.ok) throw new Error(`Artwork response ${response.status}`)
      const blob = await response.blob()
      if (signal.aborted) throw new Error('Artwork preparation aborted')
      url = URL.createObjectURL(blob)
      image.src = url
      await image.decode()
      if (signal.aborted) throw new Error('Artwork preparation aborted')
      if (image.naturalWidth !== asset.width || image.naturalHeight !== asset.height)
        throw new Error('Artwork dimensions differ from the manifest')
      return { image, url, background: `url("${url}")` }
    }
    return await Promise.race([fetchAndDecode(), aborted])
  } catch (error) {
    image.src = ''
    if (url) URL.revokeObjectURL(url)
    throw error
  } finally {
    signal.removeEventListener('abort', onAbort)
  }
}

// Cosmetic work never delays application mounting, networking or game entry.
// One attempt per page session; a failed/partial pack stays entirely legacy.
export function prepareArtwork(): Promise<boolean> {
  if (attempt) return attempt
  attempt = (async () => {
    const temporary = new Map<string, PreparedImage>()
    const abort = new AbortController()
    let next = 0
    let failed = false
    const worker = async () => {
      while (!failed && next < assets.length) {
        const asset = assets[next++]!
        const timer = setTimeout(() => abort.abort(), timeoutMS)
        try {
          const entry = await decodeAsset(asset, abort.signal)
          temporary.set(asset.id, entry)
        } catch {
          failed = true
          abort.abort()
        } finally { clearTimeout(timer) }
      }
    }
    await Promise.all([worker(), worker()])
    if (failed || temporary.size !== assets.length) {
      for (const entry of temporary.values()) {
        entry.image.src = ''
        URL.revokeObjectURL(entry.url)
      }
      return false
    }
    for (const [id, entry] of temporary) prepared.set(id, entry)
    ready = true
    for (const listener of listeners) listener()
    return true
  })()
  return attempt
}
