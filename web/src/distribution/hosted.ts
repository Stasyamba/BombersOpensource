import type { AuthAdapter, CheckoutRequest, PaymentsAdapter, PlatformEntry, RecoveredPurchases } from './types'

export type HostedBridge = {
  version: 1
  auth?: { requestProof: () => Promise<string | null> }
  payments?: {
    checkout: (request: CheckoutRequest) => Promise<string | null>
    recover: (customerRef: string) => Promise<RecoveredPurchases>
    acknowledge?: (proof: string) => Promise<void>
  }
}

declare global {
  interface Window {
    BombastersHostV1?: HostedBridge
  }
}

function bridge(): HostedBridge | undefined {
  const candidate = window.BombastersHostV1
  return candidate?.version === 1 ? candidate : undefined
}

export const hostedEntry: PlatformEntry = { start: mount => mount() }

export const hostedAuth: AuthAdapter = {
  kind: 'provider',
  label: 'Войти через площадку',
  available: () => typeof bridge()?.auth?.requestProof === 'function',
  async requestProof() {
    const auth = bridge()?.auth
    if (typeof auth?.requestProof !== 'function') throw new Error('Hosted login unavailable')
    return auth.requestProof()
  },
}

function paymentBridge() {
  const payments = bridge()?.payments
  return typeof payments?.checkout === 'function' && typeof payments.recover === 'function' ? payments : undefined
}

export const hostedPayments: PaymentsAdapter = {
  kind: 'provider',
  available: () => !!paymentBridge(),
  async checkout(request) {
    const payments = paymentBridge()
    if (!payments) throw new Error('Hosted purchases unavailable')
    return payments.checkout(request)
  },
  async recover(customerRef) {
    const payments = paymentBridge()
    if (!payments) throw new Error('Hosted purchases unavailable')
    return payments.recover(customerRef)
  },
  get acknowledge() {
    const payments = paymentBridge()
    return typeof payments?.acknowledge === 'function' ? payments.acknowledge.bind(payments) : undefined
  },
}
