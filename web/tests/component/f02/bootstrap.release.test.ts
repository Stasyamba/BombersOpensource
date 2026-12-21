import { cp, mkdir, mkdtemp, readdir, readFile, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { spawnSync } from 'node:child_process'
import { describe, expect, it, onTestFinished } from 'vitest'

const testDirectory = dirname(fileURLToPath(import.meta.url))
const webDirectory = resolve(testDirectory, '../../..')
const repositoryDirectory = resolve(webDirectory, '..')
const fixtureDirectory = resolve(repositoryDirectory, 'tests/fixtures/F02')

type CommandResult = ReturnType<typeof spawnSync>

function run(
  command: string,
  args: string[],
  cwd: string,
  env: NodeJS.ProcessEnv = {},
  timeout?: number,
): CommandResult {
  return spawnSync(command, args, {
    cwd,
    encoding: 'utf8',
    env: { ...process.env, ...env },
    timeout,
  })
}

function commandOutput(result: CommandResult) {
  return `${result.stdout ?? ''}${result.stderr ?? ''}`
}

async function copyWebSource() {
  const repositoryCopy = await mkdtemp(join(tmpdir(), 'bombers-f02-lock-copy-'))
  onTestFinished(() => rm(repositoryCopy, { force: true, recursive: true }))
  const directory = join(repositoryCopy, 'web')
  await mkdir(directory)
  const files = [
    'index.html',
    'package-lock.json',
    'package.json',
    'tsconfig.app.json',
    'tsconfig.json',
    'tsconfig.node.json',
    'vite.config.ts',
  ]

  await Promise.all(files.map((file) => cp(join(webDirectory, file), join(directory, file))))
  const directories = ['web/build', 'web/src', 'web/public', 'audio', 'tools/audio', 'tests/fixtures']
  await Promise.all(directories.map(path => cp(join(repositoryDirectory, path), join(repositoryCopy, path), { recursive: true })))
  return directory
}

async function bundleContents(directory: string): Promise<string[]> {
  const entries = await readdir(directory, { recursive: true, withFileTypes: true })
  const files = entries.filter((entry) => entry.isFile()).map((entry) => entry.parentPath === undefined
    ? join(directory, entry.name)
    : join(entry.parentPath, entry.name))

  return Promise.all(files.sort().map(async (file) => {
    const relativePath = file.slice(directory.length + 1)
    return `${relativePath}\n${await readFile(file, 'utf8')}`
  }))
}

describe('F02 release contracts', () => {
  it('F02-K01: produces identical bundles from two isolated lockfile installs without legacy peer mode', async () => {
    const firstCopy = await copyWebSource()
    const secondCopy = await copyWebSource()

    for (const folder of ['sfx/local-selected', 'music/battle']) {
      const mediaDirectory = join(secondCopy, 'public', folder)
      await mkdir(mediaDirectory, { recursive: true })
      await writeFile(join(mediaDirectory, 'recording.mp3'), 'optional audio sentinel')
    }

    for (const copy of [firstCopy, secondCopy]) {
      const install = run('npm', ['ci'], copy)
      expect(commandOutput(install)).not.toContain('ERESOLVE')
      expect(install.status, commandOutput(install)).toBe(0)

      const build = run('npm', ['run', 'build'], copy, { NODE_ENV: 'production', VITE_BOMBERS_AUDIO_SET: 'legacy' })
      expect(build.status, commandOutput(build)).toBe(0)
      expect(commandOutput(build)).toContain('built in')
    }

    expect(await bundleContents(join(firstCopy, 'dist'))).toEqual(await bundleContents(join(secondCopy, 'dist')))
  }, 120_000)

  it('F02-K02: TypeScript returns a nonzero status for the intentional type error fixture', () => {
    const fixture = join(fixtureDirectory, 'intentional-type-error.ts')
    const typecheck = run(process.execPath, [
      join(webDirectory, 'node_modules/typescript/bin/tsc'),
      '--noEmit',
      '--strict',
      '--pretty', 'false',
      '--locale', 'en',
      fixture,
    ], webDirectory, {}, 20_000)

    const output = commandOutput(typecheck)
    const codes = [...new Set(output.match(/\bTS[0-9]{4,5}\b/g))].join(',') || 'none'
    const evidence = `F02-K02 tsc exit=${typecheck.status} signal=${typecheck.signal ?? 'none'} codes=${codes}`
    expect(typecheck.error, evidence).toBeUndefined()
    expect(typecheck.signal, evidence).toBeNull()
    expect(typecheck.status, evidence).toBeGreaterThan(0)
    expect(output, evidence).toMatch(/intentional-type-error\.ts\(3,\d+\): error TS2322: Type 'number' is not assignable to type 'string'/)
  }, 30_000)

  it('F02-K03: excludes server and test sentinels from a production bundle', async () => {
    const outputDirectory = await mkdtemp(join(tmpdir(), 'bombers-f02-secret-build-'))
    onTestFinished(() => rm(outputDirectory, { force: true, recursive: true }))
    const serverSecret = 'F02_SERVER_SECRET_MUST_NOT_SHIP_91d1c8'
    const testHook = 'F02_TEST_HOOK_MUST_NOT_SHIP_23ab0e'
    const build = run(process.execPath, [
      join(webDirectory, 'node_modules/vite/bin/vite.js'),
      'build',
      '--outDir',
      outputDirectory,
    ], webDirectory, {
      F02_SERVER_SECRET: serverSecret,
      F02_TEST_HOOK: testHook,
      NODE_ENV: 'production',
      VITE_BOMBERS_AUDIO_SET: 'legacy',
    })

    expect(build.status).toBe(0)
    const productionBundle = (await bundleContents(outputDirectory)).join('\n')
    expect(productionBundle).not.toContain(serverSecret)
    expect(productionBundle).not.toContain(testHook)
  }, 60_000)
})
