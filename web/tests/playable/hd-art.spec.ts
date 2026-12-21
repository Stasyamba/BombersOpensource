import { test, expect } from '@playwright/test'
import { artFixture, holdArtwork, artEntries, verifyFireJoins } from './hd-art.helpers'

for(const touch of[false,true])test(`HD preparation never changes a recovered match, new match uses one decoded pack (${touch?'touch DPR2':'desktop DPR1'})`,async({browser,baseURL},info)=>{
 const context=await browser.newContext({baseURL,viewport:touch?{width:390,height:844}:{width:1280,height:800},deviceScaleFactor:touch?2:1,hasTouch:touch,isMobile:touch}),page=await context.newPage(),errors:string[]=[]
 page.on('pageerror',e=>errors.push(e.message))
 const hold=await holdArtwork(page),fixture=await artFixture(page)
 try{
  await page.goto('/');await expect(page.locator('.arena')).toHaveAttribute('data-art-mode','legacy');await expect(page.locator('.game')).toHaveAttribute('data-connection','connected')
  await expect.poll(()=>hold.requests()).toBe(2)
  await expect(page.locator('.hero img.hero-body').first()).toHaveAttribute('src',/^data:image\/png;base64,/)
  expect(await page.locator('.bomb').evaluate(e=>getComputedStyle(e).backgroundImage)).toContain('data:image/png;base64,')
  if(touch)await page.locator('[data-input-direction=right]').dispatchEvent('pointerdown',{pointerId:1,pointerType:'touch',isPrimary:true})
  else await page.keyboard.down('ArrowRight')
  await expect.poll(()=>fixture.commands.some(c=>c.type==='move')).toBe(true)
  if(touch)await page.locator('[data-input-direction=right]').dispatchEvent('pointerup',{pointerId:1,pointerType:'touch',isPrimary:true})
  else await page.keyboard.up('ArrowRight')
  const polls=fixture.calls.filter(c=>c==='GET /api/state').length;await expect.poll(()=>fixture.calls.filter(c=>c==='GET /api/state').length).toBeGreaterThan(polls)
  hold.release();await expect.poll(()=>hold.requests(),{timeout:15_000}).toBe(70)
  await expect(page.locator('.arena')).toHaveAttribute('data-art-ready','true');await expect(page.locator('.arena')).toHaveAttribute('data-art-mode','legacy');fixture.reconnect();await expect(page.locator('.game')).toHaveAttribute('data-connection','connected');await expect(page.locator('.arena')).toHaveAttribute('data-art-mode','legacy')
  fixture.play('art-next-2');await expect(page.locator('.arena'),undefined).toHaveAttribute('data-art-mode','hd',{timeout:8000});await expect(page.locator('.hero .hero-image')).toHaveCount(3)
  expect(await page.locator('.hero .hero-image').first().evaluate(e=>getComputedStyle(e).filter)).toBe('none')
  expect(await page.locator('.bomb').evaluate(e=>getComputedStyle(e).backgroundImage)).toContain('blob:')
  await expect(page.locator('.bonus-quantity')).toHaveText('1');const fire=await verifyFireJoins(page,touch?2:1);await info.attach('fire-joins',{body:fire.png,contentType:'image/png'});await info.attach('fire-join-proof',{body:JSON.stringify({...fire,png:undefined}),contentType:'application/json'})
  for(const direction of['up','left','down','right']){fixture.direction(direction);await expect(page.locator('.hero[data-character="r2-d3"]')).toHaveAttribute('data-direction',direction)}
  fixture.states({camouflage:true,invulnerable:true});await expect(page.locator('.hero[data-character="fury-joe"]')).toHaveClass(/hero-camouflage/);await expect(page.locator('.hero[data-character="fury-joe"]')).toHaveAttribute('data-invulnerable','true')
  fixture.states({alive:false});await expect(page.locator('.hero[data-character="fury-joe"]')).toHaveClass(/hero-dead/)
  fixture.smokeAt(125_000_000);await expect(page.locator('.smoke-cloud')).toBeVisible();const smoke=await page.locator('.smoke-cloud').evaluate(e=>({opacity:Number(getComputedStyle(e).opacity),r:e.getBoundingClientRect().toJSON(),arena:e.parentElement!.getBoundingClientRect().toJSON()}));expect(smoke.r.width/smoke.arena.width*17).toBeCloseTo(5.7,1);expect(smoke.r.height/smoke.r.width).toBeCloseTo(93/95,2);expect(smoke.opacity).toBeLessThanOrEqual(.475);expect(smoke.opacity).toBeGreaterThan(.4)
  await page.screenshot({path:info.outputPath(touch?'hd-touch.png':'hd-desktop.png')});expect(errors).toEqual([])
  await info.attach('art-fixture-proof',{contentType:'application/json',body:JSON.stringify({kind:'actualclient with controlledHTTP/WS;notservermechanics',touch,requests:hold.requests(),commandCount:fixture.commands.length,apiPolls:fixture.calls.filter(c=>c==='GET /api/state').length,smoke,errors})})
 }finally{hold.release();await context.close()}
})

for(const broken of['404','corrupt'])test(`one ${broken} HD asset keeps complete legacy while Quick/friend Ready remain available`,async({page},info)=>{
 const target=artEntries[0]!.url,fixture=await artFixture(page,'home');await page.route('**'+target,route=>route.fulfill(broken==='404'?{status:404,body:'missing'}:{status:200,contentType:'image/png',body:'not a PNG'}));await page.goto('/');await expect(page.locator('.quick-home')).toBeVisible();await page.getByRole('button',{name:'Быстрая игра · 3 энергии',exact:true}).click();await expect.poll(()=>fixture.calls.includes('POST /api/rooms/quick')).toBe(true);await page.getByRole('button',{name:'Отменить поиск',exact:true}).click();await page.getByRole('button',{name:'Играть с друзьями',exact:true}).click();await page.getByRole('button',{name:/^Войти:/}).first().click();await expect(page.getByRole('button',{name:'Готов',exact:true})).toBeVisible();await page.getByRole('button',{name:'Готов',exact:true}).click();await expect.poll(()=>fixture.calls.includes('POST /api/ready')).toBe(true);fixture.play('art-failed-pack');await expect(page.locator('.arena')).toHaveAttribute('data-art-mode','legacy');await expect(page.locator('.hero img.hero-body').first()).toHaveAttribute('src',/^data:image\/png;base64,/);await info.attach('failure-proof',{contentType:'application/json',body:JSON.stringify({broken,calls:fixture.calls})})
})
