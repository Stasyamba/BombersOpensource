import {test,expect,type Page} from '@playwright/test'
import {economySQL,sqlLiteral,fundTestProfile} from './economy-fixtures'
import {roomAPI} from './rooms-helpers'

async function login(page:Page,name:string){await page.goto('/');await page.getByLabel('Имя игрока',{exact:true}).fill(name);await page.getByRole('button',{name:'Войти',exact:true}).click();await expect(page.locator('.quick-home')).toBeVisible()}
function fifth(name:string){
 // Controlled durable history solely in the harness-owned synthetic DB. This
 // proves real state/profile/metadata integration, not five naturally played worlds.
 expect(economySQL<number>(`WITH profile AS(UPDATE profiles SET version=version+1 WHERE nickname_display=${sqlLiteral(name)} RETURNING id),new_matches AS(
 INSERT INTO matches(id,room_id,owner_generation,content_release_id,map_code,random_seed,state,started_at,ended_at,room_kind)
 SELECT gen_random_uuid(),gen_random_uuid(),1,(SELECT id FROM content_releases ORDER BY created_at DESC,id DESC LIMIT 1),'fields-1',decode(repeat('00',32),'hex'),'finished',now()-interval '2 minutes',now()-interval '1 minute',CASE WHEN n%2=0 THEN 'friend' ELSE 'quick' END FROM generate_series(1,5)n RETURNING id),participations AS(
 INSERT INTO match_participants(match_id,profile_id,slot,state,ready_revision,character_code,loadout_snapshot,entry_energy,outcome,place_from,place_to,awarded_xp)
 SELECT m.id,p.id,0,'done',1,'joe','{}',3,'ordinary',2,2,10 FROM new_matches m CROSS JOIN profile p RETURNING match_id)
 SELECT to_json(count(*)) FROM participations`,true)).toBe(5)
}
const intro=(page:Page)=>page.getByRole('dialog',{name:'Золото и предметы',exact:true})
const offer=(page:Page)=>page.getByRole('dialog',{name:'Хватит на первый предмет',exact:true})
async function paint(page:Page){await page.evaluate(()=>new Promise<void>(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>resolve()))))}

test('fifth introduction waits behind help, works without gold and offers once after income',async({page},info)=>{
 const name='Guide'+Date.now();const writes:unknown[]=[];let sawEligible=false
 page.on('request',request=>{if(request.url().endsWith('/api/profile/shop-onboarding'))writes.push(request.postDataJSON())})
 page.on('response',response=>{if(response.url().endsWith('/api/state'))void response.json().then(value=>{if(value.profile?.shop_intro_eligible)sawEligible=true}).catch(()=>{})})
 await login(page,name);await page.getByRole('button',{name:'Как играть',exact:true}).click();await expect(page.locator('.controls-intro')).toBeVisible();fifth(name)
 await expect.poll(()=>sawEligible).toBe(true);await paint(page);await expect(page.locator('.controls-intro')).toBeVisible();await expect(page.locator('.shop-guidance')).toHaveCount(0);expect(writes).toEqual([])
 await page.getByRole('button',{name:'Закрыть подсказку',exact:true}).click();await expect(intro(page)).toBeVisible();await expect(intro(page)).toContainText('не хватает 10');await expect.poll(async()=>(await roomAPI(page,'/api/state')).body.profile.shop_intro_state).toBe(1);await page.screenshot({path:info.outputPath('intro-no-gold.png')})
 await page.getByRole('button',{name:'Продолжить играть',exact:true}).click();await expect(page.locator('.shop-guidance')).toHaveCount(0)
 fundTestProfile(name,{gold:15});await expect(offer(page)).toBeVisible();await expect(offer(page)).toContainText('хватает на покупку');await page.screenshot({path:info.outputPath('offer-after-income.png')})
 await page.getByRole('button',{name:'Продолжить играть',exact:true}).click();await expect(page.locator('.shop-guidance')).toHaveCount(0);fundTestProfile(name,{gold:20});await page.reload();await expect(page.locator('.quick-home')).toBeVisible();await paint(page);await expect(page.locator('.shop-guidance')).toHaveCount(0)
 const profile=(await roomAPI(page,'/api/state')).body.profile;expect(profile.shop_intro_state).toBe(2);expect(profile.shop_offer_state).toBe(2);await info.attach('guide-deferred-and-once',{contentType:'application/json',body:JSON.stringify({name,writes,eligibility:'five controlled durable normal quick+friend participations; no rewards minted',profile})})
})

