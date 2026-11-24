import{test,expect}from'@playwright/test'
import{artFixture,holdArtwork}from'./hd-art.helpers'
import{writeFileSync}from'node:fs'
import{policy}from'../../src/telemetry/playable/policy'
const percentile=(xs:number[],p:number)=>[...xs].sort((a,b)=>a-b)[Math.min(xs.length-1,Math.ceil(xs.length*p)-1)]??0

test('cold background HD preparation during an active legacy match stays within b97 frame and input noise',async({browser},info)=>{
 test.setTimeout(120_000)
 const runs:any[]=[],diagnostic=process.env.ART_PERF_DIAG==='1'
 for(let trial=0;trial<(diagnostic?1:3);trial++)for(const candidate of(diagnostic?[false]:[false,true])){
  const baseURL=candidate?'http://127.0.0.1:4362':'http://127.0.0.1:4363',context=await browser.newContext({baseURL,viewport:{width:1280,height:800},deviceScaleFactor:1}),page=await context.newPage()
  await page.addInitScript(()=>{
   const events=new Map<string,number>(),lags:number[]=[],frames:{t:number;x:number}[]=[]
   const state={running:false,lags,frames,readyAt:0,start:0,nativeMoves:0,eventTimes:[] as {at:number;pressed:boolean}[]}
   ;(window as any).artPerf=state
   for(const [kind,pressed]of[['keydown',true],['keyup',false]]as const)window.addEventListener(kind,e=>{const key=(e as KeyboardEvent).key;if(key==='ArrowRight'||key==='ArrowLeft'){const now=performance.now();events.set((key==='ArrowRight'?'right':'left')+':'+pressed,now);if(state.running){const stamp=e.timeStamp>now+1000?e.timeStamp-performance.timeOrigin:e.timeStamp;lags.push(now-stamp);state.eventTimes.push({at:now-state.start,pressed})}}},true)
   const send=WebSocket.prototype.send;WebSocket.prototype.send=function(data){try{const v=JSON.parse(String(data));if(v.type==='move'){state.nativeMoves++;const key=v.direction+':'+v.pressed,at=events.get(key);if(at!==undefined&&state.running){events.delete(key)}}}catch{}return send.call(this,data)}
   const frame=(t:number)=>{if(state.running){const hero=document.querySelector('.hero[data-character="r2-d3"]');if(hero)frames.push({t,x:hero.getBoundingClientRect().x});if(!state.readyAt&&document.querySelector('.arena')?.getAttribute('data-art-ready')==='true')state.readyAt=performance.now()-state.start}requestAnimationFrame(frame)};requestAnimationFrame(frame)
  })
  const hold=candidate?await holdArtwork(page):null,fixture=await artFixture(page)
  try{
   await page.goto('/');await expect(page.locator('.game')).toHaveAttribute('data-connection','connected');await page.bringToFront();await page.evaluate(()=>document.fonts.ready);fixture.moveRemote();await page.waitForTimeout(550)
   await page.evaluate(()=>{const s=(window as any).artPerf;s.start=performance.now();s.running=true})
   const release=candidate?setTimeout(()=>hold!.release(),1000):undefined
   const until=Date.now()+(diagnostic?1100:4300);let n=0;const endToEnd:number[]=[];let unresolved=0
   while(Date.now()<until){const key=n++%2?'ArrowLeft':'ArrowRight',before=fixture.commands.length,at=performance.now();await page.keyboard.down(key);await page.waitForTimeout(20);await page.keyboard.up(key);const move=fixture.commands.slice(before).find(c=>c.type==='move'&&c.pressed===true&&c.direction===(key==='ArrowRight'?'right':'left'));if(move&&typeof move.receivedAtMS==='number')endToEnd.push(move.receivedAtMS-at);else unresolved++;await page.waitForTimeout(165)}
   if(release)clearTimeout(release)
   const raw=await page.evaluate(()=>{const s=(window as any).artPerf;s.running=false;return{frames:s.frames,lags:s.lags,windowStart:s.start,eventTimes:s.eventTimes,resources:performance.getEntriesByType('resource').filter(e=>e.name.includes('/generated/art/hd-v1/')&&e.name.endsWith('.png')).map(e=>({name:e.name,start:e.startTime-s.start,end:(e as PerformanceResourceTiming).responseEnd-s.start,transferBytes:(e as PerformanceResourceTiming).transferSize})),nativeMoves:s.nativeMoves,readyAt:s.readyAt,cell:document.querySelector('.arena')!.getBoundingClientRect().width/17}})
   const intervals:number[]=[],residuals:number[]=[]
   for(let i=1;i<raw.frames.length;i++){const a=raw.frames[i-1]!,b=raw.frames[i]!,dt=b.t-a.t;intervals.push(dt);residuals.push(Math.abs((b.x-a.x)/raw.cell-1.5*dt/1000))}
   expect(raw.frames.length).toBeGreaterThan(diagnostic?40:180);expect(raw.lags.length).toBeGreaterThan(diagnostic?5:25);expect(endToEnd.length).toBeGreaterThan(diagnostic?2:12);expect(unresolved).toBe(0)
   if(candidate){expect(raw.resources).toHaveLength(70);expect(raw.resources.every(r=>r.end>1000&&r.end<4300)).toBe(true);const first=Math.min(...raw.resources.map(r=>r.end));expect(raw.eventTimes.filter(e=>e.at>=first&&e.at<=raw.readyAt).length).toBeGreaterThan(0);expect(raw.frames.filter(f=>f.t-raw.windowStart>=first&&f.t-raw.windowStart<=raw.readyAt).length).toBeGreaterThan(5);expect(hold!.requests()).toBe(70);expect(raw.readyAt).toBeGreaterThan(1000);expect(raw.readyAt).toBeLessThan(3800);await expect(page.locator('.arena')).toHaveAttribute('data-art-mode','legacy')}
   const summary={trial,candidate,frames:raw.frames.length,inputs:raw.lags.length,frameP95:percentile(intervals,.95),frameMax:Math.max(...intervals),frameGaps:intervals.filter(n=>n>policy.frameGapMS).length,inputP95:percentile(endToEnd,.95),inputMax:Math.max(...endToEnd),handlerP95:percentile(raw.lags,.95),handlerMax:Math.max(...raw.lags),resolvedDriverInputs:endToEnd.length,unresolvedDriverInputs:unresolved,nativePrototypeMoveHooks:raw.nativeMoves,receivedMoveCommands:fixture.commands.filter(c=>c.type==='move').length,jumps:residuals.filter(n=>n>policy.visibleJumpCells).length,residualP95:percentile(residuals,.95),readyAt:raw.readyAt,hdResponsesDuringWindow:raw.resources.length,hdBytes:raw.resources.reduce((n,r)=>n+r.transferBytes,0),eventsDuringPreparation:candidate?raw.eventTimes.filter(e=>e.at>=Math.min(...raw.resources.map(r=>r.end))&&e.at<=raw.readyAt).length:0,framesDuringPreparation:candidate?raw.frames.filter(f=>f.t-raw.windowStart>=Math.min(...raw.resources.map(r=>r.end))&&f.t-raw.windowStart<=raw.readyAt).length:0}
   runs.push({...summary,raw,endToEnd});console.log(JSON.stringify(summary))
  }finally{hold?.release();await context.close()}
 }
 if(diagnostic){const result={status:'DIAGNOSTIC_COLLECTED_NOT_PERFORMANCE_ACCEPTANCE',explanation:'routeWebSocket fixture moves bypass nativeprototype hook;actualeventhandleranddriver-to-mockWS countersarepositive',runs};if(process.env.ART_PERF_REPORT)writeFileSync(process.env.ART_PERF_REPORT,JSON.stringify(result,null,2));await info.attach('input-probe-diagnostic',{contentType:'application/json',body:JSON.stringify(result)});return}
 const baseline=runs.filter(r=>!r.candidate),candidate=runs.filter(r=>r.candidate),decision:any={}
 for(const key of['frameP95','inputP95','handlerP95','frameGaps','jumps']){const base=baseline.map(r=>r[key]),next=candidate.map(r=>r[key]),noise=Math.max(...base)-Math.min(...base),rounding=key.includes('P95')?.1:0;decision[key]={baseline:base,candidate:next,noise,delta:percentile(next,.5)-percentile(base,.5),limit:Math.max(...base)+noise+rounding,pass:percentile(next,.5)<=Math.max(...base)+noise+rounding}}
 const sourceBounds=candidate.every(r=>r.inputMax<policy.inputLateMS&&r.handlerMax<policy.inputLateMS&&r.frameP95<policy.frameGapMS),pass=Object.values(decision).every((d:any)=>d.pass)&&sourceBounds
 const result={status:pass?'PASS':'FAIL',kind:'threepairedcontrolledactualclientruns;exactb97vsHDcandidate;opponentlinearfixture+realkeyboard;inputP95isdriver-to-realclientInputControls-to-mockWSreceiptwithcommonNodeclockanddriveroverhead;handlerP95isbrowserDOMeventtimestampdelay;noGo/DBmechanicstest;onecoldHDloadinsideeachactivewindow',policy,decision,sourceBounds,runs}
 if(process.env.ART_PERF_REPORT)writeFileSync(process.env.ART_PERF_REPORT,JSON.stringify(result,null,2))
 await info.attach('active-load-comparison',{contentType:'application/json',body:JSON.stringify(result)});expect(pass,JSON.stringify(decision)).toBe(true)
})
