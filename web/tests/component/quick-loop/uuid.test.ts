import { afterEach, expect, test, vi } from 'vitest'
import { createUUID } from '../../../src/ui/uuid'
afterEach(()=>vi.unstubAllGlobals())
test('HTTP LAN fallback supplies valid independent UUIDs without randomUUID',()=>{
  let counter=0
  vi.stubGlobal('crypto',{getRandomValues:(bytes:Uint8Array)=>{bytes.fill(++counter);return bytes}})
  const first=createUUID(),second=createUUID()
  expect(first).toMatch(/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/)
  expect(second).not.toBe(first)
})
