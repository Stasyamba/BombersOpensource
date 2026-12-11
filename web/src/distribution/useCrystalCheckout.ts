import { useEffect, useMemo, useRef, useState } from 'react'
import type { PaymentsAdapter } from './types'
import { checkedProof, providerRequest, readCheckoutOffers, type CheckoutOffers, type CrystalOffer } from './wire'

type API = <T>(path: string, init?: RequestInit) => Promise<T>
type Pending = { proof: string; credited: boolean }
type Resolution = 'confirmed' | 'rejected'
type Flow = {
  catalog?: CheckoutOffers
  pending?: Pending
  inFlight?: AbortController
  resolved: Map<string, Resolution>
}
const proofRejectionCodes = new Set(['provider_request_invalid', 'provider_proof_rejected', 'provider_account_mismatch', 'payment_conflict'])
const expiredSession = new Error('Checkout session expired')
const maxRecoveredPurchases = 32
const messages: Record<Resolution, string> = {
  confirmed: 'Покупка подтверждена.',
  rejected: 'Сервер отклонил квитанцию. Сверь покупки с площадкой.',
}

export type CrystalCheckout = {
  offers: readonly CrystalOffer[]
  online: boolean
  loaded: boolean
  busy: boolean
  pending: boolean
  canRecover: boolean
  message: string
  load: () => Promise<void>
  start: (sku: string) => Promise<void>
  recover: () => Promise<void>
}

export function useCrystalCheckout({ adapter, provider, owner, online, isCurrentSession, api, refresh }: {
  adapter: PaymentsAdapter
  provider: string
  owner?: string
  online: boolean
  isCurrentSession: () => boolean
  api: API
  refresh: () => Promise<void>
}): CrystalCheckout | undefined {
  const flow = useMemo<Flow>(() => ({ resolved: new Map() }), [owner, adapter, provider])
  const activeFlow = useRef(flow)
  activeFlow.current = flow
  useEffect(() => () => flow.inFlight?.abort(), [flow])
  const [view, setView] = useState<{ flow: Flow; message: string }>()

  if (adapter.kind !== 'provider' || !owner || typeof adapter.recover !== 'function' || adapter.available?.() === false) return undefined
  const current = (signal: AbortSignal) => !signal.aborted && activeFlow.current === flow && isCurrentSession()
  const update = (message: string) => setView({ flow, message })
  const run = async (task: (signal: AbortSignal) => Promise<string | void>, failure: (error: unknown) => string) => {
    if (!online || flow.inFlight || !isCurrentSession()) return
    const request = new AbortController()
    flow.inFlight = request
    update('')
    let message = ''
    try {
      message = (await task(request.signal)) ?? ''
    } catch (error) {
      message = failure(error)
    } finally {
      flow.inFlight = undefined
      if (current(request.signal)) update(message)
    }
  }

  const load = async () => {
    if (flow.catalog) return
    await run(async signal => {
      const query = new URLSearchParams({ provider })
      const result = readCheckoutOffers(await api<unknown>(`/api/payments/offers?${query}`, { signal }))
      if (current(signal)) flow.catalog = result
    }, () => 'Пополнение кристаллов недоступно. Можно проверить снова.')
  }

  const confirm = async (signal: AbortSignal, pending: Pending): Promise<Resolution | undefined> => {
    if (!pending.credited) {
      try {
        await api('/api/payments/confirm', { ...providerRequest(provider, pending.proof), signal })
      } catch (error) {
        if (!current(signal)) return
        const failure = error as { status?: number; code?: string } | null
        if (failure?.code && proofRejectionCodes.has(failure.code)) {
          flow.resolved.set(pending.proof, 'rejected')
          flow.pending = undefined
          return 'rejected'
        }
        if (failure?.status === 401) {
          await refresh().catch(() => undefined)
          throw expiredSession
        }
        throw error
      }
      if (!current(signal)) return
      pending.credited = true
      await refresh()
    }
    if (!current(signal)) return
    await adapter.acknowledge?.(pending.proof)
    if (!current(signal)) return
    flow.resolved.set(pending.proof, 'confirmed')
    flow.pending = undefined
    return 'confirmed'
  }

  const confirmProof = (signal: AbortSignal, proof: string) => {
    const pending = { proof, credited: false }
    flow.pending = pending
    return confirm(signal, pending)
  }

  const recoverFromHost = async (signal: AbortSignal, customerRef: string) => {
    const result = await adapter.recover(customerRef)
    if (!current(signal)) return
    const entries = result === null ? [] : typeof result === 'string' ? [result] : result
    if (!Array.isArray(entries) || entries.length > maxRecoveredPurchases) {
      throw new Error('Invalid recovery response from payment host')
    }
    const proofs = new Set(entries.map(checkedProof))
    for (const proof of flow.resolved.keys()) {
      if (!proofs.has(proof)) flow.resolved.delete(proof)
    }
    let resolution: Resolution | undefined
    for (const proof of proofs) {
      if (!current(signal)) return
      if (flow.resolved.has(proof)) continue
      const next = await confirmProof(signal, proof)
      if (next === 'confirmed' || !resolution) resolution = next
    }
    return resolution
  }

  const paymentFailure = (error: unknown) => {
    if (error === expiredSession) return 'Сессия истекла. Войди снова, чтобы восстановить покупку.'
    if (flow.pending?.credited) return 'Сервер подтвердил покупку. Повтори завершение на площадке.'
    if (flow.pending) return 'Подтверждение покупки не получено. Проверь результат перед новой покупкой.'
    return 'Не удалось сверить покупки на площадке. Проверь результат перед новой покупкой.'
  }

  const start = (sku: string) => run(async signal => {
    const catalog = flow.catalog
    if (!catalog || flow.pending || !catalog.offers.some(offer => offer.sku === sku)) return
    const recovered = await recoverFromHost(signal, catalog.customerRef)
    if (recovered) return messages[recovered]
    if (!current(signal)) return
    const proof = await adapter.checkout({ sku, customerRef: catalog.customerRef })
    if (proof === null || !current(signal)) return
    const resolution = await confirmProof(signal, checkedProof(proof))
    if (resolution) return messages[resolution]
  }, paymentFailure)

  const recover = () => run(async signal => {
    const catalog = flow.catalog
    if (!catalog) return
    const retried = flow.pending && await confirm(signal, flow.pending)
    if (!current(signal)) return
    const recovered = await recoverFromHost(signal, catalog.customerRef)
    if (recovered) return messages[recovered]
    if (retried) return messages[retried]
    if (Array.from(flow.resolved.values()).includes('rejected')) return messages.rejected
    return 'Нет покупок, которые ждут подтверждения.'
  }, paymentFailure)

  return {
    offers: flow.catalog?.offers ?? [],
    online,
    loaded: !!flow.catalog,
    busy: !!flow.inFlight,
    pending: !!flow.pending,
    canRecover: !!flow.catalog,
    message: view?.flow === flow ? view.message : '',
    load,
    start,
    recover,
  }
}
