import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'
import { afterEach, describe, expect, it, vi } from 'vitest'
import * as filters from '../../miniprogram/services/multi-filter.js'

function deferred<T>() { let resolve!: (value:T)=>void; const promise=new Promise<T>(r=>{resolve=r});return {promise,resolve} }
function load(path:string, extras:Record<string,unknown>) {
 const source=readFileSync(new URL('../../miniprogram/'+path,import.meta.url),'utf8')
 runInNewContext(ts.transpileModule(source,{compilerOptions:{module:ts.ModuleKind.CommonJS,target:ts.ScriptTarget.ES2017}}).outputText,
  {exports:{},setTimeout,clearTimeout,console:{error:vi.fn(),warn:vi.fn()},...extras})
}
function page(kind:'search'|'random') {
 let def:any
 const service={getCanteens:vi.fn(async()=>[{id:'south',name:'南苑'}]),searchWithFilters:vi.fn(async(..._args:unknown[]):Promise<any>=>({dishes:[],stalls:[]})),randomWithFilters:vi.fn(async(_value:unknown,_exclude?:string):Promise<any>=>({id:'a',name:'面',tags:[],price:10}))}
 const wx={getStorageSync:vi.fn(),setStorageSync:vi.fn(),stopPullDownRefresh:vi.fn(),navigateTo:vi.fn()}
 load('pages/'+kind+'/'+kind+'.ts',{wx,Page:(v:any)=>def=v,require:(p:string)=>p.includes('multi-filter')?filters:p.includes('food-data-service')?service:p.includes('favorite-service')?{favoriteService:{getFavorites:()=>[]}}:p.includes('rating')?{formatRating:()=>''}:{}})
 const instance:any={data:structuredClone(def.data),setData(patch:object){Object.assign(this.data,patch)}}
 for(const [key,value] of Object.entries(def))if(typeof value==='function')instance[key]=value.bind(instance)
 return {instance,service,wx}
}
describe('filter page request lifecycle',()=>{
 afterEach(()=>vi.useRealTimers())
 it('search applies the confirmed draft, dismisses focus and ignores a late previous search',async()=>{
  const {instance:p,service}=page('search');const old=deferred<any>();service.searchWithFilters.mockReturnValueOnce(old.promise)
  const pending=p.runSearch('面');p.onFilterOpen();expect(p.data.inputFocused).toBe(false)
  const value={...filters.emptyFilter(),canteenIds:['south'],floorsByCanteen:{south:['s2']}}
  p.onApplyMultiFilter({detail:{value,summary:'南苑·二楼'}})
  await vi.waitFor(()=>expect(p.data.status).toBe('empty'))
  old.resolve({dishes:[{id:'stale'}],stalls:[]});await pending
  expect(p.data.dishResults).toEqual([]);expect(p.data.emptyTitle).toContain('所选范围')
  expect(service.searchWithFilters).toHaveBeenLastCalledWith('面',value)
 })
 it('preserves the 500ms debounce and cancels it when a filter is confirmed',async()=>{
  vi.useFakeTimers();const {instance:p,service}=page('search')
  p.onSearchInput({detail:{value:'面'}});await vi.advanceTimersByTimeAsync(499);expect(service.searchWithFilters).not.toHaveBeenCalled()
  p.onApplyMultiFilter({detail:{value:filters.emptyFilter(),summary:'不限'}})
  await vi.advanceTimersByTimeAsync(1);expect(service.searchWithFilters).toHaveBeenCalledOnce()
 })
 it('does not overwrite a confirmed scope with slow initial canteen metadata',async()=>{
  const {instance:p,service}=page('search');const late=deferred<any>();service.getCanteens.mockReturnValueOnce(late.promise)
  p.onLoad({canteenId:'south'});const value={...filters.emptyFilter(),canteenIds:['north','south']}
  p.onApplyMultiFilter({detail:{value,summary:'北苑、南苑'}})
  late.resolve([{id:'south',name:'南苑'}]);await Promise.resolve();await Promise.resolve()
  expect(p.data.multiFilter).toEqual(value)
 })
 it('random retries and pull refresh retain the current filters, not stale legacy single-select state',async()=>{
  const {instance:p,service,wx}=page('random');const value={...filters.emptyFilter(),canteenIds:['south'],categoryIds:['noodles'],budgetId:'under-15'}
  await p.onApplyMultiFilter({detail:{value,summary:''}});await p.onPullDownRefresh();p.onRetrySuggestion()
  await vi.waitFor(()=>expect(service.randomWithFilters).toHaveBeenCalledTimes(3))
  expect(service.randomWithFilters.mock.calls.every(call=>JSON.stringify(call[0])===JSON.stringify(value))).toBe(true)
  expect(wx.stopPullDownRefresh).toHaveBeenCalledOnce()
 })
 it('random never reuses an out-of-date dish or widens filters after an empty/error result',async()=>{
  const {instance:p,service}=page('random');const late=deferred<any>();service.randomWithFilters.mockReturnValueOnce(late.promise)
  const pending=p.loadSuggestion();service.randomWithFilters.mockResolvedValueOnce(undefined)
  await p.onApplyMultiFilter({detail:{value:{...filters.emptyFilter(),budgetId:'under-10'},summary:''}})
  late.resolve({id:'stale',tags:[]});await pending;expect(p.data.currentDish).toBeNull()
  service.randomWithFilters.mockRejectedValueOnce({statusCode:400})
  await p.onApplyMultiFilter({detail:{value:{...filters.emptyFilter(),budgetId:'under-15'},summary:''}})
  expect(p.data.suggestionError).toContain('暂未上线');expect(p.data.multiFilter.budgetId).toBe('under-15')
 })
 it('ignores random results after unload and clears in-progress swap timers',async()=>{
  vi.useFakeTimers();const {instance:p,service}=page('random');await p.loadSuggestion();p.onTapRandom();p.onUnload()
  await vi.advanceTimersByTimeAsync(500);expect(service.randomWithFilters).toHaveBeenCalledOnce()
  const late=deferred<any>();service.randomWithFilters.mockReturnValueOnce(late.promise)
  const pending=p.loadSuggestion();p.onUnload();late.resolve({id:'late',tags:[]});await pending;expect(p.data.currentDish).toBeNull()
 })
})

