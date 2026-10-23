import { expect, test } from 'vitest'
import { PlayableMotionRuntime, type MotionFrame } from '../../../src/game/runtime/playableMotion'

const tiles = Array.from({length:17*11},(_,index)=>({x:index%17,y:Math.floor(index/17),kind:'floor'}))
const frame = (atUS:number, ownX:number, opponentX:number):MotionFrame => ({matchID:'m1',sequence:atUS/50_000,atUS,tiles,bombs:[],players:[{name:'own',x:ownX,y:10,speed:2500,cursor:0,held:[],alive:true,carry:0},{name:'other',x:opponentX,y:0,speed:2500,cursor:0,held:[],alive:true,carry:0}]})

test('predicts own input immediately and buffers opponents independently', () => {
  const runtime = new PlayableMotionRuntime('own')
  runtime.ingest(frame(0,16,0),0)
  const sent = runtime.input({direction:'left',pressed:true},frame(0,16,0),10)
  expect(sent?.cursor).toBe(1)
  expect(runtime.render(frame(0,16,0),210).own?.x).toBe(15.5)
  runtime.ingest(frame(50_000,15.875,0.125),50)
  const rendered = runtime.render(frame(50_000,15.875,0.125),160)
  expect(rendered.opponents.get('other')?.x).toBeGreaterThan(0.125)
})

test('a delayed snapshot cannot rewind the input clock and lose key release', () => {
  const runtime = new PlayableMotionRuntime('own')
  const initial = frame(0,16,0)
  runtime.ingest(initial,0)
  runtime.input({direction:'left',pressed:true},initial,10)
  runtime.render(initial,100)
  const delayed = frame(50_000,15.9,0)
  delayed.players[0].cursor=1
  delayed.players[0].held=['left']
  runtime.ingest(delayed,110)
  runtime.input({direction:'left',pressed:false},delayed,111)
  const stopped=runtime.render(delayed,112).own
  expect(runtime.render(delayed,250).own).toEqual(stopped)
})

test('unacknowledged snapshots preserve the immediate local projection', () => {
  const runtime = new PlayableMotionRuntime('own')
  const initial=frame(0,16,0)
  runtime.ingest(initial,0)
  runtime.input({direction:'left',pressed:true},initial,10)
  runtime.render(initial,100)
  const newer=frame(50_000,16,0)
  expect(runtime.ingest(newer,110).own?.x).toBe(15.775)
})

test('missing snapshots bound prediction to 250ms and leave the corpse still', () => {
  const runtime = new PlayableMotionRuntime('own')
  const initial=frame(0,16,0)
  runtime.ingest(initial,0)
  runtime.input({direction:'left',pressed:true},initial,0)
  expect(runtime.render(initial,10_000).own?.x).toBe(15.375)
  const dead=frame(100_000,15.75,0)
  dead.players[0].alive=false
  runtime.ingest(dead,10_100)
  expect(runtime.render(dead,20_000).own).toEqual({x:15.75,y:10})
})

test('a late acknowledgement cannot replay the remaining turn before its authoritative time', () => {
  const runtime = new PlayableMotionRuntime('own')
  const initial=frame(0,16,0)
  runtime.ingest(initial,0)
  runtime.input({direction:'left',pressed:true},initial,10)
  runtime.input({direction:'left',pressed:false},initial,100)
  runtime.input({direction:'right',pressed:true},initial,100)
  runtime.render(initial,250)
  const acknowledged=frame(200_000,15.5,0)
  acknowledged.players[0].cursor=1
  acknowledged.players[0].held=['left']
  expect(runtime.ingest(acknowledged,300).own?.x).toBe(15.625)
})
