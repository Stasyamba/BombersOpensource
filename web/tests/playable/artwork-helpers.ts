import { createHash } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { expect, type Locator, type Page } from '@playwright/test'

const { assets } = JSON.parse(readFileSync(new URL('../../public/generated/art/hd-v1/manifest.json', import.meta.url), 'utf8')) as {
  assets: { id: string; sha256: string }[]
}

async function artworkDigest(image: Locator) {
  return image.evaluate(async (element: HTMLImageElement) => {
    if (!element.complete || !element.naturalWidth) return ''
    const data = await (await fetch(element.currentSrc)).arrayBuffer()
    const digest = await crypto.subtle.digest('SHA-256', data)
    return Array.from(new Uint8Array(digest), byte => byte.toString(16).padStart(2, '0')).join('')
  })
}

export async function expectArtwork(image: Locator, assetID: string, legacyPath: string, mode?: 'hd' | 'legacy') {
  const asset = assets.find(value => value.id === assetID)
  if (!asset) throw new Error('Missing artwork manifest entry')
  const expected = []
  if (mode !== 'legacy') expected.push(asset.sha256)
  if (mode !== 'hd') {
    expected.push(createHash('sha256').update(readFileSync(new URL(`../../public${legacyPath}`, import.meta.url))).digest('hex'))
  }
  await expect(image).toBeVisible()
  await expect.poll(() => artworkDigest(image)).toMatch(new RegExp(`^(?:${expected.join('|')})$`))
}

export async function expectBattleArtwork(page: Page, image: Locator, assetID: string, legacyPath: string) {
  const mode = await page.locator('.arena').getAttribute('data-art-mode') === 'hd' ? 'hd' : 'legacy'
  await expectArtwork(image, assetID, legacyPath, mode)
}
