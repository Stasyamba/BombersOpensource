import { test, expect } from '@playwright/test'
import { arenaFixture } from './fixture'

const menuSizes=[{width:1440,height:900},{width:390,height:844}]
test('approved Arena menus render from real components and authoritative fixture values',async({browser,baseURL},info)=>{
 for(const viewport of menuSizes){
  const context=await browser.newContext({baseURL,viewport,hasTouch:viewport.width===390}),page=await context.newPage(),fixture=await arenaFixture(page)
  try{
   await page.goto('/');await expect(page.locator('.quick-home')).toBeVisible();await expect(page.locator('.quick-hero-art img[data-art-mode=hd]')).toBeVisible();await page.evaluate(()=>document.fonts.ready)
   await page.screenshot({path:info.outputPath(`home-${viewport.width}.png`)})
   await expect(page.locator('.home-item')).toContainText('2 применения за матч')
   expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBe(viewport.width)
   await page.getByRole('button',{name:'Следующая локация',exact:true}).click();await page.locator('[data-location-code=castle]').click();await expect(page.locator('[data-location-code=castle]')).toHaveAttribute('aria-pressed','true')
   await page.screenshot({path:info.outputPath(`home-castle-${viewport.width}.png`)})
   for(const [name,selector]of[['profile','.quick-header button'],['heroes','.arena-hero-stand button'],['shop','.quick-secondary button:nth-child(2)']] as const){
    await page.locator(selector).first().click();await expect(page.locator('.quick-dialog[open]')).toBeVisible();await page.screenshot({path:info.outputPath(`${name}-${viewport.width}.png`)})
    if(name==='shop'){for(const tab of['Герои','Расцветки']){await page.getByRole('tab',{name:tab,exact:true}).click();await page.screenshot({path:info.outputPath(`${tab}-${viewport.width}.png`)})}}
    await page.keyboard.press('Escape')
   }
   await page.getByRole('button',{name:'Как играть',exact:true}).click();await page.screenshot({path:info.outputPath(`help-${viewport.width}.png`)});await page.keyboard.press('Escape')
   await page.getByRole('button',{name:'Играть с друзьями',exact:true}).click();await page.screenshot({path:info.outputPath(`friends-${viewport.width}.png`)})
   await page.getByRole('button',{name:'Создать комнату',exact:true}).click();await page.getByLabel('Вход по паролю',{exact:true}).check();await page.screenshot({path:info.outputPath(`friends-private-${viewport.width}.png`)})
   expect(fixture.calls.filter(c=>c.method==='POST')).toEqual([])
  }finally{await fixture.close();await context.close()}
 }
})

test('login keeps real validation, accessible label and compact brand composition',async({page},info)=>{
 await arenaFixture(page,false)
 for(const viewport of menuSizes){await page.setViewportSize(viewport);await page.goto('/');await page.evaluate(()=>document.fonts.ready);await page.locator('.login-preview img').evaluate((image:HTMLImageElement)=>image.decode());await page.screenshot({path:info.outputPath(`login-${viewport.width}.png`)});await expect(page.getByLabel('Имя игрока',{exact:true})).toBeVisible();const button=await page.getByRole('button',{name:'Войти',exact:true}).boundingBox();expect(button!.y+button!.height).toBeLessThan(viewport.height)}
})

test('real battle uses the full world, equal touch pairs and a separate touchable roster',async({browser,baseURL},info)=>{
 const context=await browser.newContext({baseURL,viewport:{width:1440,height:900},hasTouch:true}),page=await context.newPage(),fixture=await arenaFixture(page)
 try{
  await page.goto('/');await expect(page.locator('.quick-hero-art img[data-art-mode=hd]')).toBeVisible();fixture.play();await expect(page.locator('.game')).toHaveAttribute('data-connection','connected');await expect(page.locator('.arena')).toHaveAttribute('data-art-mode','hd')
  for(const viewport of[{width:1440,height:900},{width:844,height:390},{width:667,height:375},{width:390,height:844}]){
   await page.setViewportSize(viewport);await page.evaluate(()=>document.fonts.ready);await page.screenshot({path:info.outputPath(`battle-${viewport.width}.png`)})
   const arena=await page.locator('.arena').boundingBox(),field=await page.locator('.battle-field').boundingBox(),roster=await page.locator('.battle-roster').boundingBox()
   expect(Math.abs(arena!.width/17-arena!.height/11)).toBeLessThan(.02)
   if(viewport.width===844||viewport.width===667){
    const keys=await page.locator('.arena-direction-left button,.arena-direction-horizontal button').evaluateAll(es=>es.map(e=>e.getBoundingClientRect().toJSON()))
    expect(keys).toHaveLength(4);for(const key of keys){expect(key.width).toBeCloseTo(viewport.width===844?88:79,1);expect(key.height).toBe(56)}
    expect(roster!.y).toBeGreaterThanOrEqual(field!.y+field!.height);expect(roster!.height).toBe(44)
    expect((await page.locator('.arena-console-leave').boundingBox())!.y+44).toBeLessThanOrEqual(viewport.height)
    await page.locator('.battle-console-actions button').first().click();await expect(page.getByRole('dialog',{name:'Профиль',exact:true})).toBeVisible();await page.screenshot({path:info.outputPath(`battle-profile-${viewport.width}.png`)});await page.keyboard.press('Escape')
   }
   expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBe(viewport.width)
  }
 }finally{await fixture.close();await context.close()}
})
