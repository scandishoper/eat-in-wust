import { describe, it, expect, vi } from 'vitest'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'
import { emptyFilter, normalizeFilter, filterQuery, randomCategoryQuery, matchesWindowFilter, clearFilterSection, describeFilter, hasRealFloors } from '../../miniprogram/services/multi-filter.js'

function sheet(){
 let definition:any
 const compile=(file:string)=>ts.transpileModule(readFileSync(new URL(file,import.meta.url),'utf8'),{compilerOptions:{module:ts.ModuleKind.CommonJS}}).outputText
 const exported:any={};runInNewContext(compile('../../miniprogram/services/multi-filter.ts'),{exports:exported})
 const services={getCanteens:vi.fn(async()=>[{id:'south',name:'南苑'},{id:'north',name:'北苑'},{id:'east',name:'东澜岸'}]),getFloorsByCanteen:vi.fn(async(id:string)=>[{id:id+'1',canteenId:id,name:'一楼',level:1},{id:id+'2',canteenId:id,name:'二楼',level:2}])}
 runInNewContext(compile('../../miniprogram/components/multi-filter-sheet/index.ts'),{exports:{},Component:(v:any)=>definition=v,require:(p:string)=>p.includes('food-data')?services:p.includes('dish-classification')?{DISH_BROWSE_CATEGORY_OPTIONS:[]}:exported})
 const instance:any={data:JSON.parse(JSON.stringify(definition.data)),setData(values:any){Object.assign(this.data,values)}}
 for(const [name,method] of Object.entries(definition.methods))instance[name]=(method as Function).bind(instance)
 return {instance,services,definition,empty:exported.emptyFilter,toggle:(kind:string,id:string,canteenId='')=>instance.toggle({currentTarget:{dataset:{kind,id,canteenId}}})}
}
describe('filter draft lifecycle',()=>{
 it('does not apply drafts on cancel and restores committed values on reopen',async()=>{
  const {instance,empty,toggle}=sheet();const apply=vi.fn();const value=empty();const request={value,mode:'search',fixedCanteenId:'',apply}
  await instance.open(request);toggle('canteen','south');instance.close();expect(apply).not.toHaveBeenCalled();expect(value.canteenIds).toEqual([])
  await instance.open(request);expect(instance.data.draft.canteenIds).toEqual([])
 })
 it('clears only the removed canteen floors and applies once',async()=>{
  const {instance,empty,toggle}=sheet();const apply=vi.fn();await instance.open({value:empty(),mode:'search',fixedCanteenId:'',apply})
  toggle('canteen','south');toggle('canteen','north');await instance.loadFloors('south');await instance.loadFloors('north');toggle('floor','south2','south');toggle('floor','north1','north');toggle('canteen','south');instance.apply();instance.apply()
  expect(apply).toHaveBeenCalledTimes(1);expect(apply.mock.calls[0]?.[0].floorsByCanteen).toEqual({north:['north1']})
 })
 it('reset keeps home canteen context and remains uncommitted until apply',async()=>{
  const {instance,empty,toggle}=sheet();const apply=vi.fn();await instance.open({value:empty(),mode:'home',fixedCanteenId:'south',apply})
  await instance.loadFloors('south');toggle('floor','south2','south');instance.reset();expect(apply).not.toHaveBeenCalled();instance.apply();expect(apply.mock.calls[0]?.[0]).toEqual({...empty(),canteenIds:['south']})
 })
 it('loads floors only after expansion, never for synthetic East Lan An',async()=>{
  const {instance,services,empty,toggle}=sheet();await instance.open({value:empty(),mode:'random',fixedCanteenId:'',apply:vi.fn()})
  expect(services.getFloorsByCanteen).not.toHaveBeenCalled()
  toggle('canteen','east');expect(instance.data.places.find((p:any)=>p.id==='east').showFloors).toBe(false)
  toggle('canteen','south');expect(services.getFloorsByCanteen).not.toHaveBeenCalled()
  instance.onExpandFloors({currentTarget:{dataset:{id:'south'}}})
  await vi.waitFor(()=>expect(instance.data.floorStates.south).toBe('normal'))
  expect(services.getFloorsByCanteen).toHaveBeenCalledOnce()
 })
 it('ignores stale metadata after close/reopen and does not apply on hide',async()=>{
  const {instance,services,definition,empty}=sheet();let resolve!:Function
  services.getCanteens.mockImplementationOnce(()=>new Promise(r=>{resolve=r}))
  const apply=vi.fn();const old=instance.open({value:empty(),mode:'home',fixedCanteenId:'',apply})
  instance.close();await instance.open({value:empty(),mode:'reviews',fixedCanteenId:'',apply})
  resolve([{id:'stale',name:'stale'}]);await old
  expect(instance.data.canteens.map((c:any)=>c.id)).not.toContain('stale')
  definition.pageLifetimes.hide.call(instance);instance.apply();expect(apply).not.toHaveBeenCalled()
 })
 it('retains selected floors on load failure and requires retry or explicit relaxation',async()=>{
  const {instance,services,empty}=sheet();services.getFloorsByCanteen.mockRejectedValueOnce(Error('offline'))
  const apply=vi.fn();await instance.open({value:{...empty(),canteenIds:['south'],floorsByCanteen:{south:['south2']}},mode:'search',fixedCanteenId:'',apply})
  expect(instance.data.canApply).toBe(false);instance.apply();expect(apply).not.toHaveBeenCalled()
  expect(instance.data.draft.floorsByCanteen.south).toEqual(['south2'])
  await instance.loadFloors('south');expect(instance.data.canApply).toBe(true);instance.apply()
  expect(apply.mock.calls[0]?.[0].floorsByCanteen.south).toEqual(['south2'])
 })
 it('does not let hidden or foreign floor IDs, or invalid categories enter the draft',async()=>{
  const {instance,empty,toggle}=sheet();await instance.open({value:empty(),mode:'search',fixedCanteenId:'',apply:vi.fn()})
  toggle('canteen','south');await instance.loadFloors('south');toggle('floor','south1','north');toggle('category','rice')
  toggle('canteen','missing');expect(instance.data.draft).toEqual({...empty(),canteenIds:['south']})
 })
 it('keeps multiple categories but just one budget; reputation and reviews omit floors',async()=>{
  const {instance,empty,toggle}=sheet();await instance.open({value:empty(),mode:'random',fixedCanteenId:'',apply:vi.fn()})
  toggle('category','rice');toggle('category','noodles');toggle('budget','under-15');toggle('budget','under-20')
  expect(instance.data.draft.categoryIds).toEqual(['rice','noodles']);expect(instance.data.draft.budgetId).toBe('under-20')
  for(const mode of ['reviews','reputation']) {
   await instance.open({value:{...empty(),canteenIds:['south'],floorsByCanteen:{south:['south2']}},mode,fixedCanteenId:'',apply:vi.fn()})
   expect(instance.data.places.every((p:any)=>!p.showFloors)).toBe(true);expect(instance.data.draft.floorsByCanteen).toEqual({})
  }
 })
})

