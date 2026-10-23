import { describe, expect, it } from 'vitest'
import { notificationDelta, notificationLabel, notificationPage, notificationQuery, unreadIDs, type NotificationPage } from '../../../src/notifications/model'

const event = { id:'00000000-0000-4000-8000-000000000001', profile_version:'9007199254740993', created_at:'2026-09-18T12:00:00Z', type:'unavailable' as const }
const page:NotificationPage = { notifications:[event], has_more:false, next_cursor:'opaque', has_unread:true, profile_version:event.profile_version }
describe('persistent notification client boundary', () => {
  it('uses safe fallback labels for unknown historical codes, including prototype property names', () => {
    expect(notificationLabel({gold:'Золото'},'gold','Ресурс')).toBe('Золото')
    expect(notificationLabel({gold:'Золото'},'constructor','Ресурс')).toBe('Ресурс')
    expect(notificationLabel({gold:'Золото'},'retired-code','Ресурс')).toBe('Ресурс')
  })
  it('keeps exact version strings and one visible row per repeated ID without mutating the response', () => {
    const input={...page,notifications:[event,event]}
    const result=notificationPage(input)
    expect(result.notifications).toHaveLength(1)
    expect(result.profile_version).toBe('9007199254740993')
    expect(input.notifications).toHaveLength(2)
    expect(unreadIDs(result)).toEqual([event.id])
    expect(unreadIDs({...result,notifications:[{...event,read_at:'2026-09-18T13:00:00Z'}]})).toEqual([])
  })
  it('rejects an oversized or broken page instead of silently acknowledging its contents', () => {
    expect(() => notificationPage({...page,notifications:Array.from({length:51},()=>event)})).toThrow()
    expect(() => notificationPage({...page,profile_version:9007199254740993})).toThrow()
    expect(() => notificationPage({...page,has_more:true,next_cursor:null})).toThrow()
    expect(() => notificationPage({...page,notifications:[{...event,type:'unknown'}]})).toThrow()
    expect(unreadIDs(null)).toEqual([])
  })
  it('always refreshes the unread head when closed, preserving older unacknowledged and later committed events', () => {
    expect(notificationQuery('history','old+cursor',false)).toBe('/api/notifications?view=unread&limit=1')
    expect(notificationQuery('history','old+cursor',true)).toBe('/api/notifications?view=history&limit=20&after=old%2Bcursor')
    expect(notificationQuery('unread',null,true)).toBe('/api/notifications?view=unread&limit=20')
  })
  it('formats committed deltas without applying them to a balance or inventing unknown amounts', () => {
    expect(notificationDelta(-1)).toBe('−1')
    expect(notificationDelta(100)).toBe('+100')
    expect(notificationDelta(0)).toBe('0')
    expect(notificationDelta(Number.NaN)).toBe('—')
    expect(notificationDelta(Number.MAX_SAFE_INTEGER+1)).toBe('—')
  })
})
