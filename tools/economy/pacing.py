#!/usr/bin/env python3
"""Deterministic opportunity timelines; not telemetry or a retention prediction."""
import argparse
import hashlib
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
POLICIES = ('items_first', 'zombie_first', 'save_only')
SCENARIOS = (
    dict(id='baseline', alive=180, round=180, ranks=[1, 2, 3, 4], loot=0),
    dict(id='baseline_loot', alive=180, round=180, ranks=[1, 2, 3, 4], loot=1),
    dict(id='short', alive=120, round=120, ranks=[1, 2, 3, 4], loot=0),
    dict(id='long', alive=300, round=300, ranks=[1, 2, 3, 4], loot=0),
    dict(id='early_death', alive=30, round=180, ranks=[2, 3, 4], loot=0),
    dict(id='always_fourth', alive=30, round=180, ranks=[4], loot=0),
    dict(id='canceled_fifth', alive=180, round=180, ranks=[1, 2, 3, 4], loot=0, cancel_every=5),
)


class Energy:
    """Mirror units/anchor semantics, including level floor resetting the anchor."""
    def __init__(self, initial, cap=40, interval=60):
        self.units, self.cap, self.interval = initial, cap, interval
        self.anchor = None if initial >= cap else 0

    def materialize(self, at):
        if self.anchor is None:
            return
        gained = (at - self.anchor) // self.interval
        self.units = min(self.cap, self.units + gained)
        self.anchor = None if self.units >= self.cap else self.anchor + gained * self.interval

    def admit(self, at, cost=3):
        self.materialize(at)
        wait = 0
        if self.units < cost:
            wait = self.anchor + (cost - self.units) * self.interval - at
            at += wait
            self.materialize(at)
        return at, wait

    def start(self, at, cost=3):
        self.materialize(at)
        assert self.units >= cost
        self.units -= cost
        if self.anchor is None:
            self.anchor = at

    def credit(self, at, amount=0, floor=0):
        self.materialize(at)
        self.units = max(self.units + amount, floor)
        if self.units >= self.cap:
            self.anchor = None


