import { readdir, readFile } from 'node:fs/promises'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

const directory = dirname(fileURLToPath(import.meta.url))
const sharedDirectory = resolve(directory, '../../../src/ui/shared')

async function sourceFiles(directoryPath: string): Promise<string[]> {
  const entries = await readdir(directoryPath, { withFileTypes: true })
  const nested = await Promise.all(entries.map(async (entry) => {
    const path = resolve(directoryPath, entry.name)
    if (entry.isDirectory()) return sourceFiles(path)
    return /\.(?:ts|tsx)$/.test(entry.name) ? [path] : []
  }))
  return nested.flat()
}

function imports(source: string) {
  return [...source.matchAll(/(?:import|export)\s+(?:type\s+)?(?:[^'"()]+?\s+from\s+)?['"]([^'"]+)['"]|import\s*\(\s*['"]([^'"]+)['"]\s*\)/g)]
    .map((match) => match[1] ?? match[2])
}

describe('W00 shared UI import boundary', () => {
  it('W00-K03: shared primitives do not import session, net, or transport modules', async () => {
    const files = await sourceFiles(sharedDirectory)
    expect(files).not.toEqual([])
    const specifiers = (await Promise.all(files.map(async (path) => ({
      path,
      specifiers: imports(await readFile(path, 'utf8')),
    })))).flatMap((entry) => entry.specifiers.map((specifier) => ({ path: entry.path, specifier })))

    expect(specifiers).not.toEqual(expect.arrayContaining([
      expect.objectContaining({ specifier: expect.stringMatching(/(?:^|\/)(?:session|net|transport)(?:\/|$)/) }),
    ]))
  })
})
