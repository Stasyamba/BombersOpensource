import { QuickEntryButton } from './quickplay/QuickEntry'
import type { EnergyRecovery } from './ui/original/energy'
import { participantName } from './ui/participantName'
import { useEffect, useRef, type ReactNode } from 'react'
import './ui/original/results.css'
import { type Catalog, type ContentProfile } from './PlayableContent'
import { HeroLayers } from './ui/original/HeroLayers'
import { arenaLabel } from './ui/original/locations'

export type Level = { number: number; required_xp: number; reward_gold: number; minimum_energy: number }
export type ProfileProgress = { next_level: number | null; experience_to_next_level: number; max_listed_level: number }
export type ResultProfile = ContentProfile & { energy_recovery?: EnergyRecovery; experience: number; energy: number; ready: boolean; progress?: ProfileProgress }
export type ResultParticipant = {
  nickname: string; bot_type?: string; character_code?: string | null; own: boolean; outcome: string | null;
  place_from: number | null; place_to: number | null; xp: number; gold: number;
  resources?: { kind: string; amount: number }[];
  color_code?: string | null; gold_loot?: number; gold_survival?: number; gold_total?: number; alive_combat_us?: number; milestone_crystals?: number;
  survival_carry_us_before?: number; survival_carry_us_after?: number;
}
export type SavedResult = {
  match_id: string; state: string; outcome: string; place_from: number; place_to: number; xp: number; gold: number;
  ended_at?: string; arena_code?: string | null; participants?: ResultParticipant[];
  entry_energy?: number; energy_refunded?: number;
  level_awards?: { level: number; gold?: number; minimum_energy?: number }[];
  gold_loot?: number; gold_survival?: number; gold_total?: number; alive_combat_us?: number; milestone_crystals?: number;
  survival_carry_us_before?: number; survival_carry_us_after?: number;
}

export function resultTitle(result: Pick<SavedResult, 'state' | 'outcome' | 'place_from' | 'place_to'>): string {
  if (result.state === 'canceled') return 'Матч отменён'
  if (result.outcome === 'simultaneous_final_defeat') return 'Никто не выжил'
  if (result.outcome === 'technical_defeat') return 'Техническое поражение'
  if (result.outcome === 'voluntary_leave') return 'Добровольный выход'
  return result.place_from === 1 && result.place_to === 1 ? 'Победа' : 'Поражение'
}

export function SurvivalCarryDetails({ result }: { result: Pick<SavedResult, 'state' | 'survival_carry_us_before' | 'survival_carry_us_after'> & { outcome?: string } }) {
  const carryBefore = result.survival_carry_us_before ?? 0
  const carryAfter = result.survival_carry_us_after ?? 0
  const eligible = result.state === 'finished' && ['ordinary', 'simultaneous_final_defeat'].includes(result.outcome ?? '')
  const seconds = (microseconds: number) => (microseconds / 1_000_000).toLocaleString('ru-RU', { maximumFractionDigits: 1 })
  if (carryBefore === 0 && carryAfter === 0) return null
  return <p data-survival-carry>{eligible ? <>Остаток до расчёта: {seconds(carryBefore)} с. На следующие бои перенесено: {seconds(carryAfter)} с.</> : <>Остаток времени сохранён: {seconds(carryAfter)} с. Этот бой его не пополняет.</>}</p>
}

export function RewardDetails({ result }: { result: SavedResult }) {
  return <><p>Опыт: +{result.xp} · Подобрано золота: {result.gold_loot ?? result.gold}</p>
    {result.gold_survival !== undefined && <p>Золото за время в бою: +{result.gold_survival}{result.alive_combat_us !== undefined && <> · {Math.floor(result.alive_combat_us / 60_000_000)} мин {Math.floor(result.alive_combat_us / 1_000_000) % 60} с</>}</p>}
    <SurvivalCarryDetails result={result} />
    {!!result.milestone_crystals && <p className="milestone-award">100 быстрых матчей: +{result.milestone_crystals} кристалл. Можно сменить цвет героя!</p>}
    {result.state === 'canceled' && <p>Энергия возвращена.{result.energy_refunded != null && <> +{result.energy_refunded}.</>}</p>}</>
}