def simulate(catalog, scenario, policy, overhead_seconds=30, max_matches=1000):
    assert policy in POLICIES
    assert 0 <= scenario['alive'] <= scenario['round']
    starter = catalog['starter_profile']
    wallet, xp, level = starter['gold'], starter['experience'], starter['level']
    energy = Energy(starter['energy'])
    offers = [dict(code=i['code'], name=i['name'], kind='item', price=i['price_gold'], required=i['required_level']) for i in catalog['items']]
    offers += [dict(code=c['code'], name=c['name'], kind='hero', price=c['price_gold'], required=c['required_level']) for c in catalog['characters'] if not c['starter_owned']]
    owned, seen, events, checkpoints = set(), set(), [], []
    carry = combat = active = elapsed = idle = quick = 0
    first_kit = None
    interval = catalog['economy']['survival_gold_interval_seconds']
    placement = [catalog['match_rewards'][key] for key in ('winner', 'second', 'third', 'fourth')]

    def event(kind, code, name, match):
        key = (kind, code)
        if key in seen:
            return
        seen.add(key)
        events.append(dict(kind=kind, code=code, name=name, match=match,
                           combat_seconds=combat, active_seconds=active, elapsed_seconds=elapsed,
                           energy_wait_seconds=idle, gold=wallet, level=level))

    for match in range(1, max_matches + 1):
        # Admission needs energy before queue/countdown; debit occurs at start.
        elapsed, wait = energy.admit(elapsed)
        idle += wait
        elapsed += overhead_seconds
        active += overhead_seconds
        energy.start(elapsed)
        elapsed += scenario['round']
        active += scenario['round']
        combat += scenario['alive']
        canceled = bool(scenario.get('cancel_every') and match % scenario['cancel_every'] == 0)
        # All participants wait until result; early spectator exit/reordered commits
        # are deliberately outside this model, not treated as instant payouts.
        wallet += scenario['loot']
        if canceled:
            energy.credit(elapsed, amount=3)
        else:
            paid, remainder = divmod(carry + scenario['alive'], interval)
            carry = remainder if catalog['economy'].get('survival_gold_carry_enabled') else 0
            wallet += paid
            xp += placement[scenario['ranks'][(match - 1) % len(scenario['ranks'])] - 1]
            quick += 1
            for reward in catalog['levels']:
                if level < reward['number'] and xp >= reward['required_xp']:
                    level = reward['number']
                    wallet += reward['reward_gold']
                    energy.credit(elapsed, floor=reward['minimum_energy'])
                    event('level', str(level), f'Уровень {level}', match)
        for offer in offers:
            if offer['required'] <= level:
                if offer['required'] > starter['level']:
                    event('access', offer['code'], offer['name'], match)
                if offer['code'] not in owned and wallet >= offer['price']:
                    event('affordable', offer['code'], offer['name'], match)
        for location in catalog['locations']:
            if starter['level'] < location['required_level'] <= level:
                event('access', location['code'], location['name'], match)
        if quick >= catalog['economy']['quick_reward_matches']:
            event('cosmetic_opportunity', 'first-color', 'Кристалл на смену цвета', match)
        if policy != 'save_only':
            unowned = [o for o in offers if o['code'] not in owned]
            unowned.sort(key=lambda o: (o['kind'] != ('item' if policy == 'items_first' else 'hero'), o['price'], o['code']))
            # Save strictly for the first target; do not spend its reserve on others.
            for offer in unowned:
                if level < offer['required'] or wallet < offer['price']:
                    break
                wallet -= offer['price']
                owned.add(offer['code'])
                event('owned', offer['code'], offer['name'], match)
            if len(owned) == len(offers) and first_kit is None:
                first_kit = dict(match=match, combat_seconds=combat, active_seconds=active,
                                 elapsed_seconds=elapsed, energy_wait_seconds=idle)
        if match in (1, 5, 10, 20, 50, 100):
            energy.materialize(elapsed)
            checkpoints.append(dict(match=match, gold=wallet, xp=xp, level=level, energy=energy.units,
                                    combat_seconds=combat, active_seconds=active, elapsed_seconds=elapsed))
        all_available = all(('affordable', o['code']) in seen for o in offers)
        if quick >= 100 and (first_kit or (policy == 'save_only' and all_available and level >= 4)):
            break
    meaningful = [e for e in events if e['kind'] in ('owned', 'cosmetic_opportunity') or (e['kind'] == 'access' and e['code'] in [l['code'] for l in catalog['locations']])]
    previous = dict(combat_seconds=0, active_seconds=0, elapsed_seconds=0)
    for e in meaningful:
        e['gap_combat_seconds'] = e['combat_seconds'] - previous['combat_seconds']
        e['gap_active_seconds'] = e['active_seconds'] - previous['active_seconds']
        e['gap_elapsed_seconds'] = e['elapsed_seconds'] - previous['elapsed_seconds']
        previous = e
    return dict(scenario=scenario, policy=policy, overhead_seconds=overhead_seconds, events=events,
                checkpoints=checkpoints, first_kit=first_kit, modeled_matches=match,
                last_event_tail_active_seconds=active - previous['active_seconds'],
                stop='targets_reached' if match < max_matches else 'horizon',
                first_experience='not_modelled_requires_player_events')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--catalog', type=Path, default=ROOT/'content/releases/content-05.json')
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--overhead-seconds', type=int, default=30)
    args = parser.parse_args()
    if args.overhead_seconds < 0:
        parser.error('overhead must be nonnegative')
    raw = args.catalog.read_bytes()
    catalog = json.loads(raw)
    report = dict(catalog=catalog['id'], catalog_sha256=hashlib.sha256(raw).hexdigest(),
                  assumptions=[
                      'Synthetic deterministic scenarios, not measured player percentiles or a retention prediction.',
                      'All quick matches; four players; fixed rank cycles, alive time, round time and loot.',
                      'Purchase policies are counterfactual player choices, not changes to the game.',
                      'First uses only, no additional charges, exchanges or crystal spending; cosmetic award is opportunity only.',
                      'Alive combat includes life in canceled matches; those add no time gold or XP and refund energy.',
                      'Wait for each full result before requeue; immediate settlement; no overlapping or reordered results.',
                      'Active time = round incl spectators + supplied post-admission queue/countdown overhead; excludes energy wait.',
                      'Energy must be available before admission; cost committed after queue/countdown at battle start. No pre-admission menu time.',
                      'Elapsed = continuous play opportunity incl exact energy waits, not predicted real-life calendar duration.',
                      'Energy 40 cap, 3 entry, 1 per 60s from server/internal/energy/rules.go; level floors from catalog.',
                      'Available starter heroes/items/fields are not new unlocks; first experience/use is unknown.',
                      'Affordability uses the policy wallet before purchases; separate offers are not jointly affordable.',
                      'No acquisition guarantee: purchases are voluntary. After all finite content, progression can repeat without novelty.',
                  ], runs=[simulate(catalog, scenario, policy, args.overhead_seconds) for scenario in SCENARIOS for policy in POLICIES])
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_text(json.dumps(report, ensure_ascii=False, indent=2)+'\n')
    print(f'{len(report["runs"])} timelines written to {args.output}')


if __name__ == '__main__':
    main()