test('combined dismiss retains the same intent after the offer acknowledgement fails',async({page},info)=>{
 const name='GuideFault'+Date.now();let failures=0,failedAt=0;const writes:unknown[]=[]
 await page.route('**/api/profile/shop-onboarding',async route=>{const request=route.request().postDataJSON();writes.push(request);if(request.phase==='offer'&&request.state===2&&failures++===0){failedAt=Date.now();await route.fulfill({status:503,headers:{'Retry-After':'1'},json:{error:'Ответ временно недоступен.'}})}else await route.continue()})
 await login(page,name);fundTestProfile(name,{gold:15});fifth(name);await expect(intro(page)).toBeVisible();await expect(intro(page)).toContainText('хватает на покупку');await expect.poll(async()=>(await roomAPI(page,'/api/state')).body.profile.shop_offer_state).toBe(1);await page.screenshot({path:info.outputPath('intro-affordable.png')})
 await page.getByRole('button',{name:'Продолжить играть',exact:true}).click();await expect(intro(page)).toContainText('Не удалось сохранить ответ');await expect(offer(page)).toHaveCount(0);expect((await roomAPI(page,'/api/state')).body.profile.shop_intro_state).toBe(2);await paint(page);await expect(intro(page)).toBeVisible()
 const beforeReload=(await roomAPI(page,'/api/state')).body.profile
 expect(beforeReload.profile_id).toBeTruthy();expect(await page.evaluate(id=>!!sessionStorage.getItem(`bombers-pending-shop-guidance:${id}`),beforeReload.profile_id)).toBe(true)
 await page.reload();await expect(intro(page)).toBeVisible();await expect(offer(page)).toHaveCount(0);await expect(intro(page)).toContainText('Ответ ещё не подтверждён')
 // The shared transport respects Retry-After; retry the same intent after its
 // advertised backoff, rather than mistaking a deliberately suppressed POST for failure.
 await expect.poll(()=>Date.now()-failedAt).toBeGreaterThanOrEqual(1000);await page.getByRole('button',{name:'Повторить подтверждение',exact:true}).click();await expect(page.locator('.shop-guidance')).toHaveCount(0);const profile=(await roomAPI(page,'/api/state')).body.profile;expect(profile.shop_intro_state).toBe(2);expect(profile.shop_offer_state).toBe(2);expect(writes.filter((value:any)=>value.phase==='offer'&&value.state===2)).toHaveLength(2);expect(await page.evaluate(id=>sessionStorage.getItem(`bombers-pending-shop-guidance:${id}`),profile.profile_id)).toBeNull();await info.attach('combined-dismiss-retry',{contentType:'application/json',body:JSON.stringify({writes,profile})})
})

test('income during pending dismiss cannot change the explanation being acknowledged',async({page},info)=>{
 const name='GuideIncome'+Date.now();let release!:()=>void,started!:()=>void,sawIncome=false;const gate=new Promise<void>(resolve=>release=resolve),sent=new Promise<void>(resolve=>started=resolve);const writes:any[]=[]
 await page.route('**/api/profile/shop-onboarding',async route=>{const body=route.request().postDataJSON();writes.push(body);if(body.phase==='intro'&&body.state===2){const response=await route.fetch();started();await gate;await route.fulfill({response})}else await route.continue()})
 page.on('response',response=>{if(response.url().endsWith('/api/state'))void response.json().then(value=>{if(value.profile?.gold===15)sawIncome=true}).catch(()=>{})})
 try{
  await login(page,name);fifth(name);await expect(intro(page)).toBeVisible();await expect(intro(page)).toContainText('не хватает 10');await page.getByRole('button',{name:'Продолжить играть',exact:true}).click();await sent;fundTestProfile(name,{gold:15});await expect.poll(()=>sawIncome).toBe(true);await paint(page)
  await expect(intro(page)).toContainText('У тебя 0');expect(writes.filter(value=>value.phase==='offer')).toHaveLength(0);release()
  // This is the first later offer, never one already shown inside the frozen
  // introduction. It still has its own single durable lifecycle.
  await expect(offer(page)).toBeVisible();await page.getByRole('button',{name:'Продолжить играть',exact:true}).click();await expect(page.locator('.shop-guidance')).toHaveCount(0);await info.attach('income-during-dismiss',{contentType:'application/json',body:JSON.stringify({writes,contentFrozenWhileAwaiting:true})})
 }finally{release()}
})

