import { test,expect } from '@playwright/test'
import { artFixture,holdArtwork,verifyFireJoins } from '../playable/hd-art.helpers'

// Runs inside the mandatory ownedDocker gate, against the actual compiled app.
// HTTP/WS state is controlled here; no additional profiles or realmatches are created.
test('actual bundle policy renders embedded legacy and decoded blob artwork without delaying recovery',async({page},info)=>{
 const errors:string[]=[];page.on('pageerror',e=>errors.push(e.message))
 const hold=await holdArtwork(page),fixture=await artFixture(page)
 try{
  const response=await page.goto('/');expect(response?.status()).toBe(200)
  expect(await page.content()).not.toContain('/@vite/client')
  const headers=response!.headers(),policy={csp:headers['content-security-policy']??null,reportOnly:headers['content-security-policy-report-only']??null,meta:await page.locator('meta[http-equiv="Content-Security-Policy"]').count(),contentType:headers['content-type'],cacheControl:headers['cache-control']??null}
  await expect(page.locator('.arena')).toHaveAttribute('data-art-mode','legacy');await expect(page.locator('.game')).toHaveAttribute('data-connection','connected')
  expect(await page.locator('.hero img').evaluateAll(imgs=>imgs.every(i=>(i as HTMLImageElement).naturalWidth===40))).toBe(true)
  const legacyDanger=await page.locator('.bomb').evaluate(async e=>{const url=getComputedStyle(e).backgroundImage.slice(5,-2),i=new Image();i.src=url;await i.decode();return{width:i.naturalWidth,inline:url.startsWith('data:image/png;base64,')}})
  expect(legacyDanger).toEqual({width:40,inline:true})
  await page.keyboard.down('ArrowRight');await page.keyboard.up('ArrowRight');await expect.poll(()=>fixture.commands.some(c=>c.type==='move')).toBe(true)
  hold.release();await expect(page.locator('.arena')).toHaveAttribute('data-art-ready','true',{timeout:15_000});await expect(page.locator('.arena')).toHaveAttribute('data-art-mode','legacy')
  fixture.play('actual-bundle-hd');await expect(page.locator('.arena')).toHaveAttribute('data-art-mode','hd');await expect(page.locator('.hero .hero-image')).toHaveCount(3)
  expect(await page.locator('.hero .hero-image').evaluateAll(imgs=>imgs.every(i=>(i as HTMLImageElement).naturalWidth===320&&i.getAttribute('src')?.startsWith('blob:')&&getComputedStyle(i).filter==='none'))).toBe(true)
  const hdDanger=await page.locator('.bomb').evaluate(async e=>{const url=getComputedStyle(e).backgroundImage.slice(5,-2),i=new Image();i.src=url;await i.decode();return{width:i.naturalWidth,blob:url.startsWith('blob:')}})
  expect(hdDanger).toEqual({width:320,blob:true})
  const fire=await verifyFireJoins(page,1)
  expect(errors).toEqual([])
  await info.attach('actual-bundle-art',{contentType:'application/json',body:JSON.stringify({policy,legacyDanger,hdDanger,assetRequests:hold.requests(),apiCalls:fixture.calls.length,commands:fixture.commands.length,fire:{...fire,png:undefined},errors})})
 }finally{hold.release()}
})
