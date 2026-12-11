import {test,expect,type Page} from '@playwright/test'
import {economySQL,fundTestProfile,sqlLiteral} from './economy-fixtures'
import {roomAPI} from './rooms-helpers'
import {randomUUID} from 'node:crypto'
const play=(page:Page)=>page.getByRole('button',{name:'Быстрая игра · 3 энергии',exact:true})
async function login(page:Page,name:string){await page.goto('/');await page.getByLabel('Имя игрока',{exact:true}).fill(name);await page.getByRole('button',{name:'Войти',exact:true}).click();await expect(page.locator('.quick-home')).toBeVisible();await page.evaluate(()=>document.fonts.ready)}
async function overflow(page:Page){expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true)}

test('menu polish actual login, home, profile, intro and search share usable initial layouts',async({browser,baseURL},info)=>{
 test.setTimeout(120_000)
 for(const viewport of [{width:1280,height:800},{width:1440,height:900},{width:390,height:844},{width:640,height:400}]){
  const touch=viewport.width===390,context=await browser.newContext({baseURL,viewport,isMobile:touch,hasTouch:touch}),page=await context.newPage();const requests:string[]=[];page.on('request',r=>{if(r.url().includes('/api/notifications'))requests.push(r.method())})
  try{
   const suffix=String(viewport.width);await page.goto('/');await page.evaluate(()=>document.fonts.ready);await page.screenshot({path:info.outputPath('login-'+suffix+'.png')});await overflow(page)
   const form=page.getByLabel('Имя игрока',{exact:true}),submit=page.getByRole('button',{name:'Войти',exact:true});const field=await form.boundingBox(),button=await submit.boundingBox();expect(field!.x).toBeCloseTo(button!.x,0);expect(field!.width).toBeCloseTo(button!.width,0);expect(button!.y+button!.height).toBeLessThan(viewport.height)
   await form.fill('!!');await submit.click();await expect(page.locator('.login .error')).toContainText('латиница, кириллица');await expect(form).toHaveValue('!!');await page.screenshot({path:info.outputPath('login-error-'+suffix+'.png')})
   const name=('Игрок'+viewport.width+Date.now()).padEnd(24,'Я');expect([...name]).toHaveLength(24);await form.fill(name);await submit.click();await expect(page.locator('.quick-home')).toBeVisible();await page.evaluate(()=>document.fonts.ready)
   // No locator scroll/focus before this initial home screenshot.
   await page.screenshot({path:info.outputPath('home-'+suffix+'.png')});await overflow(page);expect(await page.evaluate(()=>scrollY)).toBe(0)
   if(touch){const nav=await page.locator('.quick-secondary').boundingBox();expect(nav!.y+nav!.height).toBeLessThanOrEqual(viewport.height)}
   const launch=await play(page).boundingBox();expect(launch!.height).toBe(64);expect(launch!.y+launch!.height).toBeLessThan(viewport.height);expect(await play(page).evaluate(e=>getComputedStyle(e).fontFamily)).toContain('GentleDisplay')
   await expect(page.getByRole('button',{name:/^Уведомления/})).toHaveCount(0);await expect(page.locator('.notification-dialog')).toHaveCount(0)
   const selected=page.locator('.quick-location-card[aria-pressed=true]');await expect(selected).toContainText('Поля')
   if(touch){const peek=page.locator('.quick-location-card[aria-pressed=false]');expect(await peek.locator('h3').evaluate(e=>getComputedStyle(e).opacity)).toBe('0');const lock=await peek.locator('.location-lock svg').boundingBox(),carousel=await page.locator('.quick-carousel').boundingBox();expect(lock!.x+lock!.width).toBeLessThanOrEqual(carousel!.x+carousel!.width)}
   await page.locator('.quick-header button').first().click();await expect(page.getByRole('region',{name:'Прогресс профиля'})).toBeVisible();const track=await page.locator('.progress-track').boundingBox();if(touch)expect(track!.width).toBeGreaterThan(280)
   const close=await page.getByRole('button',{name:'Закрыть окно',exact:true}).boundingBox();expect(close!.y).toBeGreaterThanOrEqual(0);expect(close!.y+close!.height).toBeLessThanOrEqual(viewport.height);
   await page.screenshot({path:info.outputPath('profile-'+suffix+'.png')});await page.getByText('Как засчитываются матчи',{exact:true}).click();await expect(page.locator('.milestone-rules')).toContainText('Матчи с ботами');if(viewport.width===640){await page.locator('.quick-dialog[open]').evaluate(e=>{e.scrollTop=e.scrollHeight});await expect(page.locator('.milestone-rules p')).toBeInViewport()}await page.keyboard.press('Escape');await expect(page.locator('.quick-header button').first()).toBeFocused()
   await play(page).click();await expect(page.locator('.controls-intro')).toBeVisible();await page.screenshot({path:info.outputPath('intro-'+suffix+'.png')});await page.getByRole('button',{name:'Понятно, играть',exact:true}).click();await expect(page.locator('.quick-search-dialog')).toBeVisible();await page.screenshot({path:info.outputPath('search-'+suffix+'.png')});await page.getByRole('button',{name:'Отменить поиск',exact:true}).click();await expect(page.locator('.quick-search-dialog')).toHaveCount(0)
   await page.getByRole('button',{name:'Как играть',exact:true}).click();await expect(page.getByRole('button',{name:'Понятно',exact:true})).toBeVisible();await page.keyboard.press('Escape')
   await page.getByRole('button',{name:'Следующая локация',exact:true}).click();await expect(page.locator('.quick-location-card[data-browsed=true] p')).toContainText('4-го уровня');await expect(play(page)).toBeEnabled();await expect(page.locator('.quick-location-card[aria-pressed=true] h3')).toContainText('Поля');await page.screenshot({path:info.outputPath('locked-'+suffix+'.png')})
   // This fixture is deliberately only in the synthetic smoke DB, not a balance change.
   expect(economySQL<number>(`WITH changed AS(UPDATE profiles SET level=4,experience=120,version=version+1 WHERE nickname_display=${sqlLiteral(name)} RETURNING id) SELECT to_json(count(*)) FROM changed`,true)).toBe(1);await expect(page.locator('[data-location-code=castle]')).not.toHaveAttribute('aria-disabled','true');await page.locator('[data-location-code=castle]').click();await expect(play(page)).toBeEnabled();await page.screenshot({path:info.outputPath('home-level4-'+suffix+'.png')})
   await page.locator('.quick-header button').first().click();await expect(page.locator('.progress-level')).toContainText('4');await page.screenshot({path:info.outputPath('profile-level4-'+suffix+'.png')});await page.keyboard.press('Escape')
   await page.getByRole('button',{name:'Снаряжение и магазин',exact:true}).click();await expect(page.locator('.original-inventory')).toBeVisible();await page.screenshot({path:info.outputPath('store-regression-'+suffix+'.png')});await page.keyboard.press('Escape')
   expect(requests).toEqual([])
   await info.attach('menu-layout-'+suffix,{contentType:'application/json',body:JSON.stringify({viewport,touch,form:field,button,launch,profileTrack:track,notificationRequests:requests,reflow:viewport.width===640?'effective layout space of1280×800 at200%; real browser toolbar zoom not verified':null})})
  }finally{await context.close()}
 }
})


