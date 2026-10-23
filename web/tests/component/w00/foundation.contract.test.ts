import { readFile } from 'node:fs/promises'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

const directory = dirname(fileURLToPath(import.meta.url))
const stylesheet = resolve(directory, '../../../src/ui/theme/foundation.css')

async function source() {
  return readFile(stylesheet, 'utf8')
}

function blockAfter(css: string, marker: string) {
  const start = css.indexOf(marker)
  if (start === -1) return undefined
  const opening = css.indexOf('{', start + marker.length)
  if (opening === -1) return undefined
  let depth = 0
  for (let index = opening; index < css.length; index += 1) {
    if (css[index] === '{') depth += 1
    if (css[index] === '}') {
      depth -= 1
      if (depth === 0) return css.slice(opening + 1, index)
    }
  }
  return undefined
}

function milliseconds(value: string) {
  return [...value.matchAll(/(\d+(?:\.\d+)?)(ms|s)\b/g)].map((match) => Number(match[1]) * (match[2] === 's' ? 1_000 : 1))
}

describe('W00 theme foundation source contract', () => {
  it('W00-K01/K02: declares approved local faces, accepted fallback/OKLCH roles, spacing, radii, and type roles', async () => {
    const css = await source()
    const faces = [...css.matchAll(/@font-face\s*\{([^}]*)\}/g)].map((match) => match[1])
    for (const required of [
      { family: 'Russo One', file: 'russoone-RussoOne-Regular.ttf', weight: '400' },
      { family: 'PT Sans', file: 'ptsans-PT_Sans-Web-Regular.ttf', weight: '400' },
      { family: 'PT Sans', file: 'ptsans-PT_Sans-Web-Bold.ttf', weight: '700' },
    ]) {
      const face = faces.find((candidate) => candidate.includes(required.file))
      expect(face, required.file).toBeDefined()
      expect(face).toMatch(new RegExp(`font-family:\\s*['\"]?${required.family}`))
      expect(face).toMatch(new RegExp(`font-weight:\\s*${required.weight}`))
      expect(face).not.toMatch(/url\s*\(\s*['"]?https?:/i)
    }

    const roles = [
      ['--ui-bg', '#151b24', '0.21 0.018 255'],
      ['--ui-surface', '#222b36', '0.27 0.018 255'],
      ['--ui-fg', '#ecece6', '0.94 0.006 100'],
      ['--ui-muted', '#a4adba', '0.74 0.02 245'],
      ['--ui-border', '#4b5869', '0.45 0.025 255'],
      ['--ui-control-border', '#6c7787', '0.57 0.025 255'],
      ['--ui-accent', '#efbd39', '0.82 0.16 85'],
      ['--ui-accent-fg', '#151b24', '0.21 0.018 255'],
      ['--ui-success', '#86cf89', '0.79 0.13 145'],
      ['--ui-error', '#f58a82', '0.76 0.15 25'],
    ] as const
    for (const [name, fallback, oklch] of roles) {
      expect(css).toContain(`${name}: ${fallback}`)
      expect(css).toContain(`${name}: oklch(${oklch})`)
    }
    expect(css).toContain('--ui-space: 4px')
    expect(css).toMatch(/--ui-radius(?:-small)?: 4px/)
    expect(css).toMatch(/--ui-radius(?:-large)?: 8px/)
    expect(css).toMatch(/font-variant-numeric:\s*tabular-nums/)
    expect(css).toMatch(/font-family:\s*['"]?PT Sans/i)
    expect(css).toMatch(/font-family:\s*['"]?Russo One/i)
  })

  it('W00-K01/K02: admits only transform/opacity motion at 120 ms or less and disables all motion under reduced-motion', async () => {
    const css = await source()
    const declarations = [...css.matchAll(/(?:^|[;{])\s*(transition(?:-[\w-]+)?|animation(?:-[\w-]+)?)\s*:\s*([^;{}]+)/gm)]
      .map((match) => ({ property: match[1], value: match[2].trim() }))
    for (const declaration of declarations) {
      expect(declaration.value).not.toMatch(/\ball\b/)
      for (const duration of milliseconds(declaration.value)) expect(duration).toBeLessThanOrEqual(120)
      if (declaration.property === 'transition' || declaration.property === 'transition-property') {
        for (const property of declaration.value.split(',').map((value) => value.trim().split(/\s+/)[0])) {
          expect(['none', 'opacity', 'transform']).toContain(property)
        }
      }
    }

    for (const match of css.matchAll(/@keyframes\s+[^\s{]+\s*\{/g)) {
      const keyframes = blockAfter(css, match[0].slice(0, -1))
      expect(keyframes).toBeDefined()
      const properties = [...keyframes!.matchAll(/(?:^|[;{])\s*([\w-]+)\s*:/g)].map((property) => property[1])
      expect(properties.every((property) => ['opacity', 'transform'].includes(property))).toBe(true)
    }

    const reducedMarker = css.match(/@media\s*\(\s*prefers-reduced-motion\s*:\s*reduce\s*\)/)?.[0]
    const reduced = reducedMarker === undefined ? undefined : blockAfter(css, reducedMarker)
    expect(reduced).toBeDefined()
    expect(reduced).toMatch(/transition\s*:\s*none/)
    expect(reduced).toMatch(/animation\s*:\s*none/)
  })
})
