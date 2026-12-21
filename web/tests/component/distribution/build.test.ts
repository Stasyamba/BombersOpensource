import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import { describe, expect, test } from 'vitest'
import { distributionPlugin, selectDistribution } from '../../../build/distribution'

const root = fileURLToPath(new URL('../../../', import.meta.url))
const probe = fileURLToPath(new URL('./probe.ts', import.meta.url))

describe('distribution build', () => {
  test('bundles web and hosted separately through the same Vite selector', async () => {
    const bundles = await Promise.all([{}, { BOMBERS_PLATFORM: 'hosted' }].map(async env => {
      const result = await build({
        configFile: false,
        root,
        logLevel: 'silent',
        plugins: [distributionPlugin(selectDistribution(env))],
        build: { write: false, lib: { entry: probe, formats: ['es'] } },
      })
      if (!Array.isArray(result) || result.length !== 1 || !('output' in result[0]!)) {
        throw new Error('Expected static library output')
      }
      return result[0].output.map(output => output.type === 'chunk' ? output.code : '').join('')
    }))
    expect(bundles[0]).toContain('nickname')
    expect(bundles[0]).not.toContain('BombastersHostV1')
    expect(bundles[1]).toContain('BombastersHostV1')
  })

  test('can select provider login with disabled payments independently', () => {
    expect(selectDistribution({ BOMBERS_PLATFORM: 'hosted', BOMBERS_PAYMENTS_PROVIDER: 'disabled' }))
      .toMatchObject({ target: 'hosted', authProvider: 'hosted', paymentsProvider: 'disabled' })
  })

  test.each([
    ['BOMBERS_PLATFORM', 'other'],
    ['BOMBERS_PLATFORM', ''],
    ['BOMBERS_AUTH_PROVIDER', 'constructor'],
    ['BOMBERS_PAYMENTS_PROVIDER', 'typo'],
  ])('rejects unsupported %s=%s', (variable, value) => {
    expect(() => selectDistribution({ [variable]: value })).toThrow(variable)
  })

  test('rejects nickname login for hosted', () => {
    expect(() => selectDistribution({ BOMBERS_PLATFORM: 'hosted', BOMBERS_AUTH_PROVIDER: 'nickname' }))
      .toThrow('requires provider login')
  })

  test('rejects hosted payments with the default web nickname login', () => {
    expect(() => selectDistribution({ BOMBERS_PLATFORM: 'web', BOMBERS_PAYMENTS_PROVIDER: 'hosted' }))
      .toThrow('BOMBERS_PAYMENTS_PROVIDER hosted requires provider login')
  })

  test('supports hosted payments in the web build with provider login', () => {
    expect(selectDistribution({ BOMBERS_AUTH_PROVIDER: 'hosted', BOMBERS_PAYMENTS_PROVIDER: 'hosted' }))
      .toMatchObject({ target: 'web', authProvider: 'hosted', paymentsProvider: 'hosted' })
  })
})
