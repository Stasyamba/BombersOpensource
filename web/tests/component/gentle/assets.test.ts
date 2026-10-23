import { it,expect } from 'vitest'
import { readFileSync } from 'node:fs'
import { createHash } from 'node:crypto'
import { resolve } from 'node:path'
const fontRoot=resolve('src/ui/gentle/fonts')
function containsGlyph(bytes:Buffer,code:number){
 const tables=bytes.readUInt16BE(4);let cmap=0
 for(let i=0;i<tables;i++){const at=12+16*i;if(bytes.toString('ascii',at,at+4)==='cmap')cmap=bytes.readUInt32BE(at+8)}
 if(!cmap)return false
 for(let i=0;i<bytes.readUInt16BE(cmap+2);i++){
  const sub=cmap+bytes.readUInt32BE(cmap+4+8*i+4),format=bytes.readUInt16BE(sub)
  if(format===12){for(let g=0;g<bytes.readUInt32BE(sub+12);g++){const at=sub+16+12*g,start=bytes.readUInt32BE(at),end=bytes.readUInt32BE(at+4);if(code>=start&&code<=end&&bytes.readUInt32BE(at+8)+code-start!==0)return true}}
  if(format===4){const count=bytes.readUInt16BE(sub+6)/2,startAt=sub+16+2*count,deltaAt=sub+16+4*count,rangeAt=sub+16+6*count
   for(let s=0;s<count;s++){const start=bytes.readUInt16BE(startAt+2*s),end=bytes.readUInt16BE(sub+14+2*s);if(code<start||code>end)continue;const range=bytes.readUInt16BE(rangeAt+2*s),delta=bytes.readInt16BE(deltaAt+2*s),glyph=range?bytes.readUInt16BE(rangeAt+2*s+range+2*(code-start)):code;if(glyph&&((glyph+delta)&0xffff)!==0)return true}
  }
 }
 return false
}
it('pinned local font/OFL bytes match provenance and cover the actual Russian alphabet',()=>{
 const manifest=JSON.parse(readFileSync(resolve(fontRoot,'manifest.json'),'utf8'))
 for(const file of manifest.files){const data=readFileSync(resolve(fontRoot,file.file));expect(createHash('sha256').update(data).digest('hex')).toBe(file.sha256)
  if(file.file.endsWith('.ttf'))for(const char of 'АБВГДЕЁЖЗИЙКЛМНОПРСТУФХЦЧШЩЪЫЬЭЮЯабвгдеёжзийклмнопрстуфхцчшщъыьэюя')expect(containsGlyph(data,char.codePointAt(0)!)).toBe(true)
  else expect(data.toString()).toContain('SIL OPEN FONT LICENSE Version 1.1')
 }
})
it('arena previews are actual hashed captures with walls, crates and open corridors',()=>{
 const root=resolve('public/ui/location-previews'),manifest=JSON.parse(readFileSync(resolve(root,'provenance.json'),'utf8'))
 expect(manifest.records.map((r:{arena_code:string})=>r.arena_code)).toEqual(['fields-1','castle-1'])
 for(const record of manifest.records){expect(createHash('sha256').update(readFileSync(resolve(root,record.file))).digest('hex')).toBe(record.sha256);expect(record.seed).toBe(1);for(const kind of ['floor','crate','hard_wall'])expect(record.tiles.some((tile:{kind:string})=>tile.kind===kind)).toBe(true)}
})
