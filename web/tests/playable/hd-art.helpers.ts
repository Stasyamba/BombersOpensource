import { expect, type Page, type WebSocketRoute } from '@playwright/test'
import { readFileSync } from 'node:fs'
import type { Snapshot, Player } from '../../src/network/playableTransport'
import type { SavedResult } from '../../src/PlayableResults'

export const artEntries = (JSON.parse(readFileSync('public/generated/art/hd-v1/manifest.json','utf8')) as { assets: { id:string; url:string; width:number; height:number }[] }).assets
export async function artFixture(page: Page, initial: 'home' | 'playing' | 'friend' = 'playing') {
  let phase = initial === 'home' ? 'rooms' : initial === 'friend' ? 'gathering' : 'playing'
  let match = 'art-recovery-1', sequence = 0, baseUS = 1_000_000, clock = Date.now()
  let friend = initial === 'friend', ready = false, atLeast = 0, totalConnections = 0
  const commands: { type: string; [key: string]: unknown }[] = [], calls: string[] = [], sockets = new Set<WebSocketRoute>()
  let overrides: Partial<Snapshot> = {}
  let lastResult: SavedResult | undefined
  let movingSince: number | undefined
  let remoteDirection = '', smoke = false, alive = true, camouflage = false, invulnerable = false
  const profile = { nickname:'ArtQA',level:4,energy:40,experience:120,gold:0,crystals:0,ready:false,character_code:'fury-joe',owned_characters:['fury-joe','r2-d3','zombie'],owned_items:[],character_colors:[],shop_intro_state:2,shop_offer_state:2,controls_intro_ack:'2026-10-25T00:00:00Z' }
  const catalog = { locations:[{code:'fields',name:'Поля',required_level:1},{code:'castle',name:'Замок',required_level:4}],characters:[{code:'fury-joe',name:'Яростный Джо',max_health:15,price_gold:0,required_level:1},{code:'r2-d3',name:'R2-D3',max_health:15,price_gold:0,required_level:1},{code:'zombie',name:'Зомби',max_health:20,price_gold:0,required_level:1}],items:[],offers:[],maps:[],levels:[] }
  const room = () => ({ id:friend?'friend-art':'quick-art',kind:friend?'friend':'quick',title:'Комната проверки',location_code:'fields',capacity:4,member_count:1,short_code:'ART',arena_code:'fields-1',started:false,private:false })
  const player = (name: string, character: string, x: number, y: number): Player => ({ name,character,x:name==='Robo'&&movingSince?3+(Date.now()-movingSince)/1000*1.5:x,y:name==='Robo'&&movingSince?2:y,health:name==='ArtQA'&&!alive?0:15,max_health:15,charges:3,capacity:3,alive:name==='ArtQA'?alive:true,color:'#8f74cc',color_code:character==='zombie'?'azure':'default',cursor:0,held:name==='Robo'&&(movingSince||remoteDirection)?[movingSince?'right':remoteDirection]:[],speed:name==='Robo'&&movingSince?1500:2500,carry:0,invulnerable_until_us:name==='ArtQA'&&invulnerable?999_000_000:0,camouflage:name==='ArtQA'&&camouflage,path:[],path_complete:name==='Robo'&&movingSince?false:true,applied_cursor:0,applied_at_us:0,ordinary_power_cells:2,level:4 })
  const snapshot = (): Snapshot => {
    atLeast = Math.max(atLeast, baseUS+(Date.now()-clock)*1000)
    const fires = [['cross',8,5],['horizontal',7,5],['left',6,5],['horizontal',9,5],['right',10,5],['vertical',8,4],['up',8,3],['vertical',8,6],['down',8,7]] as const
    const frame: Snapshot = {type:'snapshot',protocol_version:1,phase:'playing',match_id:match,sequence:++sequence,at_us:atLeast,arena_code:'fields-1',players:[player('ArtQA','fury-joe',2,5),player('Robo','r2-d3',3,8),player('Zed','zombie',14,5)],tiles:Array.from({length:187},(_,i)=>({x:i%17,y:Math.floor(i/17),kind:i===18?'visible_bonus':i===90||i===96?'hard_wall':'floor',...(i===18?{bonus:'gold'}:{})})),bombs:[{kind:'ordinary',x:4,y:5,owner:'ArtQA'}],fires:fires.map(([sprite,x,y])=>({sprite,x,y})),mines:[{x:11,y:8,opacity:.8}],smoke:smoke?[{id:'cloud',x:13,y:2,starts_at_us:0,expires_at_us:130_000_000}]:[],equipment:{selected:'',items:[],action:{cursor:0}} }
    if(movingSince){const remote=frame.players.find(p=>p.name==='Robo')!;remote.path=[{from_us:frame.at_us-200_000,to_us:frame.at_us,from_x:Math.round((remote.x-.3)*40_000),from_y:80_000,to_x:Math.round(remote.x*40_000),to_y:80_000}];remote.path_complete=true}
    return {...frame,...overrides,match_id:match,sequence:frame.sequence,at_us:frame.at_us}
  }
  const state = () => ({protocol_version:1,profile:{...profile,ready},phase,match_id:phase==='playing'||phase==='countdown'?match:'',price:3,players:friend?[{nickname:'ArtQA',character_code:'fury-joe',color:'#8f74cc',ready,level:4}]:[],room:phase==='rooms'?null:room(),rooms:[{...room(),id:'friend-art',kind:'friend'}],arena_code:'fields-1',arena_locked:false,message:'',quick_search:null,last_result:lastResult})
  await page.route('**/c/*/api/**',async route => {
    const url=new URL(route.request().url()),endpoint=url.pathname.slice(url.pathname.indexOf('/api/'))
    calls.push(route.request().method()+' '+endpoint)
    if(endpoint==='/api/state')await route.fulfill({json:state()})
    else if(endpoint==='/api/catalog')await route.fulfill({json:catalog})
    else if(endpoint==='/api/telemetry/v1/config')await route.fulfill({json:{enabled:false}})
    else if(endpoint==='/api/rooms/join'||endpoint==='/api/rooms/create'){friend=true;phase='gathering';await route.fulfill({json:{room:room()}})}
    else if(endpoint==='/api/ready'){ready=true;await route.fulfill({json:{}})}
    else if(endpoint.startsWith('/api/results/')) {
      if (endpoint === '/api/results/' + lastResult?.match_id) await route.fulfill({json:lastResult})
      else await route.fulfill({status:404,json:{}})
    } else await route.fulfill({json:{}})
  })
  await page.routeWebSocket('**/c/*/ws*',socket => {
    sockets.add(socket)
    totalConnections++
    const send=()=>{if(phase==='playing')socket.send(JSON.stringify(snapshot()))}
    send();const timer=setInterval(send,50)
    socket.onMessage(message=>{try{commands.push({...JSON.parse(message.toString()),receivedAtMS:performance.now()})}catch{/* Only diagnostics; no production protocol handler. */}})
    socket.onClose(()=>{clearInterval(timer);sockets.delete(socket)})
  })
  return {calls,commands,connected:()=>sockets.size,totalConnections:()=>totalConnections,emit:(value:Partial<Snapshot>)=>{for(const socket of sockets)socket.send(JSON.stringify({...snapshot(),...value}))},moveRemote:()=>{movingSince=Date.now()},scene:(value:Partial<Snapshot>)=>{overrides=value},reconnect:()=>{for(const socket of sockets)void socket.close({code:1001,reason:'controlledrecovery'})},
    home:()=>{phase='rooms';friend=false},countdown:()=>{phase='countdown';friend=false},friend:()=>{phase='gathering';friend=true},
    play:(id=match,kind:'quick'|'friend'='quick')=>{phase='playing';friend=kind==='friend';if(id!==match){match=id;sequence=0}},
    energy:(units:number)=>{profile.energy=units},
    publishResult:(value:SavedResult)=>{lastResult=value},
    direction:(value:string)=>{remoteDirection=value},
    smokeAt:(us:number)=>{smoke=true;baseUS=us;clock=Date.now();atLeast=Math.max(atLeast,us)},
    states:(value:{alive?:boolean;camouflage?:boolean;invulnerable?:boolean})=>{alive=value.alive??alive;camouflage=value.camouflage??camouflage;invulnerable=value.invulnerable??invulnerable},
    refresh:async()=>{await expect.poll(()=>calls.filter(c=>c==='GET /api/state').length).toBeGreaterThan(0)},
  }
}

