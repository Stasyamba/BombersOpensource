export type BattleEquipment={selected:string;items:{code:string;uses:number;total:number}[]|null}
export type BattleItemView={kind:'waiting'|'empty'|'unselected'|'ready'|'exhausted';code?:string;uses:number;total:number}
/** Only the frozen match inventory can describe this slot. No shop defaults. */
export function battleItemView(equipment?:BattleEquipment):BattleItemView{
 if(!equipment?.items)return{kind:'waiting',uses:0,total:0}
 if(!equipment.items.some(item=>item.total>0))return{kind:'empty',uses:0,total:0}
 const item=equipment.items.find(item=>item.code===equipment.selected&&item.total>0)
 if(!item)return{kind:'unselected',uses:0,total:0}
 return{kind:item.uses>0?'ready':'exhausted',...item}
}
