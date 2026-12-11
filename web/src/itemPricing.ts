export type ItemPricing = {
  price_gold: number
  price_multiplier: number
  second_use_price_gold?: number
  uses_per_tier?: number
}

/** The first use can have an introductory price; later uses follow the regular curve. */
export function nextItemPrice(item: ItemPricing, ownedUses: number): number {
  if (ownedUses === 0) return item.price_gold
  const second = item.second_use_price_gold || item.price_gold * item.price_multiplier
  return second * item.price_multiplier ** (ownedUses - 1)
}

export function itemCombatUses(item: Pick<ItemPricing, 'uses_per_tier'>, tiers: number): number {
  return tiers * (item.uses_per_tier ?? 1)
}