export function ProfileProgressPanel({ profile, levels = [] }: { profile: ResultProfile; levels?: Level[] }) {
  const current = levels.find(level => level.number === profile.level)
  const next = levels.find(level => level.number === (profile.progress?.next_level ?? profile.level + 1))
  const remaining = next ? Math.max(0, next.required_xp - profile.experience) : profile.progress?.experience_to_next_level
  const maximumKnown = profile.progress?.next_level === null || (levels.length > 0 && !next)
  const minimum = current?.required_xp ?? 0
  const span = next ? Math.max(1, next.required_xp - minimum) : 1
  const gained = next ? Math.min(span, Math.max(0, profile.experience - minimum)) : maximumKnown ? 1 : 0
  return <section className="profile-progress" aria-label="Прогресс профиля">
    <div className="progress-level"><span>Уровень</span><b>{profile.level}</b></div>
    <div className="progress-track">
      <div className="progress-heading"><h2>Опыт</h2><span>{profile.experience} опыта</span></div>
      <progress value={gained} max={span} aria-label={next ? `Прогресс до уровня ${next.number}` : 'Прогресс уровня'} />
      {next && <p>До уровня {next.number}: <b>{remaining} опыта</b></p>}
      {maximumKnown && <p>Все уровни текущего каталога открыты. Опыт продолжает накапливаться.</p>}
      {!next && !maximumKnown && <p>Таблица уровней загружается…</p>}
      {next && <p className="next-level-reward">Награда: +{next.reward_gold} золота · энергия не ниже {next.minimum_energy}</p>}
      <section className="quick-milestone" aria-label="Награда за быстрые матчи"><h3>100 быстрых матчей</h3><progress max={100} value={Math.min(100, profile.quick_matches_completed ?? 0)} aria-label="Завершённые быстрые матчи" /><p>{Math.min(100, profile.quick_matches_completed ?? 0)}/100 · {profile.quick_match_crystal_awarded ? 'Награда получена: 1 кристалл.' : 'Награда: 1 кристалл, один раз.'}</p><details className="milestone-rules"><summary>Как засчитываются матчи</summary><p>Матчи с ботами учитываются. Выход живым, техническое поражение и отмена — нет. После гибели можно выйти из наблюдения.</p></details></section>
    </div>
  </section>
}

function ResourceDetails({ resources }: { resources: ResultParticipant['resources'] }) {
  const labels: Record<string, string> = { 'resource.crystal': 'кристаллов', 'resource.energy': 'энергии' }
  return <>{resources?.filter(resource => resource.kind !== 'resource.gold' && resource.amount !== 0).map(resource => <small key={resource.kind}>+{resource.amount} {labels[resource.kind] ?? 'ресурсов'}</small>)}</>
}

export function ResultsScreen({ result, profile, catalog, quick, inRoom, price, busy, error, onPrepare, onReplay, notifications }: {
  result: SavedResult; profile: ResultProfile; catalog: Catalog | null; quick: boolean; inRoom: boolean; price: number;
  busy: boolean; error: string; onPrepare: () => void; onReplay: () => void; notifications?: ReactNode;
}) {
  const heading = useRef<HTMLHeadingElement>(null)
  useEffect(() => { window.scrollTo(0, 0); heading.current?.focus({ preventScroll: true }) }, [result.match_id])
  const canceled=result.state==='canceled'
  const gold=result.gold_total??(result.gold_loot??result.gold)+(result.gold_survival??0)
  const place=canceled?'Матч отменён':result.place_from===result.place_to?`${result.place_from}-е место`:`${result.place_from}–${result.place_to}-е место`
  return <main className="quick-results menu-polish app-frame" data-result-match={result.match_id}>
   <div className="arena-result-art" aria-hidden="true"><div className="arena-result-rank">{canceled?'—':result.place_from===result.place_to?result.place_from:`${result.place_from}–${result.place_to}`}<small>{canceled?'Матч отменён':'место'}</small></div><span className="quick-hero-art"><HeroLayers character={profile.character_code} colorCode={profile.character_colors?.find(value=>value.character_code===profile.character_code)?.color_code}/></span></div>
   <section className="current-result" aria-label="Итоги матча"><p>{profile.nickname}</p><h1 ref={heading} tabIndex={-1}>{canceled?'Матч отменён':resultTitle(result)}</h1>
    {!canceled&&<p className="quick-result-place">{place}</p>}
    {canceled?<p>Энергия возвращена{result.energy_refunded!=null?`: +${result.energy_refunded}`:''}.</p>:<div className="quick-result-awards"><span><b>+{gold}</b>золота</span><span><b>+{result.xp}</b>опыта</span></div>}
    {!!result.milestone_crystals&&<p>+{result.milestone_crystals} кристалл</p>}{result.level_awards?.map(award=><p key={award.level}>Уровень {award.level}{award.gold!=null&&` · +${award.gold} золота`}</p>)}
    <nav className="quick-result-actions" aria-label="После матча">{inRoom?<button className="quick-primary" disabled={busy} onClick={onPrepare}>В комнату</button>:quick?<><QuickEntryButton energy={profile.energy} recovery={profile.energy_recovery} price={price} busy={busy} label="Ещё матч" onPlay={onReplay}/><button disabled={busy} onClick={onPrepare}>В меню</button></>:<button className="quick-primary" disabled={busy} onClick={onPrepare}>В меню</button>}</nav>
    {error&&<p className="error" role="alert">{error}</p>}
   </section>
  </main>
}