describe('independent search pagination',()=>{
 afterEach(()=>vi.useRealTimers())
 const dish=(id:string)=>({id,name:'牛肉面',price:12,stallName:'兰州拉面'})
 const first=()=>({dishes:[dish('a')],stalls:[{id:'s',name:'兰州拉面'}],total:5,searchVersion:1,dishPage:{total:3,nextOffset:1},stallPage:{total:2,nextOffset:1}})
 it('shows actual totals, appends only one group and retains filters',async()=>{
  const {instance:p,service}=page('search');service.searchWithFilters.mockResolvedValueOnce(first())
  p.data.multiFilter={...filters.emptyFilter(),canteenIds:['south'],floorsByCanteen:{south:['s2']}}
  await p.runSearch('牛肉 面');expect(p.data.totalCount).toBe(5);expect(p.data.exactTotals).toBe(true)
  const filter=p.data.multiFilter
  service.searchWithFilters.mockResolvedValueOnce({dishes:[dish('b'),dish('c')],stalls:[],searchVersion:1,dishPage:{total:3,nextOffset:null}})
  await p.onLoadMoreDishes()
  expect(service.searchWithFilters).toHaveBeenLastCalledWith('牛肉 面',filter,{type:'dishes',offset:1})
  expect(p.data.dishResults.map((x:any)=>x.id)).toEqual(['a','b','c']);expect(p.data.stallResults).toHaveLength(1)
  expect(p.data.totalCount).toBe(5);expect(p.data.nextDishOffset).toBeNull();expect(p.data.nextStallOffset).toBe(1)
 })
 it('deduplicates repeated IDs and does not fetch twice while loading',async()=>{
  const {instance:p,service}=page('search');service.searchWithFilters.mockResolvedValueOnce(first());await p.runSearch('面')
  const late=deferred<any>();service.searchWithFilters.mockReturnValueOnce(late.promise)
  const pending=p.onLoadMoreDishes();await p.onLoadMoreDishes();expect(service.searchWithFilters).toHaveBeenCalledTimes(2)
  late.resolve({dishes:[dish('a'),dish('b')],stalls:[],searchVersion:1,dishPage:{total:3,nextOffset:2}});await pending
  expect(p.data.dishResults.map((x:any)=>x.id)).toEqual(['a','b']);expect(p.data.loadingMoreDishes).toBe(false)
 })
 it('keeps existing cards on failure and retries the same offset',async()=>{
  const {instance:p,service}=page('search');service.searchWithFilters.mockResolvedValueOnce(first());await p.runSearch('面')
  service.searchWithFilters.mockRejectedValueOnce(new Error('offline'));await p.onLoadMoreStalls()
  expect(p.data.status).toBe('normal');expect(p.data.stallResults).toHaveLength(1);expect(p.data.stallPageError).toContain('重试')
  service.searchWithFilters.mockResolvedValueOnce({dishes:[],stalls:[{id:'s2',name:'新窗口'}],searchVersion:1,stallPage:{total:2,nextOffset:null}})
  await p.onLoadMoreStalls();expect(service.searchWithFilters).toHaveBeenLastCalledWith('面',p.data.multiFilter,{type:'stalls',offset:1})
  expect(p.data.stallPageError).toBe('');expect(p.data.stallResults).toHaveLength(2)
 })
 it('ignores pending pagination after typing another query, without resetting the new request state',async()=>{
  vi.useFakeTimers();const {instance:p,service}=page('search');service.searchWithFilters.mockResolvedValueOnce(first());await p.runSearch('面')
  const late=deferred<any>();service.searchWithFilters.mockReturnValueOnce(late.promise);const pending=p.onLoadMoreDishes()
  p.onSearchInput({detail:{value:'饭'}})
  late.resolve({dishes:[dish('late')],stalls:[],searchVersion:1,dishPage:{total:3,nextOffset:null}});await pending
  expect(p.data.status).toBe('typing');expect(p.data.dishResults).toEqual([]);expect(p.data.nextDishOffset).toBeNull()
  p.onUnload()
 })
 it('ignores pending pagination after clear/unload and preserves the chosen result tab',async()=>{
  for (const action of ['onClearSearch','onUnload','runSearch']) {
   const {instance:p,service}=page('search');service.searchWithFilters.mockResolvedValueOnce(first());await p.runSearch('面')
   const late=deferred<any>();service.searchWithFilters.mockReturnValueOnce(late.promise);const pending=p.onLoadMoreDishes()
   p[action]('');late.resolve({dishes:[dish('late')],stalls:[],searchVersion:1,dishPage:{total:3,nextOffset:null}});await pending
   expect(p.data.dishResults.some((x:any)=>x.id==='late')).toBe(false)
  }
  const {instance:p,service}=page('search');service.searchWithFilters.mockResolvedValueOnce(first());await p.runSearch('面')
  const late=deferred<any>();service.searchWithFilters.mockReturnValueOnce(late.promise);const pending=p.onLoadMoreDishes()
  p.onChangeResultFilter({detail:{id:'stalls'}})
  late.resolve({dishes:[dish('b')],stalls:[],searchVersion:1,dishPage:{total:3,nextOffset:null}});await pending
  expect(p.data.visibleDishResults).toEqual([]);expect(p.data.visibleStallResults).toHaveLength(1)
 })
 it('never invents totals/pagination for an older server or loops over a stale offset',async()=>{
  const {instance:p,service}=page('search');service.searchWithFilters.mockResolvedValueOnce({dishes:[dish('a')],stalls:[],total:999})
  await p.runSearch('面');expect(p.data.exactTotals).toBe(false);expect(p.data.totalCount).toBe(1)
  await p.onLoadMoreDishes();expect(service.searchWithFilters).toHaveBeenCalledOnce()
  service.searchWithFilters.mockResolvedValueOnce(first());await p.runSearch('面')
  service.searchWithFilters.mockResolvedValueOnce({dishes:[],stalls:[],searchVersion:1,dishPage:{total:3,nextOffset:1}})
  await p.onLoadMoreDishes();expect(p.data.dishPageError).toContain('重试')
 })
})

