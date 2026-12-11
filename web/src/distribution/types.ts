export type PlatformEntry = {
  start: (mount: () => void) => void | Promise<void>
}

export type AuthAdapter =
  | { kind: 'nickname' }
  | { kind: 'provider'; label: string; available?: () => boolean; requestProof: () => Promise<string | null> }

export type CheckoutRequest = { sku: string; customerRef: string }
export type RecoveredPurchases = readonly string[] | string | null

export type PaymentsAdapter =
  | { kind: 'disabled' }
  | {
      kind: 'provider'
      available?: () => boolean
      checkout: (request: CheckoutRequest) => Promise<string | null>
      recover: (customerRef: string) => Promise<RecoveredPurchases>
      acknowledge?: (proof: string) => Promise<void>
    }

export type Distribution = {
  target: string
  platform: PlatformEntry
  authProvider: string
  auth: AuthAdapter
  paymentsProvider: string
  payments: PaymentsAdapter
}
