import { test,expect } from '@playwright/test'
import { mkdirSync,writeFileSync } from 'node:fs'
import { createHash } from 'node:crypto'
import { resolve } from 'node:path'
import { economySQL,sqlLiteral } from './economy-fixtures'
import { roomAPI } from './rooms-helpers'

test('capture deterministic location previews from actual catalog arena tiles',async({browser,baseURL})=>{
 const records=[]
 for(const location of ['fields','castle']){
  const context=await browser.newContext({baseURL,viewport:{width:1280,height:800}})
  try{
   const pages=[await context.newPage(),await context.newPage()],names=['ThumbA'+location,'ThumbB'+location]
   for(let i=0;i<2;i++){
    const page=pages[i]!;await page.goto('/');await page.getByLabel('Имя игрока',{exact:true}).fill(names[i]!);await page.getByRole('button',{name:'Войти',exact:true}).click();await expect(page.locator('.quick-home')).toBeVisible()
    if(location==='castle')economySQL(`WITH changed AS(UPDATE profiles SET level=4,experience=120,version=version+1 WHERE nickname_display=${sqlLiteral(names[i]!)} RETURNING id)SELECT to_json(count(*)) FROM changed`,true)
   }
   const first=pages[0]!,second=pages[1]!
   const made=await roomAPI(first,'/api/rooms/create',{location_code:location,capacity:2});expect(made.status).toBe(200)
   const room=made.body.room?.id??made.body.room_id??(await roomAPI(first,'/api/state')).body.room.id
   expect((await roomAPI(second,'/api/rooms/join',{room_id:room})).status).toBe(200)
   expect((await roomAPI(first,'/api/arena',{arena_code:location+'-1'})).status).toBe(200)
   expect((await roomAPI(first,'/api/ready',{})).status).toBe(200);expect((await roomAPI(second,'/api/ready',{})).status).toBe(200)
   await expect(first.locator('.game')).toHaveAttribute('data-phase','countdown')
   await expect(first.locator('.tile-crate').first()).toBeVisible();await expect(first.locator('.tile-hard_wall').first()).toBeVisible()
   const arena=first.locator('.arena');await expect(arena).toBeVisible()
   const output=resolve('public/ui/location-previews');mkdirSync(output,{recursive:true})
   await arena.evaluate(element=>{(element as HTMLElement).style.width='680px';(element as HTMLElement).style.height='440px'})
   const bytes=await arena.screenshot({path:resolve(output,location+'.png'),style:'.hero,.bomb,.fire,.mine,.smoke-cloud,.classic-countdown,.result{visibility:hidden!important}'})
   const state=(await roomAPI(first,'/api/state')).body
   records.push({file:location+'.png',sha256:createHash('sha256').update(bytes).digest('hex'),arena_code:state.arena_code,seed:1,moment:'countdown before combat',source_base:'2b160c969e615f9e4c9a8158f884c62bbddc9079',capture:'real .arena screenshot; dynamic actors/countdown hidden only for capture',crop:'full 680x440 arena; UI applies object-fit crop',tiles:state.preview?.tiles})
  }finally{await context.close()}
 }
 writeFileSync(resolve('public/ui/location-previews/provenance.json'),JSON.stringify({command:'bash web/scripts/test-playable.sh gentle (PLAYABLE_GREP="deterministic location previews", owned TEST_DATABASE_URL; harness seed1)',records},null,2)+'\n')
})