function entry() {
 let def:any;const sheet={open:vi.fn()};const wx={hideKeyboard:vi.fn()}
 const service={getCanteens:vi.fn(async()=>[{id:'south',name:'南苑'}]),getFloorsByCanteen:vi.fn(async(_id:string):Promise<any[]>=>[])}
 load('components/multi-filter/index.ts',{Component:(v:any)=>def=v,wx,getCurrentPages:()=>[{selectComponent:()=>sheet}],require:(p:string)=>p.includes('multi-filter')?filters:service})
 const c:any={data:{...structuredClone(def.data),value:filters.emptyFilter(),mode:'search',layout:'default',fixedCanteenId:''},triggerEvent:vi.fn(),setData(patch:object){Object.assign(this.data,patch)}}
 for(const [key,value] of Object.entries(def.methods))c[key]=(value as Function).bind(c)
 def.lifetimes.attached.call(c)
 return {c,def,service,sheet,wx}
}
describe('compact filter entry',()=>{
 it('ranking and random expose one filter button with a non-interactive condition summary',()=>{
  const template=readFileSync(new URL('../../miniprogram/components/multi-filter/index.wxml',import.meta.url),'utf8')
  const start=template.indexOf('<view wx:elif="{{mode === \'random\' || mode === \'reputation\'}}"')
  expect(start).toBeGreaterThan(-1)
  const unified=template.slice(start,template.indexOf('<view wx:else class="filter-bar">',start))
  expect(unified.match(/catchtap="onOpen"/g)).toHaveLength(1)
  expect(unified).toContain('<text>筛选</text>')
  expect(unified).toContain('{{presentation.summary}}</text>')
  expect(unified).not.toMatch(/data-section=|catchtap="onReset"|去哪吃|吃什么|多少钱/)
  expect(unified.match(/<text[^>]*class="filter-current"[^>]*>/)?.[0]).not.toMatch(/(?:bind|catch)tap/)
 })
 it.each(['random','reputation'])('%s single entry opens the full draft and preserves confirmed filters',mode=>{
  const {c,sheet}=entry();c.data.mode=mode
  const value={...filters.emptyFilter(),canteenIds:['south'],categoryIds:['noodles'],budgetId:mode==='random'?'under-10':'all'}
  c.data.value=value;c.onOpen()
  const request=sheet.open.mock.calls[0]![0]
  expect(request.mode).toBe(mode);expect(request.focus).toBe('scope');expect(request.value).toEqual(value)
  expect(c.triggerEvent).not.toHaveBeenCalledWith('change',expect.anything())
  request.apply(value,'南苑 · 粉面')
  expect(c.triggerEvent).toHaveBeenCalledWith('change',{value,summary:'南苑 · 粉面'})
 })
 it('opens a focused draft, hides the keyboard and only emits confirmed changes while attached',()=>{
  const {c,def,sheet,wx}=entry();c.onOpen({currentTarget:{dataset:{section:'budget'}}})
  const request=sheet.open.mock.calls[0]![0];expect(request.focus).toBe('budget');expect(wx.hideKeyboard).toHaveBeenCalledOnce()
  request.apply(filters.emptyFilter(),'不限');expect(c.triggerEvent).toHaveBeenCalledWith('change',{value:filters.emptyFilter(),summary:'不限'})
  c.triggerEvent.mockClear();def.lifetimes.detached.call(c);request.apply(filters.emptyFilter(),'不限');expect(c.triggerEvent).not.toHaveBeenCalled()
 })
 it('late name lookups cannot overwrite current floor labels',async()=>{
  const {c,service}=entry();await vi.waitFor(()=>expect(c.data.canteens).toHaveLength(1))
  const late=deferred<any[]>();service.getFloorsByCanteen.mockReturnValueOnce(late.promise)
  c.data.value={...filters.emptyFilter(),canteenIds:['south'],floorsByCanteen:{south:['s1']}};const pending=c.loadLabels()
  await vi.waitFor(()=>expect(service.getFloorsByCanteen).toHaveBeenCalledOnce())
  c.data.value=filters.emptyFilter();await c.loadLabels();late.resolve([{id:'s1',canteenId:'south',name:'一楼'}]);await pending
  expect(c.data.presentation.scopeLabel).toBe('全部食堂');expect(c.data.floors).toEqual([])
 })
 it('clears just the requested group; reset respects a fixed home hall',()=>{
  const {c}=entry();c.data.mode='home';c.data.fixedCanteenId='south';c.data.value={...filters.emptyFilter(),canteenIds:['south'],categoryIds:['rice'],floorsByCanteen:{south:['s1']}}
  c.onRemove({currentTarget:{dataset:{section:'category'}}})
  expect(c.triggerEvent.mock.calls.at(-1)?.[1].value).toEqual({...c.data.value,categoryIds:[]})
  c.onReset();expect(c.triggerEvent.mock.calls.at(-1)?.[1].value).toEqual({...filters.emptyFilter(),canteenIds:['south']})
 })
})
