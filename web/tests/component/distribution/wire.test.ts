import { afterEach, expect, test, vi } from 'vitest'
import { hostedAuth, hostedPayments, type HostedBridge } from '../../../src/distribution/hosted'
import { providerRequest, readCheckoutOffers } from '../../../src/distribution/wire'

afterEach(() => vi.unstubAllGlobals())

test('uses only the server offer and opaque customer reference to start the host checkout', async () => {
  const customerRef = 'c'.repeat(43)
  const catalog = readCheckoutOffers({ customer_ref: customerRef, offers: [{ sku: 'pack', label: 'Кристаллы', amount: 999 }] })
  expect(catalog).toEqual({ customerRef, offers: [{ sku: 'pack', label: 'Кристаллы' }] })
  const bridge: HostedBridge = {
    version: 1,
    auth: { requestProof: async () => 'native login proof' },
    payments: { checkout: vi.fn(async () => 'native receipt'), recover: vi.fn(async () => 'native receipt') },
  }
  vi.stubGlobal('window', { BombastersHostV1: bridge })
  expect(hostedAuth.available?.()).toBe(true)
  expect(await hostedAuth.requestProof()).toBe('native login proof')
  expect(hostedPayments.available?.()).toBe(true)
  expect(await hostedPayments.recover(customerRef)).toBe('native receipt')
  expect(bridge.payments!.recover).toHaveBeenCalledWith(customerRef)
  const proof = await hostedPayments.checkout({ customerRef, sku: catalog.offers[0]!.sku })
  expect(bridge.payments!.checkout).toHaveBeenCalledWith({ customerRef, sku: 'pack' })
  expect(providerRequest('hosted', proof!)).toEqual({
    method: 'POST',
    body: '{"provider":"hosted","proof":"native receipt"}',
  })
})

test('does not fabricate credentials or a purchase when opened without a supported host', async () => {
  vi.stubGlobal('window', { BombastersHostV1: { version: 2 } })
  expect(hostedAuth.available?.()).toBe(false)
  expect(hostedPayments.available?.()).toBe(false)
  await expect(hostedAuth.requestProof()).rejects.toThrow('unavailable')
  await expect(hostedPayments.checkout({ customerRef: 'c'.repeat(43), sku: 'pack' })).rejects.toThrow('unavailable')
})

test('keeps native purchases unavailable when the V1 host supplies checkout alone', async () => {
  const checkout = vi.fn(async () => 'native receipt')
  vi.stubGlobal('window', { BombastersHostV1: { version: 1, payments: { checkout } } })
  expect(hostedPayments.available?.()).toBe(false)
  await expect(hostedPayments.checkout({ customerRef: 'c'.repeat(43), sku: 'pack' })).rejects.toThrow('unavailable')
  expect(checkout).not.toHaveBeenCalled()
})

test('rejects malformed or ambiguous offers and blank proof', () => {
  const customer_ref = 'x'.repeat(43)
  expect(() => readCheckoutOffers({ customer_ref: 'bad', offers: [] })).toThrow()
  expect(() => readCheckoutOffers({ customer_ref, offers: [{ sku: 'x', label: 'One' }, { sku: 'x', label: 'Two' }] })).toThrow()
  expect(() => providerRequest('hosted', '  ')).toThrow()
})
