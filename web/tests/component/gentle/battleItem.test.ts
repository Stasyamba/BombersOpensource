import { describe,it,expect } from 'vitest'
import { battleItemView } from '../../../src/ui/gentle/battleItem'
describe('match item presentation never invents an owned medkit',()=>{
 it('waits for missing equipment/items',()=>{expect(battleItemView().kind).toBe('waiting');expect(battleItemView({selected:'small-medkit',items:null}).kind).toBe('waiting')})
 it('shows empty for unowned default',()=>expect(battleItemView({selected:'small-medkit',items:[{code:'small-medkit',total:0,uses:0}]})).toEqual({kind:'empty',total:0,uses:0}))
 it('requires an explicit choice when another item is owned',()=>expect(battleItemView({selected:'small-medkit',items:[{code:'small-medkit',total:0,uses:0},{code:'smoke',total:1,uses:1}]}).kind).toBe('unselected'))
 it('preserves bought item identity after exhaustion',()=>expect(battleItemView({selected:'smoke',items:[{code:'smoke',total:1,uses:0}]})).toEqual({kind:'exhausted',code:'smoke',total:1,uses:0}))
 it('only exposes the frozen selected stock',()=>expect(battleItemView({selected:'chameleon',items:[{code:'chameleon',total:2,uses:1}]})).toEqual({kind:'ready',code:'chameleon',total:2,uses:1}))
})