describe('shared filter semantics',()=>{
 it('unions halls within scope, intersects scope/floor/category, never mixes another hall floor',()=>{
  const value={...emptyFilter(),canteenIds:['north','south'],floorsByCanteen:{south:['s2']},categoryIds:['rice','noodles']}
  const items=[{canteenId:'south',floorId:'s2',primaryCategory:'rice'},{canteenId:'north',floorId:'n1',primaryCategory:'noodles'},{canteenId:'south',floorId:'s1',primaryCategory:'rice'},{canteenId:'east',floorId:'e1',primaryCategory:'rice'},{canteenId:'south',floorId:'s2',primaryCategory:'drink'}]
  expect(items.map(i=>matchesWindowFilter(i,value))).toEqual([true,true,false,false,false])
 })
 it('canonicalizes the request and expands a single noodles UI choice to both server categories',()=>{
  const value={...emptyFilter(),canteenIds:['south','north','south'],floorsByCanteen:{south:['s2','s1','s2'],unused:['x']},categoryIds:['noodles','rice']}
  expect(JSON.parse(filterQuery(value).scopes)).toEqual([{canteenId:'north',floorIds:[]},{canteenId:'south',floorIds:['s1','s2']}])
  expect(randomCategoryQuery(value)).toBe('noodles,rice,rice-noodles')
 })
 it('preserves categories when title scope changes but discards floors from the old scope',()=>{
  const value=normalizeFilter({...emptyFilter(),categoryIds:['rice','noodles']},'home','north')
  expect(value).toEqual({...emptyFilter(),canteenIds:['north'],categoryIds:['rice','noodles']})
  expect(clearFilterSection({...value,floorsByCanteen:{north:['n1']}},'scope','home','north')).toEqual(value)
 })
 it('summarizes human names, exposes selective clearing and hides East Lan An floors',()=>{
  const value={...emptyFilter(),canteenIds:['south'],floorsByCanteen:{south:['s2']},categoryIds:['noodles'],budgetId:'under-15'}
  const info=describeFilter(value,'random',[{id:'south',name:'南苑'} as any],[{id:'s2',canteenId:'south',name:'二楼'} as any])
  expect(info.summary).toBe('南苑·二楼 · 粉面 · 15元内')
  expect(clearFilterSection(value,'floors','random')).toEqual({...value,floorsByCanteen:{}})
  expect(hasRealFloors({name:'东澜岸',floorIds:['compat','wrong']} as any)).toBe(false)
 })
})