test('late acknowledgement from an ended account cannot mutate the newly logged-in profile',async({page},info)=>{
 const a='GuideA'+Date.now(),b='GuideB'+Date.now();let release!:()=>void,started!:()=>void,logout=false,held=false;const gate=new Promise<void>(resolve=>release=resolve),sent=new Promise<void>(resolve=>started=resolve)
 await page.route('**/api/state',async route=>{if(logout)await route.fulfill({status:401,json:{error:'Сессия завершена.'}});else await route.continue()})
 await page.route('**/api/profile/shop-onboarding',async route=>{const body=route.request().postDataJSON();if(body.phase==='intro'&&body.state===2&&!held){held=true;const response=await route.fetch();started();await gate;await route.fulfill({response})}else await route.continue()})
 try{
  await login(page,a);fifth(a);await expect(intro(page)).toBeVisible();await expect.poll(async()=>(await roomAPI(page,'/api/state')).body.profile.shop_intro_state).toBe(1);const original=(await roomAPI(page,'/api/state')).body.profile;await page.getByRole('button',{name:'Продолжить играть',exact:true}).click();await sent;logout=true;await expect(page.getByLabel('Имя игрока',{exact:true})).toBeVisible();logout=false;await page.getByLabel('Имя игрока',{exact:true}).fill(b);await page.getByRole('button',{name:'Войти',exact:true}).click();await expect(page.locator('.quick-header')).toContainText(b);release();await paint(page)
  await expect(page.locator('.shop-guidance')).toHaveCount(0);const profile=(await roomAPI(page,'/api/state')).body.profile;expect(profile.nickname).toBe(b);expect(profile.shop_intro_state).toBe(0);expect(profile.shop_offer_state).toBe(0);const stored=await page.evaluate(ids=>({old:sessionStorage.getItem(`bombers-pending-shop-guidance:${ids.old}`),current:sessionStorage.getItem(`bombers-pending-shop-guidance:${ids.current}`)}),{old:original.profile_id,current:profile.profile_id});expect(stored.old).toBeTruthy();expect(stored.current).toBeNull();await paint(page);await expect(page.locator('.shop-guidance')).toHaveCount(0);await info.attach('account-fence',{contentType:'application/json',body:JSON.stringify({old:a,current:b,profile,delivery:'actual A dismiss ack committed and profile-scoped intent saved, then HTTP response delayed across controlled401 and ordinary B login'})})
 }finally{release()}
})


test('owned profile sees the fifth introduction without being forced to buy again',async({browser,baseURL},info)=>{
 const context=await browser.newContext({baseURL,isMobile:true,hasTouch:true,viewport:{width:390,height:844}}),page=await context.newPage(),name='OwnedGuide'+Date.now()
 try{
  await login(page,name);fundTestProfile(name,{gold:10});expect((await roomAPI(page,'/api/purchase',{operation_id:crypto.randomUUID(),kind:'item',code:'small-medkit',expected_price_gold:10})).status).toBe(200);fifth(name);await expect(intro(page)).toBeVisible();await expect(intro(page)).toContainText('повторная покупка не нужна');await page.screenshot({path:info.outputPath('intro-owned-touch.png')});await page.getByRole('button',{name:'Продолжить играть',exact:true}).tap();await expect(page.locator('.shop-guidance')).toHaveCount(0);fundTestProfile(name,{gold:1000});await expect.poll(async()=>(await roomAPI(page,'/api/state')).body.profile.gold).toBe(1000);await page.reload();await expect(page.locator('.quick-home')).toBeVisible();await expect(page.locator('.shop-guidance')).toHaveCount(0)
 }finally{await context.close()}
})