export async function holdArtwork(page: Page) {
  let release!: () => void, count=0
  const gate=new Promise<void>(resolve=>{release=resolve})
  await page.route('**/generated/art/hd-v1/**/*.png',async route=>{count++;await gate;try{await route.continue()}catch{/* A timed-out image may already be canceled. */}})
  return {release,requests:()=>count}
}

export async function verifyFireJoins(page: Page, dpr: number) {
  const arena=await page.locator('.arena').boundingBox()
  if(!arena)throw new Error('No arena')
  const clip={x:Math.floor(arena.x),y:Math.floor(arena.y),width:Math.ceil(arena.width+1),height:Math.ceil(arena.height+1)}
  const rects=await page.locator('.fire').evaluateAll(es=>es.map(e=>({sprite:(e as HTMLElement).dataset.sprite,r:e.getBoundingClientRect().toJSON()})))
  expect(rects).toHaveLength(9)
  const buffer=await page.screenshot({clip})
  const joins=[[2,1,'h'],[1,0,'h'],[0,3,'h'],[3,4,'h'],[6,5,'v'],[5,0,'v'],[0,7,'v'],[7,8,'v']] as const
  const result=await page.evaluate(async({src,rects,joins,clip,dpr})=>{
    const i=new Image();i.src=src;await i.decode();const c=document.createElement('canvas');c.width=i.width;c.height=i.height;const x=c.getContext('2d')!;x.drawImage(i,0,0);const rgba=x.getImageData(0,0,c.width,c.height).data
    const samples: {axis:string;count:number;bad:number;minRed:number;worst?:[number,number]}[]=[]
    for(const[a,b,axis]of joins){const A=rects[a]!.r,B=rects[b]!.r;let count=0,bad=0,minRed=255,worst:[number,number]|undefined
      const extent=axis==='h'?Math.min(A.height,B.height):Math.min(A.width,B.width)
      for(let p=Math.ceil(extent*dpr*.15);p<Math.floor(extent*dpr*.85);p++)for(const offset of[-1,0,1]){
        const xx=axis==='h'?Math.floor(((A.right+B.x)/2-clip.x)*dpr)+offset:Math.floor((A.x-clip.x)*dpr)+p
        const yy=axis==='v'?Math.floor(((A.bottom+B.y)/2-clip.y)*dpr)+offset:Math.floor((A.y-clip.y)*dpr)+p
        const red=rgba[(yy*c.width+xx)*4]!;count++;if(red<minRed){minRed=red;worst=[xx,yy]}if(red<160)bad++
      }samples.push({axis,count,bad,minRed,worst})
    }return{samples,total:samples.reduce((n,s)=>n+s.count,0),bad:samples.reduce((n,s)=>n+s.bad,0)}
  },{src:'data:image/png;base64,'+buffer.toString('base64'),rects,joins,clip,dpr})
  expect(result.bad,JSON.stringify(result.samples)).toBe(0)
  return{clip,rects,...result,png:buffer}
}
