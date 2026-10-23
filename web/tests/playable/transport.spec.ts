import Ajv2020 from 'ajv/dist/2020.js'
import { readFileSync } from 'node:fs'
import { expect,test,type BrowserContext,type Page } from '@playwright/test'
import { battle,groupRoom,roomAPI } from './rooms-helpers'

const snapshotSchema=JSON.parse(readFileSync(new URL('../../../contracts/playable/snapshot-v1.schema.json',import.meta.url),'utf8'))
const validateSnapshot=new Ajv2020({strict:true,allErrors:true}).compile(snapshotSchema)

type Frame={type:string;sequence:number;at_us:number;match_id:string;protocol_version?:number;players:{name:string;cursor:number;x:number;y:number}[]}
async function login(page:Page,name:string){
  await page.goto('/');await page.getByLabel('Имя игрока',{exact:true}).fill(name)
  await page.getByRole('button',{name:'Войти',exact:true}).click()
  await expect(page.locator('.profile')).toContainText(name)
}
async function routeWire(context:BrowserContext){
  let latest:Frame|undefined,attempts=0,inject:'version'|'malformed'|'coordinates'|undefined
  const sent:{type:string}[]=[],closes:number[]=[]
  await context.routeWebSocket(url=>url.pathname.endsWith('/ws'),client=>{
    attempts++;expect(new URL(client.url()).searchParams.get('v')).toBe('1')
    const server=client.connectToServer();let alive=true
    client.onMessage(message=>{sent.push(JSON.parse(message.toString()));server.send(message)})
    server.onMessage(message=>{
      if(!alive)return
      const frame=JSON.parse(message.toString()) as Frame
      if(frame.type==='snapshot'){if(!latest)expect(validateSnapshot(frame),JSON.stringify(validateSnapshot.errors)).toBe(true);latest=frame}
      if(inject){
        const fault=inject;inject=undefined
        client.send(fault==='version'?JSON.stringify({...frame,protocol_version:99}):fault==='coordinates'?JSON.stringify({...frame,players:frame.players.map((player,index)=>index===0?{...player,x:1e308}:player)}):'{"type":"snapshot","players":null}')
        return
      }
      client.send(message)
    })
    client.onClose((code,reason)=>{alive=false;if(code)closes.push(code);void server.close({code,reason})})
    server.onClose((code,reason)=>{alive=false;void client.close({code,reason})})
  })
  return {frame:()=>latest,attempts:()=>attempts,sent,closes,inject:(value:'version'|'malformed'|'coordinates')=>{inject=value}}
}
async function start(pages:Page[]){await groupRoom(pages);for(const page of pages)expect((await roomAPI(page,'/api/ready',{})).status).toBe(200);for(const page of pages)await battle(page,pages.length)}

test('transport: malformed snapshot reconnects, incompatible version stops retries until explicit reload',async({browser,baseURL},info)=>{
  const contexts=await Promise.all([browser.newContext({baseURL}),browser.newContext({baseURL})])
  try{
    const wire=await routeWire(contexts[0]),pages=await Promise.all(contexts.map(context=>context.newPage()))
    const errors:string[]=[];pages[0].on('pageerror',error=>errors.push(error.message))
    await login(pages[0],'TransportVersion');await login(pages[1],'TransportPeer')
    await start(pages);await expect.poll(()=>wire.frame()?.sequence??0).toBeGreaterThan(2)
    const matchID=wire.frame()!.match_id,firstSequence=wire.frame()!.sequence
    wire.inject('malformed')
    await expect.poll(()=>wire.closes.includes(4002)).toBe(true)
    await expect.poll(()=>wire.attempts()).toBeGreaterThan(1)
    await expect.poll(()=>wire.frame()?.sequence??0).toBeGreaterThan(firstSequence+5)
    await expect(pages[0].getByRole('status',{name:'Состояние соединения'})).toHaveCount(0)
    const beforeCoordinates=wire.attempts()
    wire.inject('coordinates')
    await expect.poll(()=>wire.closes.filter(code=>code===4002).length).toBe(2)
    await expect.poll(()=>wire.attempts()).toBe(beforeCoordinates+1)
    await expect(pages[0].getByRole('status',{name:'Состояние соединения'})).toHaveCount(0)
    expect(wire.frame()?.match_id).toBe(matchID)
    const attached=wire.attempts()
    wire.inject('version')
    await expect(pages[0].getByRole('button',{name:'Обновить игру',exact:true})).toBeVisible()
    await expect.poll(()=>wire.closes.includes(4406)).toBe(true)
    const sent=wire.sent.length
    await pages[0].keyboard.press('Space');await pages[0].waitForTimeout(1000)
    expect(wire.sent).toHaveLength(sent);expect(wire.attempts()).toBe(attached)
    await pages[0].screenshot({path:info.outputPath('transport-incompatible-version.png'),fullPage:true})
    await pages[0].getByRole('button',{name:'Обновить игру',exact:true}).click()
    await battle(pages[0],2)
    await expect.poll(()=>wire.attempts()).toBe(attached+1)
    await expect(pages[0].getByRole('status',{name:'Состояние соединения'})).toHaveCount(0)
    expect(wire.frame()?.match_id).toBe(matchID);expect(errors).toEqual([])
  }finally{await Promise.all(contexts.map(context=>context.close()))}
})

