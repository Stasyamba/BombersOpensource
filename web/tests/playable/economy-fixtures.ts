import { execFileSync } from 'node:child_process'

// Test setup only: never expose an application endpoint or restore a starter
// currency gift just to fund purchase scenarios.
export function economySQL<T>(query: string, write = false): T {
  const url = new URL(process.env.PLAYABLE_SQL_URL ?? '')
  if (!/^\/bombers_smoke_\d+_\d+$/.test(url.pathname) || !['127.0.0.1', 'localhost'].includes(url.hostname)) throw new Error('Economy fixture requires the isolated smoke database')
  // Suppress command tags so multi-statement fixtures can end with one JSON row.
  const output = execFileSync(process.env.PLAYABLE_PSQL_BIN ?? 'psql', ['-X', '-q', '-t', '-A', '-v', 'ON_ERROR_STOP=1', '-c', query], {
    encoding: 'utf8', timeout: 5000, env: { ...process.env, PGHOST: url.hostname, PGPORT: url.port,
      PGUSER: decodeURIComponent(url.username), PGPASSWORD: decodeURIComponent(url.password), PGDATABASE: url.pathname.slice(1),
      PGSSLMODE: 'disable', PGOPTIONS: `-c default_transaction_read_only=${write ? 'off' : 'on'} -c statement_timeout=3000` },
  })
  return JSON.parse(output.trim()) as T
}

export function sqlLiteral(value: string): string { return `'${value.replaceAll("'", "''")}'` }

export function fundTestProfile(nickname: string, balances: { gold?: number; crystals?: number }) {
  const entries = Object.entries(balances).map(([currency, amount]) => {
    if (typeof amount !== 'number' || !Number.isSafeInteger(amount) || amount < 0) throw new Error('Invalid fixture balance')
    return `(${sqlLiteral(currency === 'crystals' ? 'crystal' : 'gold')},${amount})`
  })
  if (!entries.length) throw new Error('Empty fixture balance')
  const count = economySQL<number>(`WITH bumped AS (
    UPDATE profiles SET version=version+1 WHERE nickname_display=${sqlLiteral(nickname)} RETURNING id
  ), funded AS (
    UPDATE wallets w SET balance=v.amount FROM bumped p,(VALUES ${entries.join(',')}) AS v(currency,amount)
    WHERE w.profile_id=p.id AND w.currency=v.currency RETURNING w.currency
  ) SELECT to_json(count(*)) FROM funded`, true)
  if (count !== entries.length) throw new Error('Fixture profile or wallet missing')
}
