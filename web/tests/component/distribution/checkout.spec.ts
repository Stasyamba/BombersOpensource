import { expect, test, type Page } from '@playwright/test'
import type {} from '../../../src/distribution/hosted'

const customerRef = 'c'.repeat(43)
const checkoutPage = '/tests/component/distribution/checkout.harness.html'
type ProofResponse = { status: number; code: string }

async function usePaymentFixtures(page: Page, { delayed = false, firstProof = 'paid', failRecovery = false, legacyRecovery = false } = {}) {
  await page.addInitScript(({ delayed, firstProof, customerRef, failRecovery, legacyRecovery }) => {
    const read = (key: string): string[] => JSON.parse(sessionStorage.getItem(key) ?? '[]')
    const save = (key: string, values: readonly string[]) => sessionStorage.setItem(key, JSON.stringify(values))
    const record = (event: string) => save('host-events', [...read('host-events'), event])
    window.BombastersHostV1 = {
      version: 1,
      payments: {
        async recover(ref) {
          if (ref !== customerRef) throw new Error('Wrong customer')
          record('recover')
          if (failRecovery && read('host-events').length === 1) throw new Error('SDK unavailable')
          const proofs = read('native-receipts')
          return legacyRecovery && proofs.length <= 1 ? proofs[0] ?? null : proofs
        },
        async checkout(request) {
          if (request.customerRef !== customerRef) throw new Error('Wrong customer')
          record('checkout')
          if (sessionStorage.getItem('native-first-charge')) return null
          sessionStorage.setItem('native-first-charge', 'complete')
          save('native-receipts', [...read('native-receipts'), firstProof])
          if (delayed) return new Promise<string>(() => {})
          return firstProof
        },
        async acknowledge(proof) {
          record(`ack:${proof}`)
          save('native-receipts', read('native-receipts').filter(receipt => receipt !== proof))
        },
      },
    }
  }, { delayed, firstProof, customerRef, failRecovery, legacyRecovery })
  const confirmed: string[] = []
  const failures = new Map<string, ProofResponse>()
  let showOffers = true
  await page.route(/\/api\/payments\/offers\?provider=hosted$/, route => route.fulfill({
    json: { customer_ref: customerRef, offers: showOffers ? [{ sku: 'crystals.30', label: '30 crystals' }] : [] },
  }))
  await page.route('**/api/payments/confirm', route => {
    const { provider, proof } = route.request().postDataJSON() as { provider: string; proof: string }
    expect(provider).toBe('hosted')
    confirmed.push(proof)
    const failure = failures.get(proof)
    return route.fulfill(failure ? { status: failure.status, json: { code: failure.code } } : { json: {} })
  })
  await page.goto(checkoutPage)
  const events = () => page.evaluate(() => JSON.parse(sessionStorage.getItem('host-events') ?? '[]') as string[])
  return { confirmed, failures, events, stopOffers: () => { showOffers = false } }
}

test('recovers the charge after closing the document without a second checkout', async ({ page }) => {
  const fixture = await usePaymentFixtures(page, { delayed: true })
  await page.getByRole('button', { name: 'Load' }).click()
  await page.getByRole('button', { name: '30 crystals' }).click()
  await expect.poll(fixture.events).toEqual(['recover', 'checkout'])
  expect(fixture.confirmed).toEqual([])
  fixture.stopOffers()
  await page.reload()
  await page.getByRole('button', { name: 'Load' }).click()
  await expect(page.getByRole('button', { name: '30 crystals' })).toHaveCount(0)
  await page.getByRole('button', { name: 'Recover' }).click()
  await expect(page.getByRole('status')).toHaveText('Покупка подтверждена.')
  expect(fixture.confirmed).toEqual(['paid'])
  expect(await fixture.events()).toEqual(['recover', 'checkout', 'recover', 'ack:paid'])
})

test('checks recovery before a new checkout and settles each recovered proof individually', async ({ page }) => {
  const fixture = await usePaymentFixtures(page, { firstProof: 'rejected', legacyRecovery: true })
  fixture.failures.set('rejected', { status: 401, code: 'provider_proof_rejected' })
  await page.getByRole('button', { name: 'Load' }).click()
  await page.getByRole('button', { name: '30 crystals' }).click()
  await expect(page.getByRole('status')).toContainText('Сервер отклонил квитанцию.')
  await expect(page.getByRole('button', { name: '30 crystals' })).toBeEnabled()

  await page.evaluate(() => sessionStorage.setItem('native-receipts', JSON.stringify(['rejected', 'paid', 'paid'])))
  await page.getByRole('button', { name: '30 crystals' }).click()
  await expect(page.getByRole('status')).toHaveText('Покупка подтверждена.')
  expect(fixture.confirmed).toEqual(['rejected', 'paid'])
  expect(await fixture.events()).toEqual(['recover', 'checkout', 'recover', 'ack:paid'])

  await page.getByRole('button', { name: 'Recover' }).click()
  await expect(page.getByRole('status')).toContainText('Сервер отклонил квитанцию.')
  await page.getByRole('button', { name: '30 crystals' }).click()
  await expect.poll(fixture.events).toEqual(['recover', 'checkout', 'recover', 'ack:paid', 'recover', 'recover', 'checkout'])
  expect(fixture.confirmed).toEqual(['rejected', 'paid'])
})

test('keeps a receipt on session expiry and confirms it after sign-in', async ({ page }) => {
  const fixture = await usePaymentFixtures(page)
  fixture.failures.set('paid', { status: 401, code: 'session_expired' })
  await page.getByRole('button', { name: 'Load' }).click()
  await page.getByRole('button', { name: '30 crystals' }).click()
  await expect(page.getByRole('status')).toContainText('Сессия истекла.')
  await expect(page.getByTestId('profile-refreshes')).toHaveText('1')
  await expect(page.getByRole('button', { name: '30 crystals' })).toBeDisabled()
  expect(await fixture.events()).toEqual(['recover', 'checkout'])

  fixture.failures.delete('paid')
  await page.getByRole('button', { name: 'Sign in again' }).click()
  await page.getByRole('button', { name: 'Load' }).click()
  await page.getByRole('button', { name: 'Recover' }).click()
  await expect(page.getByRole('status')).toHaveText('Покупка подтверждена.')
  expect(fixture.confirmed).toEqual(['paid', 'paid'])
  expect(await fixture.events()).toEqual(['recover', 'checkout', 'recover', 'ack:paid'])
})


test('keeps new checkout closed while recovery fails and retries a transient confirmation', async ({ page }) => {
  const fixture = await usePaymentFixtures(page, { failRecovery: true })
  fixture.failures.set('paid', { status: 503, code: 'provider_temporarily_unavailable' })
  await page.getByRole('button', { name: 'Load' }).click()
  await page.getByRole('button', { name: '30 crystals' }).click()
  await expect(page.getByRole('status')).toContainText('Не удалось сверить покупки на площадке.')
  expect(await fixture.events()).toEqual(['recover'])

  await page.getByRole('button', { name: '30 crystals' }).click()
  await expect(page.getByRole('status')).toContainText('Подтверждение покупки не получено.')
  await expect(page.getByRole('button', { name: '30 crystals' })).toBeDisabled()
  expect(await fixture.events()).toEqual(['recover', 'recover', 'checkout'])

  fixture.failures.delete('paid')
  await page.getByRole('button', { name: 'Recover' }).click()
  await expect(page.getByRole('status')).toHaveText('Покупка подтверждена.')
  expect(fixture.confirmed).toEqual(['paid', 'paid'])
  expect(await fixture.events()).toEqual(['recover', 'recover', 'checkout', 'ack:paid', 'recover'])
})