test('menu polish controlled late state during a new quick cannot open old results or acknowledge events',async({page},info)=>{
 test.setTimeout(90_000)
 await page.setViewportSize({width:1280,height:800})
 const name='LateUI'+Date.now(),oldMatch=randomUUID();let deliver=false,newMatch='',requests:string[]=[],documents=0
 const late={match_id:oldMatch,state:'finished',outcome:'ordinary',place_from:4,place_to:4,xp:30,gold:9,gold_loot:9,gold_survival:0,gold_total:9,entry_energy:3,ended_at:new Date().toISOString(),arena_code:'fields-1',milestone_crystals:1,level_awards:[{level:2,gold:25,minimum_energy:40}],participants:[{nickname:name,character_code:'joe',own:true,outcome:'ordinary',place_from:4,place_to:4,xp:30,gold:9,resources:[]}]}
 await page.addInitScript(({name,oldMatch})=>{sessionStorage.setItem(`bombers-released-matches:${name}`,JSON.stringify([oldMatch]))},{name,oldMatch})
 page.on('request',r=>{if(r.url().includes('/api/notifications'))requests.push(r.method());if(r.isNavigationRequest()&&r.resourceType()==='document')documents++})
 // Controlled delivery at the existing HTTP boundary, never a server mutation
 // or evidence of the ordering of two real worlds' durable commits.
 await page.route('**/api/state',async route=>{const response=await route.fetch(),state=await response.json();if(deliver){state.profile={...state.profile,experience:30,level:2,gold:34,crystals:1,quick_matches_completed:100,quick_match_crystal_awarded:true,progress:{next_level:3,experience_to_next_level:30,max_listed_level:10}};state.last_result=late}await route.fulfill({response,json:state})})
 await login(page,name);fundTestProfile(name,{gold:25});expect((await roomAPI(page,'/api/purchase',{operation_id:randomUUID(),kind:'item',code:'dynamite',expected_price_gold:25})).status).toBe(200);expect((await roomAPI(page,'/api/item-selection',{operation_id:randomUUID(),item_code:'dynamite'})).status).toBe(200)
 await play(page).click();await page.getByRole('button',{name:'Понятно, играть',exact:true}).click();await expect(page.locator('.game')).toHaveAttribute('data-phase','playing',{timeout:35_000});newMatch=(await roomAPI(page,'/api/state')).body.match_id
 const beforeDocuments=documents;deliver=true;await page.getByRole('button',{name:'Профиль',exact:true}).click();await expect(page.getByRole('dialog',{name:'Профиль',exact:true})).toContainText('34 золота');await expect(page.locator('.progress-heading')).toContainText('30 опыта');await expect(page.locator('.progress-level')).toContainText('2');await expect(page.locator('.game')).toHaveAttribute('data-phase','playing');await expect(page.locator('.quick-results')).toHaveCount(0);await page.screenshot({path:info.outputPath('controlled-late-active-profile.png')});
 const arenaBefore=await page.locator('.arena').boundingBox();await page.keyboard.press('Escape');await page.setViewportSize({width:390,height:844});const narrowArena=await page.locator('.arena').boundingBox();await page.getByRole('button',{name:'Профиль',exact:true}).click();expect((await page.locator('.progress-track').boundingBox())!.width).toBeGreaterThan(280);await page.screenshot({path:info.outputPath('battle-profile-390.png')});await page.keyboard.press('Escape');expect(await page.locator('.arena').boundingBox()).toEqual(narrowArena);await page.setViewportSize({width:1280,height:800});expect(await page.locator('.arena').boundingBox()).toEqual(arenaBefore)
 await page.waitForTimeout(3100);await page.getByRole('button',{name:'Применить предмет',exact:true}).click();await expect(page.locator('.quick-spectator')).toBeVisible({timeout:12_000});await page.getByRole('button',{name:'В меню',exact:true}).click();await expect(page.locator('.quick-home')).toBeVisible();await expect(page.locator('.quick-results')).toHaveCount(0)
 await page.locator('.quick-header button').first().click();await expect(page.getByRole('dialog',{name:'Профиль',exact:true})).toContainText('34 золота');await expect(page.locator('.quick-milestone')).toContainText('Награда получена: 1 кристалл.');await expect(page.locator('.progress-heading')).toContainText('30 опыта');expect(documents).toBe(beforeDocuments);expect(requests).toEqual([])
 await info.attach('controlled-late-delivery',{contentType:'application/json',body:JSON.stringify({kind:'UI-only prepared profile/old result delivered through HTTP route; not a durable award or real two-Finish timing test',oldMatch,newMatch,profile:{gold:34,crystals:1,xp:30,level:2,completed:100},notificationRequests:requests,documentReloads:documents-beforeDocuments})})
})
