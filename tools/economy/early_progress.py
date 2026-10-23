#!/usr/bin/env python3
"""Offline early-price and energy proposals; synthetic schedules, never telemetry."""
import argparse
import copy
import hashlib
import heapq
import importlib.util
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location('pacing_model', ROOT / 'tools/economy/pacing.py')
PACING = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(PACING)

FIRST_INTRO = {'small-medkit': 10, 'dynamite': 20, 'smoke': 20,
               'mine': 25, 'medium-medkit': 30, 'chameleon': 60}
FIRST_FAST = {'small-medkit': 10, 'dynamite': 25, 'smoke': 30,
              'mine': 40, 'medium-medkit': 50, 'chameleon': 75}
SCENARIOS = tuple(s for s in PACING.SCENARIOS if s['id'] in ('baseline', 'early_death', 'always_fourth'))


def scheme(source, code):
    catalog = copy.deepcopy(source)
    if code in ('intro_tier', 'rebased_x5'):
        for item in catalog['items']:
            item['price_gold'] = FIRST_INTRO[item['code']]
    if code == 'fast_access':
        for item in catalog['items']:
            item['price_gold'] = FIRST_FAST[item['code']]
        for hero in catalog['characters']:
            if hero['code'] == 'zombie':
                hero['price_gold'] = 120
        for level, required in ((2, 30), (3, 60), (4, 120)):
            catalog['levels'][level - 1]['required_xp'] = required
    return catalog


def price_schedule(source, catalog, code):
    previous = {item['code']: item for item in source['items']}
    result = {}
    for item in catalog['items']:
        old = previous[item['code']]
        prices = []
        for owned in range(item['max_uses_per_match']):
            if owned == 0:
                prices.append(item['price_gold'])
            elif code == 'rebased_x5' or code == 'current':
                prices.append(item['price_gold'] * item['price_multiplier'] ** owned)
            else:
                # Proposal: use one discounted first tier, then retain each
                # exact content-04 price from the second use onward.
                prices.append(old['price_gold'] * old['price_multiplier'] ** owned)
        result[item['code']] = prices
    zombie = next(hero['price_gold'] for hero in catalog['characters'] if hero['code'] == 'zombie')
    return {'items': result, 'zombie_gold': zombie,
            'first_kit_gold': zombie + sum(prices[0] for prices in result.values()),
            'full_caps_gold': zombie + sum(sum(prices) for prices in result.values())}


def simulate(catalog, scenario, regen_seconds, purchase_policy_start_match=0, max_matches=1000):
    energy = PACING.Energy(catalog['starter_profile']['energy'], cap=40, interval=regen_seconds)
    wallet = catalog['starter_profile']['gold']
    xp = 0
    level = 1
    carry = quick = combat = active = elapsed = energy_wait = 0
    first_affordable = first_energy_gate = first_purchase = first_kit = after_five = None
    owned = set()
    events = []
    item_offers = sorted((item for item in catalog['items']), key=lambda item: (item['price_gold'], item['code']))
    hero = next(hero for hero in catalog['characters'] if hero['code'] == 'zombie')
    targets = [(item['code'], item['name'], item['price_gold'], item['required_level']) for item in item_offers]
    targets.append((hero['code'], hero['name'], hero['price_gold'], hero['required_level']))
    interval = catalog['economy']['survival_gold_interval_seconds']
    xp_by_rank = [catalog['match_rewards'][name] for name in ('winner', 'second', 'third', 'fourth')]

    def event(kind, code, match, **values):
        record = {'kind': kind, 'code': code, 'match': match, 'combat_seconds': combat,
                  'active_seconds': active, 'elapsed_seconds': elapsed,
                  'energy_wait_seconds': energy_wait, 'gold_after': wallet, 'level': level, **values}
        events.append(record)
        return record

    for match in range(1, max_matches + 1):
        elapsed, wait = energy.admit(elapsed)
        energy_wait += wait
        if wait and first_energy_gate is None:
            first_energy_gate = event('energy_gate', 'entry', match, wait_seconds=wait)
        elapsed += 30  # Same fixed queue/countdown overhead as pacing.py.
        active += 30
        energy.start(elapsed)
        elapsed += scenario['round']
        active += scenario['round']
        combat += scenario['alive']
        wallet += scenario.get('loot', 0)
        paid, carry = divmod(carry + scenario['alive'], interval)
        wallet += paid
        xp += xp_by_rank[scenario['ranks'][(match - 1) % len(scenario['ranks'])] - 1]
        quick += 1
        for reward in catalog['levels']:
            if level < reward['number'] and xp >= reward['required_xp']:
                level = reward['number']
                wallet += reward['reward_gold']
                energy.credit(elapsed, floor=reward['minimum_energy'])
                event('level', str(level), match, xp=xp)
                if level == hero['required_level']:
                    event('access', hero['code'], match)
                if level == 4:
                    event('access', 'castle', match)
        available = [price for _, _, price, required in targets if required <= level]
        if first_affordable is None and wallet >= min(available):
            first_affordable = event('first_affordable', 'item', match)
        before_purchases = wallet
        if match >= purchase_policy_start_match:
            for code, name, price, required in targets:
                if code in owned:
                    continue
                if level < required or wallet < price:
                    break
                wallet -= price
                owned.add(code)
                bought = event('owned', code, match, price_gold=price, name=name)
                if first_purchase is None:
                    first_purchase = bought
            if len(owned) == len(targets) and first_kit is None:
                first_kit = event('first_kit', 'zombie_plus_six_items', match)
        if match == 5:
            energy.materialize(elapsed)
            after_five = {'wallet_before_this_match_purchases': before_purchases,
                          'wallet_after_purchases': wallet, 'xp': xp, 'level': level,
                          'energy_units': energy.units, 'owned': sorted(owned)}
        if quick == 100:
            event('cosmetic_opportunity', 'first_color', match)
        if first_kit and quick >= 100:
            break

    owned_events = [e for e in events if e['kind'] == 'owned']
    for index, entry in enumerate(owned_events):
        before = owned_events[index - 1] if index else {'combat_seconds': 0, 'active_seconds': 0, 'elapsed_seconds': 0}
        entry['gap_combat_seconds'] = entry['combat_seconds'] - before['combat_seconds']
        entry['gap_active_seconds'] = entry['active_seconds'] - before['active_seconds']
        entry['gap_elapsed_seconds'] = entry['elapsed_seconds'] - before['elapsed_seconds']
    return {'scenario': scenario['id'], 'regen_seconds': regen_seconds, 'purchase_policy_start_match': purchase_policy_start_match,
            'first_affordable': first_affordable, 'first_purchase': first_purchase,
            'first_energy_gate': first_energy_gate, 'first_kit': first_kit,
            'after_five': after_five, 'events': events, 'modeled_matches': match}


