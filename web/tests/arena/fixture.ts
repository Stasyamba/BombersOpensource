import type { Page, WebSocketRoute } from '@playwright/test'
import { readFileSync } from 'node:fs'
import type { Snapshot, Player, Tile } from '../../src/network/playableTransport'

/** Controlled HTTP/WS boundary around the real PlayableApp. No profile, DB,
 * live match, production URL, renderer substitute or screenshot is used. */
export async function arenaFixture(page: Page, loggedIn = true) {
  const catalog = JSON.parse(readFileSync('../content/releases/content-05.json', 'utf8'))
  const profile = { profile_id:'9544126a-bf1d-4e1d-bc8c-8da580ff602f',nickname:'Искра',character_code:'joe',level:4,experience:380,
    gold:2214,crystals:1,energy:34,ready:false,owned_characters:['joe','r2-d3','zombie'],owned_items:[{code:'small-medkit',uses:2}],
    selected_item_code:'small-medkit',character_colors:[],controls_intro_ack:'2026-11-19T10:00:00Z',shop_intro_state:2,shop_offer_state:2,
    quick_matches_completed:37,energy_recovery:{available_units:34,free_cap:40,refill_interval_ms:180000,reserved_units:0,next_unit_in_ms:102000,enough_for_entry_in_ms:0},
    progress:{next_level:5,experience_to_next_level:120,max_listed_level:10} }
  const match='86b820ac-c7ca-43e8-8ba4-168a7388317d'
  let phase='rooms',sequence=0,clock=Date.now(),result:object|null=null,room:object|null=null
  let addressedResult:object|null=null, controlConflict=false, socketAttempts=0, retainedPreview=false
  let overrides:Partial<Snapshot>={}, quickSearch:object|null=null, countdown:number|null=null
  const calls:{method:string;path:string;body:unknown}[]=[],commands:Record<string,unknown>[]=[],sockets=new Set<WebSocketRoute>()
  const tiles:Tile[]=catalog.maps[0].rows.flatMap((row:string,y:number)=>[...row].map((c,x)=>({x,y,kind:c==='#'?'hard_wall':c==='+'?'crate':'floor'})))
  const cleared=new Set(['2,2','13,2','11,8','2,8','4,2','12,8','1,5','2,5','3,5','4,5','2,4','2,6'])
  for(const tile of tiles)if(cleared.has(`${tile.x},${tile.y}`)&&tile.kind==='crate')tile.kind='floor'
  const actor=(name:string,character:string,x:number,y:number,color_code='default'):Player=>({name,character,x,y,color_code,color:'#ffc658',health:character==='zombie'?20:15,max_health:character==='zombie'?20:15,alive:true,charges:1,capacity:2,speed:2500,carry:0,cursor:0,held:[],camouflage:false,invulnerable_until_us:0,ordinary_power_cells:2,level:4,path:[],path_complete:true,applied_cursor:0,applied_at_us:0})
  const players=[actor('Искра','joe',2,2),actor('Тихий взрыв','r2-d3',13,2,'azure'),actor('Кекс','zombie',11,8),actor('Лис','joe',2,8,'scarlet')]
  players[0]!.health=10;players[3]!.health=5
  const frame=():Snapshot=>({protocol_version:1,type:'snapshot',phase:'playing',match_id:match,sequence:++sequence,at_us:56_000_000+(Date.now()-clock)*1000,
    arena_code:'fields-1',server_epoch_id:'arena-controlled-fixture',produced_at_ms:Date.now(),players,tiles,
    bombs:[{x:4,y:2,owner:'Искра',kind:'ordinary'},{x:12,y:8,owner:'Лис',kind:'ordinary'}],
    fires:[{x:2,y:5,sprite:'cross'},{x:1,y:5,sprite:'left'},{x:3,y:5,sprite:'horizontal'},{x:4,y:5,sprite:'right'},{x:2,y:4,sprite:'up'},{x:2,y:6,sprite:'down'}],
    mines:[],smoke:[],equipment:{selected:'small-medkit',items:[{code:'small-medkit',uses:1,total:2}],action:{cursor:0}},pickup_totals:{gold:4,capacity:0,power_cells:0,speed_milli_cells_per_second:0,healed_health:0},spiral:{active:false,starts_at_us:140_000_000},...overrides})
  const friendRoom={id:'f70ff481-6c4c-475d-b561-3dd7baa20f06',kind:'friend',short_code:'F7K2',title:'Вечерняя арена',location_code:'fields',private:true,capacity:4,started:false,member_count:2,arena_code:'fields-1'}
  const state=()=>({profile,protocol_version:1,phase,match_id:phase==='playing'||phase==='countdown'||retainedPreview?match:'',price:3,room,
    rooms:[friendRoom,{...friendRoom,id:'b0de0930-8ddd-4a6c-bb2b-1cdbde3317e1',title:'Ещё один матч',short_code:'A3M8',private:false,member_count:3}],
    players:room?[{nickname:'Искра',character_code:'joe',color:'#ffc658',ready:profile.ready,level:4},{nickname:'Тихий взрыв',character_code:'r2-d3',color:'#7cc7d9',ready:true,level:3}]:[],
    message:'',arena_code:'fields-1',arena_locked:false,last_result:result,quick_search:quickSearch,countdown_remaining_ms:countdown,preview:phase==='countdown'?frame():null})
  await page.route('**/c/*/api/**',async route=>{
    const request=route.request(),url=new URL(request.url()),path=url.pathname.slice(url.pathname.indexOf('/api/')),body=request.postDataJSON()
    calls.push({method:request.method(),path,body})
    if(path==='/api/state')return route.fulfill({status:loggedIn?200:401,json:loggedIn?state():{error:'Войди'}})
    if(path==='/api/catalog')return route.fulfill({json:catalog})
    if(path==='/api/telemetry/v1/config')return route.fulfill({json:{enabled:false}})
    if(path==='/api/rooms/leave'||path==='/api/rooms/quick/release'){phase='rooms';room=null;return route.fulfill({json:{}})}
    if(path==='/api/rooms/create'||path==='/api/rooms/join'){phase='gathering';room=friendRoom;return route.fulfill({json:{}})}
    if(path==='/api/ready'){profile.ready=true;return route.fulfill({json:{}})}
    if(path.startsWith('/api/results/')){
      const saved=addressedResult??result
      return route.fulfill({status:saved?200:404,json:saved??{error:'Результат не найден.'}})
    }
    return route.fulfill({json:{}})
  })
  await page.routeWebSocket('**/c/*/ws*',socket=>{
    socketAttempts++
    if(controlConflict){void socket.close({code:4409,reason:'control already attached'});return}
    sockets.add(socket)
    const send=()=>{if(phase==='playing')socket.send(JSON.stringify(frame()))}
    send();const timer=setInterval(send,50)
    socket.onMessage(message=>{const command=JSON.parse(String(message));commands.push(command);const own=players[0]!
      if(command.type==='move'){own.held=command.pressed?[command.direction]:own.held.filter(d=>d!==command.direction);own.cursor=command.cursor;own.applied_cursor=command.cursor}
    })
    socket.onClose(()=>{clearInterval(timer);sockets.delete(socket)})
  })
  return {calls,commands,profile,catalog,match,
    play:(kind:'quick'|'friend'='quick')=>{phase='playing';room={...friendRoom,kind};clock=Date.now()},
    updatePlayer:(index:number, patch:Partial<Player>)=>{Object.assign(players[index]!,patch)},
    countdown:(kind:'quick'|'friend'='quick')=>{phase='countdown';room={...friendRoom,kind};countdown=3000},
    cancelCountdown:()=>{phase='lobby';room=friendRoom;countdown=null;retainedPreview=true},
    rejectControl:()=>{controlConflict=true},
    socketAttempts:()=>socketAttempts,
    scene:(patch:Partial<Snapshot>)=>{overrides=patch},
    search:()=>{phase='rooms';quickSearch={search_id:'a0a5f753-9287-442e-a1db-15375eeb3d2a',status:'searching',elapsed_ms:12000,error:null,location_code:'fields',started_at:new Date().toISOString()}},
    home:()=>{phase='rooms';room=null;quickSearch=null},
    result:(value:object,keepRoom=false)=>{phase=keepRoom?'lobby':'rooms';room=keepRoom?friendRoom:null;result=value},
    publishAddressedResult:(value:object)=>{addressedResult=value},
    close:async()=>{for(const socket of sockets)await socket.close()},
  }
}
