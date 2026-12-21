import { expect,test,type Page } from '@playwright/test'
import { battle,groupRoom } from './rooms-helpers'
import { login } from './ui-helpers'

type Frame={ type:string;phase:string;sequence:number;at_us:number;players:{name:string;x:number;y:number;held:string[];ordinary_power_cells?:number;level:number;camouflage:boolean;invulnerable_until_us:number}[];spiral?:{starts_at_us:number;active:boolean};pickup_totals?:{capacity:number;power_cells:number;speed_milli_cells_per_second:number;healed_health:number;gold:number} }
test('original battle geometry, four authoritative players and held-input release when opening a panel',async({browser,baseURL},info)=>{
  const context=await browser.newContext({baseURL,viewport:{width:1280,height:900}})
  try{
    const pages:Page[]=[];const errors:string[]=[];let frame:Frame|undefined
    for(let index=0;index<4;index++){
      const page=await context.newPage();page.on('pageerror',e=>errors.push(e.message));pages.push(page)
      if(index===0)page.on('websocket',socket=>socket.on('framereceived',e=>{const value=JSON.parse(e.payload.toString());if(value.type==='snapshot')frame=value}))
      await login(page,`BattleGeometry${index}`)
    }
    await groupRoom(pages)
    for(const page of pages)await page.getByRole('button',{name:'Готов',exact:true}).click()
    await expect(pages[0].locator('.game')).toHaveAttribute('data-phase','countdown',{timeout:12_000})
    await expect(pages[0].getByRole('timer')).toBeVisible()
    await pages[0].screenshot({path:info.outputPath('battle-countdown.png'),fullPage:true})
    await battle(pages[0],4);await pages[0].evaluate(()=>document.fonts.ready)
    await expect(pages[0].locator('.classic-player')).toHaveCount(4)
    await expect.poll(()=>frame?.players.every(player=>player.ordinary_power_cells===1&&player.level===1)).toBe(true)
    expect(frame?.spiral).toEqual({starts_at_us:90_000_000,active:false})
    const arena=(await pages[0].locator('.arena').boundingBox())!
    const roster=(await pages[0].locator('.battle-roster').boundingBox())!
    const controls=(await pages[0].locator('.battle-toolbar').boundingBox())!
    expect(arena.x).toBeGreaterThanOrEqual(0)
    expect(arena.width).toBeGreaterThan(1000)
    expect(roster.x + roster.width).toBeLessThanOrEqual(1280)
    expect(Math.abs(arena.width/17-arena.height/11)).toBeLessThan(.02)
    expect(roster.x).toBeGreaterThan(arena.x+arena.width)
    expect(controls.y).toBeGreaterThan(arena.y+arena.height)
    expect(controls.y+controls.height).toBeLessThanOrEqual(900)
    const ownCard=pages[0].locator('.classic-player-own')
    await expect(ownCard).toHaveAccessibleName(/BattleGeometry0, ты.*Здоровье 15\/15/)
    await expect(ownCard.locator('.roster-name')).toHaveText('BattleGeometry0')
    await expect(ownCard.locator('.roster-own')).toHaveText('Ты')
    await expect(pages[0].locator('[data-hud="bombs"]')).toHaveAttribute('aria-description', '1/1')
    await expect(pages[0].locator('[data-hud="power"] b')).toHaveText('1')
    await pages[0].screenshot({path:info.outputPath('battle-desktop-four.png'),fullPage:true})
    const own=()=>frame!.players.find(player=>player.name==='BattleGeometry0')!
    const key=own().x<8?'ArrowRight':'ArrowLeft'
    await pages[0].bringToFront();await pages[0].keyboard.down(key)
    await expect.poll(()=>own().held).toContain(key==='ArrowRight'?'right':'left')
    await ownCard.click();await expect(pages[0].getByRole('dialog')).toBeVisible()
    await expect.poll(()=>own().held).toEqual([])
    const stopped=[own().x,own().y], before=frame!.at_us
    await expect.poll(()=>frame!.at_us).toBeGreaterThan(before + 250_000)
    expect([own().x,own().y]).toEqual(stopped)
    await pages[0].screenshot({path:info.outputPath('battle-own-profile.png'),fullPage:true})
    await pages[0].keyboard.press('Escape');await pages[0].keyboard.up(key)
    await expect(ownCard).toBeFocused()
    await pages[0].locator('.classic-player').filter({hasText:'BattleGeometry1'}).click()
    await expect(pages[0].getByRole('dialog')).toContainText('BattleGeometry1')
    await pages[0].keyboard.press('Escape');expect(errors).toEqual([])
  }finally{await context.close()}
})

test('controlled HUD wire gains coalesce once, survive reload without repetition and show unknown metadata',async({browser,baseURL})=>{
  const context=await browser.newContext({baseURL})
  try{
    const page=await context.newPage(),other=await context.newPage();let mode=0;const errors:string[]=[]
    page.on('pageerror',e=>errors.push(e.message))
    // Only HUD metadata is controlled. The real server's pickup semantics and
    // exact 90s boundary have independent world/actor tests; movement is intact.
    await page.routeWebSocket(url => url.pathname.endsWith('/ws'),client=>{
      const server=client.connectToServer();client.onMessage(message=>server.send(message))
      server.onMessage(message=>{
        const wire=JSON.parse(message.toString()) as Frame
        if(wire.type==='snapshot'&&wire.phase==='playing'&&mode){
          if(mode===4){delete wire.spiral;delete wire.pickup_totals;for(const p of wire.players)delete p.ordinary_power_cells}
          else{
            wire.pickup_totals={capacity:1,power_cells:2,speed_milli_cells_per_second:125,healed_health:3,gold:mode===1?7:8}
            const own=wire.players.find(p=>p.name==='BattleWireA')!;own.ordinary_power_cells=3
            if(mode===3){wire.spiral={starts_at_us:wire.at_us,active:true};own.camouflage=true;own.invulnerable_until_us=wire.at_us+3_000_000}
          }
        }
        client.send(JSON.stringify(wire))
      })
      client.onClose((code,reason)=>void server.close({code,reason}));server.onClose((code,reason)=>void client.close({code,reason}))
    })
    await login(page,'BattleWireA');await login(other,'BattleWireB');await groupRoom([page,other])
    for(const p of [page,other])await p.getByRole('button',{name:'Готов',exact:true}).click()
    await battle(page,2);mode=1
    await expect(page.locator('.pickup-feedback')).toContainText('Мощность +2')
    await expect(page.locator('.pickup-feedback')).toContainText('Здоровье +3')
    await expect(page.locator('.pickup-feedback')).toContainText('Золото +7')
    await expect(page.locator('[data-hud="power"] b')).toHaveText('3')
    await expect(page.locator('.pickup-feedback')).toHaveText('',{timeout:5000})
    await page.reload();await battle(page,2);await expect(page.locator('.pickup-feedback')).toHaveText('')
    mode=2;await expect(page.locator('.pickup-feedback')).toHaveText('Подобрано: Золото +1')
    mode=3;await expect(page.locator('[data-battle-spiral] b')).toHaveText('Идёт')
    await expect(page.locator('.battle-state')).toContainText('Неуязвим · Хамелеон')
    mode=4;await expect(page.locator('[data-battle-spiral] b')).toHaveText('—');await expect(page.locator('[data-hud="power"] b')).toHaveText('—')
    expect(errors).toEqual([])
  }finally{await context.close()}
})