def simulate_early_exit(catalog, scenario, regen_seconds, purchase_policy_start_match=5, max_matches=1000):
    """Optimistic requeue at death; prior match rewards settle at its full round end.

    This is a counterfactual scheduling bound, not evidence that live matchmaking
    always admits overlapping participations or settles every result instantly.
    """
    assert scenario['alive'] <= scenario['round']
    energy = PACING.Energy(catalog['starter_profile']['energy'], cap=40, interval=regen_seconds)
    wallet = catalog['starter_profile']['gold']
    xp = level = carry = quick = combat = active = elapsed = energy_wait = 0
    level = catalog['starter_profile']['level']
    items = sorted(catalog['items'], key=lambda item: (item['price_gold'], item['code']))
    hero = next(hero for hero in catalog['characters'] if hero['code'] == 'zombie')
    offers = [(item['code'], item['price_gold'], item['required_level']) for item in items]
    offers.append((hero['code'], hero['price_gold'], hero['required_level']))
    owned, pending, events = set(), [], []
    first_affordable = first_purchase = first_kit = first_energy_gate = after_five = None
    interval = catalog['economy']['survival_gold_interval_seconds']
    xp_by_rank = [catalog['match_rewards'][name] for name in ('winner', 'second', 'third', 'fourth')]

    def event(kind, code, match, **extra):
        record = {'kind': kind, 'code': code, 'match': match, 'combat_seconds': combat,
                  'active_seconds': active, 'elapsed_seconds': elapsed,
                  'energy_wait_seconds': energy_wait, 'gold_after': wallet, 'level': level, **extra}
        events.append(record)
        return record

    def settle_until(target, phase='idle'):
        nonlocal elapsed, active, combat, energy_wait, wallet, xp, level, carry, quick, first_affordable

        def advance(to):
            nonlocal elapsed, active, combat, energy_wait
            delta = to - elapsed
            assert delta >= 0
            if phase in ('overhead', 'combat'):
                active += delta
            if phase == 'combat':
                combat += delta
            if phase == 'energy_wait':
                energy_wait += delta
            energy.materialize(to)
            elapsed = to

        while pending and pending[0][0] <= target:
            due, settled_match, rank = heapq.heappop(pending)
            advance(due)
            earned, carry = divmod(carry + scenario['alive'], interval)
            wallet += earned + scenario.get('loot', 0)
            xp += xp_by_rank[rank - 1]
            quick += 1
            for reward in catalog['levels']:
                if level < reward['number'] and xp >= reward['required_xp']:
                    level = reward['number']
                    wallet += reward['reward_gold']
                    energy.credit(due, floor=reward['minimum_energy'])
                    event('level', str(level), settled_match, xp=xp)
                    if level == hero['required_level']:
                        event('access', hero['code'], settled_match)
                    if level == 4:
                        event('access', 'castle', settled_match)
            if first_affordable is None and wallet >= min(price for _, price, required in offers if required <= level):
                first_affordable = event('first_affordable', 'item', settled_match)
            if quick == 100:
                event('cosmetic_opportunity', 'first_color', settled_match)
        advance(target)

    def purchase_at_boundary(match):
        nonlocal wallet, first_purchase, first_kit
        if match < purchase_policy_start_match:
            return
        for code, price, required in offers:
            if code in owned:
                continue
            if level < required or wallet < price:
                break
            wallet -= price
            owned.add(code)
            bought = event('owned', code, match, price_gold=price)
            if first_purchase is None:
                first_purchase = bought
        if len(owned) == len(offers) and first_kit is None:
            first_kit = event('first_kit', 'zombie_plus_six_items', match)

    for match in range(1, max_matches + 1):
        settle_until(elapsed)
        purchase_at_boundary(match - 1)
        if first_kit:
            break
        while energy.units < 3:
            refill_at = energy.anchor + (3 - energy.units) * regen_seconds
            next_at = min(refill_at, pending[0][0] if pending else refill_at)
            if first_energy_gate is None:
                first_energy_gate = event('energy_gate', 'entry', match, wait_seconds=next_at - elapsed)
            settle_until(next_at, 'energy_wait')
            purchase_at_boundary(match - 1)
            if first_kit:
                break
        if first_kit:
            break
        admission = elapsed
        settle_until(admission + 30, 'overhead')
        energy.start(elapsed)
        started = elapsed
        settle_until(started + scenario['alive'], 'combat')
        heapq.heappush(pending, (started + scenario['round'], match,
                                 scenario['ranks'][(match - 1) % len(scenario['ranks'])]))
        settle_until(elapsed)
        purchase_at_boundary(match)
        if match == 5:
            after_five = {'settled_quick_matches': quick, 'wallet_after_purchases': wallet,
                          'xp': xp, 'level': level, 'owned': sorted(owned)}
        if first_kit:
            break
    else:
        match = max_matches
    return {'scenario': scenario['id'], 'regen_seconds': regen_seconds,
            'purchase_policy_start_match': purchase_policy_start_match, 'mode': 'early_exit_pending_results',
            'first_affordable': first_affordable, 'first_purchase': first_purchase,
            'first_energy_gate': first_energy_gate, 'first_kit': first_kit,
            'after_five': after_five, 'events': events, 'modeled_matches': match,
            'pending_results_at_stop': len(pending)}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--catalog', type=Path, default=ROOT / 'content/releases/content-04.json')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    raw = args.catalog.read_bytes()
    source = json.loads(raw)
    schemes = {code: scheme(source, code) for code in ('current', 'intro_tier', 'rebased_x5', 'fast_access')}
    report = {'source_catalog': source['id'], 'source_sha256': hashlib.sha256(raw).hexdigest(),
              'status': 'proposal_only_not_accepted',
              'assumptions': ['Synthetic deterministic opportunity timelines, not player telemetry or a retention estimate.',
                              'No map gold, 30s queue/countdown overhead, ordinary quick matches only.',
                              'Purchases follow the cheapest-first item path, then Zombie; no second uses are bought.',
                              'The shop is always available; purchase_policy_start_match=5 is a voluntary player-policy sensitivity, not a runtime shop gate.',
                              'No crystals exchanged or spent, no starter gifts or fixed participation grants.'],
              'run_modes': {
                  'runs': 'Wait for every full result before requeue; active time includes full rounds and 30s overhead; elapsed also includes exact energy admission waits.',
                  'early_exit_runs': 'Optimistic requeue after normal death at alive30s; older results settle at full round180s through a pending heap; purchases only between battles. Active time includes 30s overhead and alive time, not spectator time; elapsed also includes energy waits.',
              },
              'schemes': {}, 'runs': [], 'early_exit_runs': []}
    for code, catalog in schemes.items():
        report['schemes'][code] = {'price_schedule': price_schedule(source, catalog, code),
                                   'level_thresholds': [x['required_xp'] for x in catalog['levels']],
                                   'level_gold': [x['reward_gold'] for x in catalog['levels']]}
        for scenario in SCENARIOS:
            for regen in ((600, 120, 60) if code == 'fast_access' else (600,)):
                for gate in (0, 5):
                    report['runs'].append({'scheme': code, **simulate(catalog, scenario, regen, gate)})
                if code == 'fast_access' and scenario['alive'] < scenario['round']:
                    report['early_exit_runs'].append({'scheme': code, **simulate_early_exit(catalog, scenario, regen)})
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_text(json.dumps(report, ensure_ascii=False, indent=2) + '\n')
    print(f'{len(report["runs"])} proposal timelines written to {args.output}')


if __name__ == '__main__':
    main()