test('transport: browser buffer pressure stops sending while the other player continues, then resumes',async({browser,baseURL},info)=>{
  const contexts=await Promise.all([browser.newContext({baseURL}),browser.newContext({baseURL})])
  try{
    await contexts[0].addInitScript(()=>{
      const get=Object.getOwnPropertyDescriptor(WebSocket.prototype,'bufferedAmount')!.get!
      Object.defineProperty(WebSocket.prototype,'bufferedAmount',{configurable:true,get(){return (window as unknown as {transportPressure?:boolean}).transportPressure?128*1024:get.call(this)}})
      const close=WebSocket.prototype.close
      WebSocket.prototype.close=function(code?:number,reason?:string){
        const state=window as unknown as {transportCloses?:number[]};state.transportCloses??=[];if(code)state.transportCloses.push(code)
        close.call(this,code,reason)
      }
    })
    const peer=await routeWire(contexts[1]),pages=await Promise.all(contexts.map(context=>context.newPage()))
    let latest:Frame|undefined,attempts=0;const sent:{type:string}[]=[]
    pages[0].on('websocket',socket=>{
      if(!new URL(socket.url()).pathname.endsWith('/ws'))return
      attempts++
      socket.on('framesent',event=>sent.push(JSON.parse(event.payload.toString())))
      socket.on('framereceived',event=>{latest=JSON.parse(event.payload.toString()) as Frame})
    })
    const wire={frame:()=>latest,attempts:()=>attempts,sent}
    const errors:string[]=[];pages[0].on('pageerror',error=>errors.push(error.message))
    await login(pages[0],'TransportBuffer');await login(pages[1],'TransportBufferPeer');await start(pages)
    await expect.poll(()=>wire.frame()?.sequence??0).toBeGreaterThan(2)
    await expect(pages[0].getByRole('status',{name:'Состояние соединения'})).toHaveCount(0)
    const before=wire.sent.length,sequence=peer.frame()!.sequence,matchID=wire.frame()!.match_id
    await pages[0].evaluate(()=>{(window as unknown as {transportPressure:boolean}).transportPressure=true})
    await pages[0].keyboard.down('ArrowRight')
    await expect.poll(()=>pages[0].evaluate(()=>(window as unknown as {transportCloses?:number[]}).transportCloses?.includes(4001)??false)).toBe(true)
    expect(wire.sent).toHaveLength(before)
    await pages[0].keyboard.up('ArrowRight')
    await pages[0].evaluate(()=>{(window as unknown as {transportPressure:boolean}).transportPressure=false})
    await expect.poll(()=>wire.attempts()).toBeGreaterThan(1)
    await expect(pages[0].getByRole('status',{name:'Состояние соединения'})).toHaveCount(0)
    await expect.poll(()=>peer.frame()!.sequence).toBeGreaterThan(sequence+5)
    await pages[0].keyboard.down('ArrowRight');await pages[0].waitForTimeout(150);await pages[0].keyboard.up('ArrowRight')
    await expect.poll(()=>wire.sent.filter(event=>event.type==='move').length).toBeGreaterThan(0)
    expect(wire.frame()?.match_id).toBe(matchID);expect(errors).toEqual([])
    await pages[0].screenshot({path:info.outputPath('transport-buffer-recovered.png'),fullPage:true})
  }finally{await Promise.all(contexts.map(context=>context.close()))}
})

test('transport: Retry-After pauses state polling without losing the profile',async({page},info)=>{
  await login(page,'TransportHTTP');let requests=0;const times:number[]=[]
  await page.route('**/api/state',async route=>{
    requests++;times.push(Date.now())
    if(requests===1)await route.fulfill({status:503,headers:{'Retry-After':'2'},contentType:'application/json',body:JSON.stringify({error:'Сервер занят.',code:'server_busy'})})
    else await route.continue()
  })
  await expect(page.getByRole('status',{name:'Состояние соединения'})).toContainText('Сервер временно недоступен')
  await page.waitForTimeout(1100);expect(requests).toBe(1)
  await expect(page.getByRole('status',{name:'Состояние соединения'})).toHaveCount(0)
  expect(times[1]-times[0]).toBeGreaterThanOrEqual(1900)
  await expect(page.locator('.profile')).toContainText('TransportHTTP')
  await page.screenshot({path:info.outputPath('transport-http-recovered.png'),fullPage:true})
})

test('transport: HTTP version mismatch is visible before websocket upgrade',async({browser,baseURL},info)=>{
  const contexts=await Promise.all([browser.newContext({baseURL}),browser.newContext({baseURL})])
  try{
    const wire=await routeWire(contexts[0]),pages=await Promise.all(contexts.map(context=>context.newPage()))
    const errors:string[]=[];pages[0].on('pageerror',error=>errors.push(error.message))
    await login(pages[0],'TransportHandshake');await login(pages[1],'TransportHandshakePeer')
    await pages[0].route('**/api/state',async route=>{
      const response=await route.fetch(),body=await response.json()
      // An unknown version may have an entirely different body shape.
      await route.fulfill({response,json:body.phase==='playing'?{protocol_version:99}:body})
    })
    await groupRoom(pages)
    for(const page of pages)expect((await roomAPI(page,'/api/ready',{})).status).toBe(200)
    await battle(pages[1],2)
    await expect(pages[0].getByRole('button',{name:'Обновить игру',exact:true})).toBeVisible()
    expect(wire.attempts()).toBe(0)
    await pages[0].waitForTimeout(800);expect(wire.attempts()).toBe(0)
    await pages[0].screenshot({path:info.outputPath('transport-http-version.png'),fullPage:true})
    await pages[0].unroute('**/api/state')
    await pages[0].getByRole('button',{name:'Обновить игру',exact:true}).click()
    await battle(pages[0],2)
    await expect.poll(()=>wire.attempts()).toBe(1)
    expect(errors).toEqual([])
  }finally{await Promise.all(contexts.map(context=>context.close()))}
})
