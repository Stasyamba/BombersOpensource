import { fundTestProfile } from './economy-fixtures'
import { expect, test, type APIRequestContext } from '@playwright/test'
import { randomUUID } from 'node:crypto'

// Retain the same public behavior across both cookie scopes. These requests
// use the real process started by test-playable.sh; no app internals are used.
for (const prefix of ['', '/c/contract-scope']) {
  test(`HTTP contract ${prefix || 'root'}: every route, refusals, replay and preparation refund`, async ({ playwright, baseURL }) => {
    const anonymous = await playwright.request.newContext({ baseURL })
    const player = await playwright.request.newContext({ baseURL })
    const guest = await playwright.request.newContext({ baseURL })
    const api = `${prefix}/api`
    const guestAPI = api
    async function call(client: APIRequestContext, method: string, path: string, status: number, data?: unknown) {
      const response = await client.fetch(path, { method, data })
      const body = await response.json()
      expect(response.status(), `${method} ${path}: ${JSON.stringify(body)}`).toBe(status)
      if (status >= 400) expect(body.error).toEqual(expect.any(String))
      return body
    }
    const uuid = randomUUID()
    const routes = [
      { method: 'GET', path: '/state' },
      { method: 'GET', path: '/rooms' },
      { method: 'GET', path: '/notifications' },
      { method: 'POST', path: '/ready', data: {} },
      { method: 'POST', path: '/arena', data: { arena_code: 'fields-1' } },
      { method: 'POST', path: '/rooms/create', data: { location_code: 'fields', capacity: 2 } },
      { method: 'POST', path: '/rooms/quick', data: { location_code: 'fields' } },
      { method: 'POST', path: '/rooms/quick/cancel', data: { search_id: uuid } },
      { method: 'POST', path: '/rooms/join', data: { room_id: uuid } },
      { method: 'POST', path: '/rooms/leave', data: {} },
      { method: 'POST', path: '/purchase', data: { operation_id: uuid, kind: 'offer', code: 'small-gold', expected_price_crystal: 1 } },
      { method: 'POST', path: '/character', data: { operation_id: uuid, character_code: 'joe' } },
      { method: 'POST', path: '/notifications/ack', data: { ids: [uuid] } },
    ]
    try {
      await test.step('methods, credentials and Origin on every protected route', async () => {
        for (const route of routes) {
          await call(anonymous, route.method, api + route.path, 401, route.data)
          const wrongMethod = await anonymous.fetch(api + route.path, { method: 'DELETE' })
          expect(wrongMethod.status(), `method ${route.path}`).toBe(405)
          if (route.method === 'POST') {
            const crossOrigin = await anonymous.post(api + route.path, { data: route.data, headers: { Origin: 'https://foreign.invalid' } })
            expect(crossOrigin.status(), `Origin ${route.path}`).toBe(403)
          }
        }
      })
      const name = 'Boundary' + randomUUID().slice(0, 8)
      const initial = await test.step('login, invalid nickname and duplicate active session', async () => {
        await call(anonymous, 'POST', api + '/login', 400, { nickname: 'x' })
        const profile = await call(player, 'POST', api + '/login', 200, { nickname: name })
        await call(anonymous, 'POST', api + '/login', 409, { nickname: name })
        expect(profile).toMatchObject({ nickname: name, gold: 0, crystals: 0, character_code: 'joe' })
        const otherScope = prefix ? '/api/state' : '/c/foreign-scope/api/state'
        await call(player, 'GET', otherScope, 401)
        return profile
      })
      await test.step('public catalog and authenticated state', async () => {
        const catalog = await call(anonymous, 'GET', api + '/catalog', 200)
        expect(catalog.content_version).toBe('content-05')
        expect(catalog.economy).toMatchObject({ survival_gold_interval_seconds: 20, survival_gold_carry_enabled: true })
        expect(catalog.match_rewards).toMatchObject({ winner: 20, second: 10, third: 5, fourth: 2, simultaneous_final_defeat: 2, technical_defeat: 0 })
        expect(catalog.items.some((item: { code: string }) => item.code === 'small-medkit')).toBe(true)
        expect((await call(player, 'GET', api + '/state', 200)).profile.nickname).toBe(name)
        for (const path of ['/login', '/catalog']) {
          expect((await anonymous.fetch(api + path, { method: 'DELETE' })).status()).toBe(405)
        }
        expect((await anonymous.post(api + '/login', { data: { nickname: name }, headers: { Origin: 'https://foreign.invalid' } })).status()).toBe(403)
      })
      await test.step('purchase replay, changed intent, concurrent retry and character refusal', async () => {
        fundTestProfile(name, { crystals: 100 })
        const purchase = { operation_id: randomUUID(), kind: 'offer', code: 'small-gold', expected_price_crystal: 1 }
        const first = await call(player, 'POST', api + '/purchase', 200, purchase)
        expect(first).toMatchObject({ gold: 100, crystals: 99 })
        const replay = await call(player, 'POST', api + '/purchase', 200, purchase)
        expect(replay).toMatchObject({ gold: first.gold, crystals: first.crystals, version: first.version })
        await call(player, 'POST', api + '/purchase', 409, { ...purchase, code: 'large-gold', expected_price_crystal: 5 })
        const concurrent = { ...purchase, operation_id: randomUUID() }
        const replies = await Promise.all([call(player, 'POST', api + '/purchase', 200, concurrent), call(player, 'POST', api + '/purchase', 200, concurrent)])
        for (const reply of replies) expect(reply).toMatchObject({ gold: 200, crystals: 98 })
        await call(player, 'POST', api + '/purchase', 400, { ...purchase, operation_id: randomUUID(), code: 'unknown' })
        await call(player, 'POST', api + '/character', 400, { operation_id: randomUUID(), character_code: 'unknown' })
        expect(await call(player, 'POST', api + '/character', 200, { operation_id: randomUUID(), character_code: 'r2-d3' })).toMatchObject({ character_code: 'r2-d3' })
      })
      await test.step('notifications, repeat ACK and query refusal', async () => {
        await call(player, 'GET', api + '/notifications?view=unknown', 400)
        await call(player, 'POST', api + '/notifications/ack', 400, { ids: ['bad'] })
        const page = await call(player, 'GET', api + '/notifications?view=unread&limit=50', 200)
        expect(page.notifications.length).toBeGreaterThanOrEqual(2)
        const ids = page.notifications.map((event: { id: string }) => event.id)
        await call(player, 'POST', api + '/notifications/ack', 200, { ids })
        await call(player, 'POST', api + '/notifications/ack', 200, { ids })
        expect((await call(player, 'GET', api + '/notifications?view=unread', 200)).has_unread).toBe(false)
        expect((await call(player, 'GET', api + '/notifications?view=history', 200)).notifications.length).toBeGreaterThanOrEqual(2)
      })
      await test.step('room creation, access refusal, joining, arena, readiness and refund', async () => {
        await call(player, 'POST', api + '/ready', 409, {})
        await call(player, 'POST', api + '/rooms/create', 403, { location_code: 'unknown', capacity: 2 })
        await call(player, 'POST', api + '/rooms/quick', 403, { location_code: 'unknown' })
        await call(player, 'POST', api + '/rooms/join', 404, { room_id: uuid })
        const created = await call(player, 'POST', api + '/rooms/create', 200, { location_code: 'fields', private: true, password: 'secret', capacity: 2 })
        expect((await call(player, 'GET', api + '/rooms', 200)).rooms.some((room: { id: string }) => room.id === created.room.id)).toBe(true)
        await call(guest, 'POST', guestAPI + '/login', 200, { nickname: 'Guest' + randomUUID().slice(0, 8) })
        await call(guest, 'POST', guestAPI + '/rooms/join', 403, { room_id: created.room.id, password: 'wrong' })
        await call(guest, 'POST', guestAPI + '/rooms/join', 200, { room_id: created.room.id, password: 'secret' })
        await call(guest, 'POST', guestAPI + '/rooms/leave', 200, {})
        await call(player, 'POST', api + '/arena', 400, { arena_code: 'unknown' })
        await call(player, 'POST', api + '/arena', 200, { arena_code: 'fields-2' })
        await call(player, 'POST', api + '/ready', 200, {})
        const ready = await call(player, 'GET', api + '/state', 200)
        expect(ready.profile.energy_recovery.reserved_units).toBe(3)
        await call(player, 'POST', api + '/rooms/leave', 200, {})
        const after = await call(player, 'GET', api + '/state', 200)
        expect(after.profile.energy).toBe(initial.energy)
        expect(after.profile.energy_recovery?.reserved_units ?? 0).toBe(0)
        const searchID = randomUUID()
        await call(player, 'POST', api + '/rooms/quick', 200, { location_code: 'fields', search_id: searchID })
        const quick = await call(player, 'GET', api + '/state', 200)
        expect(quick.room.kind).toBe('quick')
        expect(quick.quick_search).toMatchObject({ search_id: searchID, status: 'searching' })
        expect(quick.profile.ready).toBe(true)
        await call(player, 'POST', api + '/rooms/quick', 200, { location_code: 'fields', search_id: searchID })
        await call(player, 'POST', api + '/rooms/quick/cancel', 200, { search_id: searchID })
        await call(player, 'POST', api + '/rooms/quick/cancel', 200, { search_id: searchID })
        await call(player, 'POST', api + '/rooms/quick', 409, { location_code: 'fields', search_id: searchID })
        expect((await call(player, 'GET', api + '/state', 200)).profile.energy).toBe(initial.energy)
      })
      expect((await anonymous.get('/healthz')).status()).toBe(200)
    } finally {
      await Promise.all([anonymous.dispose(), player.dispose(), guest.dispose()])
    }
  })
}
