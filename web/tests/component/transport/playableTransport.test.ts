import { participantName } from '../../../src/ui/participantName'
import { describe, expect, it } from 'vitest'
import Ajv2020 from 'ajv/dist/2020.js'
import { readFileSync } from 'node:fs'
import { decodeSnapshot, sendBounded, MAX_BUFFERED_BYTES, MAX_COMMAND_BYTES, MAX_SNAPSHOT_BYTES, reconnectDelay, retryAfterDelay, WireError } from '../../../src/network/playableTransport'

const snapshotSchema=JSON.parse(readFileSync(new URL('../../../../contracts/playable/snapshot-v1.schema.json',import.meta.url),'utf8'))
const validateSnapshot=new Ajv2020({strict:true,allErrors:true}).compile(snapshotSchema)
const frame = {
  protocol_version:1,type:'snapshot',phase:'playing',match_id:'own-match',arena_code:'fields-1',at_us:100_000,sequence:2,
  players:[{name:'Джо',character:'joe',color:'#abcdef',x:1,y:1,health:10,max_health:10,charges:1,capacity:1,speed:2500,carry:0,invulnerable_until_us:0,cursor:1,alive:true,camouflage:false,held:['right'],path:[{from_us:0,to_us:100_000,from_x:1,from_y:1,to_x:1.25,to_y:1}]}],
  bombs:[],fires:[],tiles:[{x:0,y:0,kind:'hard_wall'}],mines:[],smoke:[],equipment:{selected:'small-medkit',items:[{code:'small-medkit',uses:1,total:1}],action:{cursor:0}},
}
describe('playable transport boundary',()=>{
  it('keeps optional bot type schema and decoder boundaries aligned without guessing unknown labels',()=>{
    for(const kind of [undefined,'basic','a','b','future','',3,null,{},'x'.repeat(17)]) {
      const value={...frame,players:[{...frame.players[0],bot_type:kind}]}
      const valid=kind===undefined||typeof kind==='string'&&kind.length<=16
      expect(validateSnapshot(value),JSON.stringify(validateSnapshot.errors)).toBe(valid)
      if(valid) {
        const decoded=decodeSnapshot(JSON.stringify(value))
        expect(decoded.players[0].name).toBe(frame.players[0].name)
        if(kind==='future'||kind===''||kind===undefined)expect(participantName(decoded.players[0].name,decoded.players[0].bot_type)).toBe(frame.players[0].name)
      } else expect(()=>decodeSnapshot(JSON.stringify(value))).toThrow(WireError)
    }
  })
  it('accepts current and implicit v1 snapshots, allowing optional response additions',()=>{
    expect(decodeSnapshot(JSON.stringify({...frame,extra:{future:true}})).players[0].name).toBe('Джо')
    expect(decodeSnapshot(JSON.stringify({...frame,protocol_version:undefined})).sequence).toBe(2)
  })
  it('distinguishes an unsupported version from malformed data',()=>{
    try { decodeSnapshot(JSON.stringify({...frame,protocol_version:2}));throw new Error('accepted unknown version') }
    catch(error) { expect(error).toBeInstanceOf(WireError);expect((error as WireError).kind).toBe('version') }
    for(const value of ['{',null,JSON.stringify({...frame,equipment:null}),JSON.stringify({...frame,players:[{...frame.players[0],cursor:Number.MAX_SAFE_INTEGER+1}]}),JSON.stringify({...frame,players:[{...frame.players[0],held:['teleport']}]}),JSON.stringify({...frame,players:[frame.players[0],frame.players[0]]})]) expect(()=>decodeSnapshot(value)).toThrow(WireError)
  })
  it('bounds UTF-8 bytes, collections and nested movement paths before rendering',()=>{
    expect(()=>decodeSnapshot(JSON.stringify({...frame,padding:'я'.repeat(MAX_SNAPSHOT_BYTES/2)}))).toThrow(WireError)
    expect(()=>decodeSnapshot(JSON.stringify({...frame,players:Array.from({length:5},(_,i)=>({...frame.players[0],name:`p${i}`}))}))).toThrow(WireError)
    expect(()=>decodeSnapshot(JSON.stringify({...frame,players:[{...frame.players[0],path:[{...frame.players[0].path[0],to_us:-1}]}]}))).toThrow(WireError)
  })
  it('rejects coordinates outside the fixed arena before numeric scaling',()=>{
    for(const position of [{x:1e308,y:1},{x:-1e308,y:1},{x:1,y:1e308},{x:16.50001,y:1},{x:1,y:10.50001}]) {
      const value={...frame,players:[{...frame.players[0],...position}]}
      expect(validateSnapshot(value)).toBe(false)
      expect(()=>decodeSnapshot(JSON.stringify(value))).toThrow(WireError)
    }
    for(const position of [{x:-.5,y:-.5},{x:16.5,y:10.5}]) {
      const value={...frame,players:[{...frame.players[0],...position}]}
      expect(validateSnapshot(value),JSON.stringify(validateSnapshot.errors)).toBe(true)
      expect(()=>decodeSnapshot(JSON.stringify(value))).not.toThrow()
    }
  })
  it('stops before exceeding the browser byte budget and never queues a rejected command',()=>{
    const sent:string[]=[];const value={type:'move',direction:'right',pressed:false,cursor:2}
    const bytes=new TextEncoder().encode(JSON.stringify(value)).length
    const socket={readyState:1,bufferedAmount:MAX_BUFFERED_BYTES-bytes,send:(data:string|ArrayBufferLike|Blob|ArrayBufferView)=>sent.push(String(data))}
    expect(sendBounded(socket,value)).toBe(true);expect(sent).toHaveLength(1)
    socket.bufferedAmount++
    expect(sendBounded(socket,value)).toBe(false);expect(sent).toHaveLength(1)
    socket.bufferedAmount=0
    expect(sendBounded(socket,{type:'bad',value:'я'.repeat(MAX_COMMAND_BYTES)})).toBe(false)
    expect(sendBounded({...socket,readyState:3},value)).toBe(false)
    expect(sendBounded({...socket,send:()=>{throw new Error('closed during send')}},value)).toBe(false)
    expect(sent).toHaveLength(1)
  })
  it('backs failed attaches off to a bounded jittered interval',()=>{
    expect(reconnectDelay(0,0)).toBe(250);expect(reconnectDelay(1,0)).toBe(500)
    expect(reconnectDelay(100,1)).toBe(5250)
  })
  it('honors numeric and date Retry-After with finite lower and upper bounds',()=>{
    expect(retryAfterDelay('3',0)).toBe(3000)
    expect(retryAfterDelay('Thu, 01 Jan 1970 00:00:04 GMT',0)).toBe(4000)
    for(const value of [null,'bad','-1','0']) expect(retryAfterDelay(value,0)).toBe(1000)
    expect(retryAfterDelay('999999',0)).toBe(60_000)
  })
})
