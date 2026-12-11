export type CrystalOffer = { sku: string; label: string }
export type CheckoutOffers = { customerRef: string; offers: CrystalOffer[] }

function record(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

export function readCheckoutOffers(value: unknown): CheckoutOffers {
  if (!record(value) || typeof value.customer_ref !== 'string' ||
      !/^[A-Za-z0-9_-]{43}$/.test(value.customer_ref) || !Array.isArray(value.offers)) {
    throw new Error('Invalid checkout catalog')
  }
  const skus = new Set<string>()
  const offers = value.offers.map((offer: unknown) => {
    if (!record(offer) || typeof offer.sku !== 'string' || !offer.sku.trim() || skus.has(offer.sku) ||
        typeof offer.label !== 'string' || !offer.label.trim()) {
      throw new Error('Invalid checkout offer')
    }
    skus.add(offer.sku)
    return { sku: offer.sku, label: offer.label }
  })
  return { customerRef: value.customer_ref, offers }
}

export function checkedProof(proof: unknown): string {
  if (typeof proof !== 'string' || !proof.trim()) throw new Error('Invalid provider proof')
  return proof
}

export function providerRequest(provider: string, proof: string): RequestInit {
  return { method: 'POST', body: JSON.stringify({ provider, proof: checkedProof(proof) }) }
}
