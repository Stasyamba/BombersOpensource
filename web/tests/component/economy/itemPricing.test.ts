import { describe, expect, it } from 'vitest'
import { nextItemPrice } from '../../../src/itemPricing'

describe('permanent item price quotes', () => {
  it('preserves the paid progression after the introductory dynamite purchase', () => {
    const item = { price_gold: 25, second_use_price_gold: 500, price_multiplier: 5 }
    expect([0, 1, 2, 3, 4].map(uses => nextItemPrice(item, uses))).toEqual([25, 500, 2500, 12500, 62500])
  })
  it('shows the large first-to-second medkit step without silently discounting upgrades', () => {
    const item = { price_gold: 10, second_use_price_gold: 400, price_multiplier: 5 }
    expect([0, 1, 2, 3, 4].map(uses => nextItemPrice(item, uses))).toEqual([10, 400, 2000, 10000, 50000])
  })
  it('keeps archived catalog quotes when the separate second-use price is absent', () => {
    expect(nextItemPrice({ price_gold: 100, price_multiplier: 5 }, 0)).toBe(100)
    expect(nextItemPrice({ price_gold: 100, price_multiplier: 5 }, 1)).toBe(500)
    expect(nextItemPrice({ price_gold: 100, price_multiplier: 5 }, 2)).toBe(2500)
  })
})
