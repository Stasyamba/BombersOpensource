#!/usr/bin/env python3
"""Deterministic MVP balance scenarios; not observed player statistics."""
import argparse
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


def model(catalog):
    items = catalog['items']
    zombie = next(character for character in catalog['characters'] if character['code'] == 'zombie')
    prices = {
        item['code']: [item['price_gold']] + [
            item.get('second_use_price_gold', item['price_gold'] * item['price_multiplier'])
            * item['price_multiplier'] ** (owned - 1)
            for owned in range(1, item['max_uses_per_match'])]
        for item in items
    }
    target = zombie['price_gold'] + sum(price[0] for price in prices.values())
    full = zombie['price_gold'] + sum(sum(price) for price in prices.values())
    interval = catalog['economy']['survival_gold_interval_seconds']
    outcomes = catalog['match_rewards']
    xp_cycle = [outcomes[key] for key in ['winner', 'second', 'third', 'fourth']]
    scenarios = []
    for alive_seconds in [120, 180, 240, 300]:
        for loot in [0, 1]:
            gold = xp = matches = remainder_seconds = 0
            level = catalog['starter_profile']['level']
            while gold < target or level < zombie['required_level']:
                elapsed = alive_seconds + remainder_seconds
                gold += elapsed // interval + loot
                remainder_seconds = elapsed % interval if catalog['economy'].get('survival_gold_carry_enabled', False) else 0
                xp += xp_cycle[matches % len(xp_cycle)]
                for next_level in catalog['levels']:
                    if next_level['number'] > level and xp >= next_level['required_xp']:
                        gold += next_level['reward_gold']
                        level = next_level['number']
                matches += 1
                if matches > 100_000:
                    raise ValueError('Target cannot be reached in the bounded model')
            scenarios.append({'alive_seconds_per_match': alive_seconds, 'loot_gold_per_match': loot,
                              'matches': matches, 'combat_hours': round(matches * alive_seconds / 3600, 2),
                              'gold': gold, 'level': level})
    return {'catalog': catalog['id'], 'assumptions': [
        'Ordinary completed matches with placements cycling 1, 2, 3, 4.',
        '2 to 5 minutes alive per match, 0 to 1 picked-up gold per match.',
        'No waiting, menus, spectator time or energy-regeneration wait in combat hours.',
        'Eligible alive-time remainder carries into the next ordinary result when enabled by the release.',
        'No crystal exchange, extra purchases or one-time milestone currency converted to gold.',
        'A deterministic balance example, not telemetry, a player median or a guaranteed pace.',
    ], 'first_kit_gold': target, 'all_current_caps_gold': full, 'item_prices_gold': prices,
        'scenarios': scenarios}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--catalog', type=Path, default=ROOT/'content/releases/content-05.json')
    parser.add_argument('--output', type=Path)
    parser.add_argument('--check', action='store_true', help='Check the accepted initial D-54 table and scenario band')
    args = parser.parse_args()
    catalog = json.loads(args.catalog.read_text())
    report = model(catalog)
    if args.check:
        assert report['first_kit_gold'] == 350, 'First kit changed; update the accepted balance deliberately'
        assert report['all_current_caps_gold'] == 247850, 'Full progression curve changed'
        assert all(1 <= scenario['combat_hours'] <= 2 for scenario in report['scenarios']), 'Model left the accepted short first-kit band'
        assert catalog['starter_profile']['gold'] == catalog['starter_profile']['crystals'] == 0
        assert catalog['starter_profile'].get('premium', 0) == 0
        assert catalog['economy'] == {'survival_gold_interval_seconds': 20, 'quick_reward_matches': 100, 'quick_reward_crystals': 1, 'survival_gold_carry_enabled': True}
        report['accepted_table_check'] = 'PASS'
    rendered = json.dumps(report, ensure_ascii=False, indent=2)+'\n'
    if args.output:
        args.output.parent.mkdir(parents=True, exist_ok=True)
        args.output.write_text(rendered)
        print(f'Balance model: {report["first_kit_gold"]} gold first kit, {report["all_current_caps_gold"]} gold full caps; {args.output}')
    else:
        print(rendered, end='')


if __name__ == '__main__':
    main()
