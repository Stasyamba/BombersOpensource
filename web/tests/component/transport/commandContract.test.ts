import Ajv2020 from 'ajv/dist/2020.js'
import { readFileSync } from 'node:fs'
import { expect,it } from 'vitest'
const schema=JSON.parse(readFileSync(new URL('../../../../contracts/playable/command-v1.schema.json',import.meta.url),'utf8'))
const examples=JSON.parse(readFileSync(new URL('../../../../contracts/playable/command-v1.examples.json',import.meta.url),'utf8')) as {cases:{name:string;valid:boolean;wire:string}[]}
const validate=new Ajv2020({strict:true,allErrors:true}).compile(schema)
it.each(examples.cases)('shared Go/Web command boundary: $name',sample=>{
  let value:unknown
  try{value=JSON.parse(sample.wire)}catch{expect(sample.valid).toBe(false);return}
  expect(validate(value),JSON.stringify(validate.errors)).toBe(sample.valid)
})
