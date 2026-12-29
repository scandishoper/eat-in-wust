import {readFileSync,existsSync} from 'node:fs'
import {runInNewContext} from 'node:vm'
import ts from 'typescript'
import {describe,it,expect,vi} from 'vitest'

function load(path:string,globals:Record<string,unknown>={}) {
  const exports:Record<string,any>={}
  runInNewContext(ts.transpileModule(readFileSync(new URL('../../miniprogram/'+path,import.meta.url),'utf8'),{compilerOptions:{module:ts.ModuleKind.CommonJS,target:ts.ScriptTarget.ES2017}}).outputText,{exports,require:()=>({}),Date,setTimeout,clearTimeout,...globals})
  return exports
}
const view=load('utils/meal-view.ts')
function meal(id:string,time='2026-10-07T04:18:00Z',photos=0) {
  return {id,dishId:'dish',dishName:'番茄鸡蛋面',locationText:'南苑 · 二楼',eatenAt:time,mealPeriod:'LUNCH',verdict:'GOOD',note:'原文',photos:Array.from({length:photos},(_,i)=>({id:id+'-'+i,mealRecordId:id,thumbnailUrl:'/private/'+id+'/'+i+'/thumbnail',mediumUrl:'/private/'+id+'/'+i+'/medium',displayUrl:'/private/'+id+'/'+i+'/display'}))}
}
function pageFor() {
  let definition:any,reset=()=>{}
  const service={
    getMealRecords:vi.fn(async(..._args:any[])=>({items:[meal('one',undefined,1)],nextCursor:null as string|null})),
    getMealOverview:vi.fn(async(..._args:any[])=>({month:'2026-10',total:1})),
    getMealPhotos:vi.fn(async(..._args:any[])=>({items:meal('one',undefined,1).photos,nextCursor:null as string|null})),
    mealRevision:()=>0,mealChangesSince:vi.fn((_revision:any)=>[] as any[]),deleteMealRecord:vi.fn()
  }
  const wx={navigateTo:vi.fn(),showToast:vi.fn(),showActionSheet:vi.fn(async()=>({tapIndex:0})),stopPullDownRefresh:vi.fn()}
  definition=load('pages/meal-records/meal-records-controller.ts',{wx,require:(path:string)=>path.includes('food-data-service')?service:path.includes('private-meal-session')?{observePrivateMealReset:(fn:()=>void)=>{reset=fn;return()=>{}}}:path.includes('api-client')?{ensureApiSession:async()=>{}}:view}).createMealRecordsController()
  const page:any={data:structuredClone(definition.data),setData(patch:any){Object.assign(this.data,patch)}}
  for(const [key,fn] of Object.entries(definition))if(typeof fn==='function')page[key]=fn.bind(page)
  page.onLoad({month:'2026-10'})
  return {page,service,wx,reset:()=>reset()}
}

describe('meal journal presentation',()=>{
  it('groups Shanghai dates correctly over midnight and keeps one rail for several meals',()=>{
    const groups=view.mealGroups([meal('a','2026-10-06T16:05:00Z'),meal('b','2026-10-06T16:00:00Z'),meal('c','2026-10-06T15:59:00Z')])
    expect(groups.map((g:any)=>[g.date,g.day,g.weekday,g.items.length])).toEqual([['2026-10-07','07','周三',2],['2026-10-06','06','周二',1]])
  })
  it('handles Shanghai year boundary independently of device timezone',()=>{
    expect(view.mealGroups([meal('a','2026-12-31T16:00:00Z')])[0]).toMatchObject({date:'2027-01-01',day:'01',weekday:'周五'})
    expect(view.mealJournalView([],'2026-12')).toMatchObject({monthLabel:'2026年12月',editionLabel:'十二月食事',monthFolio:'2026 · 12'})
  })
  it('uses at most two existing private photos from different meals, without inventing images',()=>{
    const records=[meal('text'),meal('a',undefined,3),meal('b',undefined,2),meal('c',undefined,1)]
    const result=view.mealJournalView(records,'2026-10')
    expect(result.coverPhotos.map((p:any)=>p.id)).toEqual(['a-0','b-0'])
    expect(result.groups[0].items[1].photos).toHaveLength(3)
    expect(view.mealJournalView([meal('text')],'2026-10').coverPhotos).toEqual([])
    expect(records[1]!.photos).toHaveLength(3)
  })
  it('does not derive a verdict, note or public image for minimal records',()=>{
    const record={...meal('minimal'),note:'',verdict:null,mealPeriod:null,locationText:''}
    expect(view.mealJournalView([record],'2026-10').groups[0].items[0]).toMatchObject({note:'',verdictLabel:'',timeLabel:'12:18',photos:[],locationText:''})
  })
  it('loads list/count only; album remains on demand',async()=>{
    const {page,service}=pageFor();await page.load()
    expect(page.data).toMatchObject({status:'normal',monthLabel:'2026年10月',editionLabel:'十月食事'})
    expect(page.data.coverPhotos).toHaveLength(1);expect(service.getMealRecords).toHaveBeenCalledOnce()
    expect(service.getMealOverview).toHaveBeenCalledOnce();expect(service.getMealPhotos).not.toHaveBeenCalled()
  })
  it('clears cover and timeline on empty month and offers retry on failure',async()=>{
    const {page,service}=pageFor();await page.load()
    service.getMealRecords.mockResolvedValue({items:[],nextCursor:null});service.getMealOverview.mockResolvedValue({month:'2026-10',total:0})
    await page.load();expect(page.data).toMatchObject({status:'empty',coverPhotos:[],groups:[]})
    service.getMealRecords.mockRejectedValueOnce(Error('offline'));await page.load();expect(page.data.status).toBe('error')
    await page.load();expect(page.data.status).toBe('empty')
  })
  it('account reset clears all derived photos and rejects an old response',async()=>{
    const {page,service,reset}=pageFor();await page.load()
    let done:any;service.getMealRecords.mockImplementationOnce(()=>new Promise(resolve=>{done=resolve}))
    const pending=page.load();await vi.waitFor(()=>expect(typeof done).toBe('function'));reset();done({items:[meal('old',undefined,1)],nextCursor:'old'})
    await pending;expect(page.data).toMatchObject({records:[],groups:[],coverPhotos:[],photos:[],nextCursor:null,photoCursor:null,gallery:false,status:'error'})
  })
  it('latest month wins even when the prior response arrives last',async()=>{
    const {page,service}=pageFor();let old:any
    service.getMealRecords.mockImplementationOnce(()=>new Promise(resolve=>{old=resolve}))
    const first=page.load();await vi.waitFor(()=>expect(typeof old).toBe('function'))
    page.data.month='2026-09'
    service.getMealRecords.mockResolvedValue({items:[meal('new','2026-09-07T04:00:00Z')],nextCursor:null})
    service.getMealOverview.mockResolvedValue({month:'2026-09',total:1})
    await page.load();old({items:[meal('old',undefined,1)],nextCursor:null});await first
    expect(page.data.monthLabel).toBe('2026年9月');expect(page.data.records.map((r:any)=>r.id)).toEqual(['new']);expect(page.data.coverPhotos).toEqual([])
  })
  it('pagination deduplicates IDs and merges same-day entries without duplicating date rails',async()=>{
    const {page,service}=pageFor();service.getMealRecords.mockResolvedValueOnce({items:[meal('a')],nextCursor:'next'})
    await page.load();service.getMealRecords.mockResolvedValueOnce({items:[meal('a'),meal('b',undefined,2)],nextCursor:null})
    await page.onReachBottom();expect(page.data.groups).toHaveLength(1);expect(page.data.groups[0].items).toHaveLength(2)
    expect(page.data.coverPhotos.map((p:any)=>p.id)).toEqual(['b-0'])
  })
  it('removing the last photo through an edit also clears the monthly cover',async()=>{
    const {page,service}=pageFor();await page.load()
    service.mealChangesSince.mockReturnValue([{id:'one',record:meal('one')}])
    await page.syncChanges();expect(page.data.coverPhotos).toEqual([]);expect(page.data.groups[0].items[0].photos).toEqual([])
  })
  it('album failure can retry and next page appends rather than resets',async()=>{
    const {page,service}=pageFor();await page.load();service.getMealPhotos.mockRejectedValueOnce(Error('offline'))
    await page.openPhotos();expect(page.data.photoError).toBe(true)
    service.getMealPhotos.mockResolvedValueOnce({items:meal('a',undefined,1).photos,nextCursor:'next'})
    await page.loadPhotos(true);service.getMealPhotos.mockResolvedValueOnce({items:meal('b',undefined,1).photos,nextCursor:null})
    await page.loadPhotos();expect(page.data.photos.map((p:any)=>p.id)).toEqual(['a-0','b-0'])
    page.closePhotos();expect(page.data.gallery).toBe(false)
  })
  it('keeps record/detail/review/discover and suggestions navigation',async()=>{
    const {page,wx}=pageFor();page.record();page.open({currentTarget:{dataset:{id:'record-id'}}});page.review();page.discover();await page.more()
    expect(wx.navigateTo.mock.calls.map((args:any)=>args[0].url)).toEqual(['/pages/meal-record-edit/meal-record-edit','/pages/meal-record-detail/meal-record-detail?id=record-id','/pages/meal-review/meal-review?month=2026-10','/pages/random/random','/pages/catalog-leads/catalog-leads'])
  })
  it('validates month input and prevents future and pre-2000 navigation',()=>{
    const {page}=pageFor();page.load=vi.fn()
    for(const value of ['1999-12','2999-01','2026-13','bad'])page.chooseMonth({detail:{value}})
    expect(page.load).not.toHaveBeenCalled()
    page.data.month='2000-01';page.changeMonth({currentTarget:{dataset:{step:-1}}});expect(page.load).not.toHaveBeenCalled()
  })
  it('keeps native scroll, image ratios, gated private media, and local assets',()=>{
    const template=readFileSync(new URL('../../miniprogram/pages/meal-records/meal-records.wxml',import.meta.url),'utf8')
    const styles=readFileSync(new URL('../../miniprogram/pages/meal-records/meal-records.wxss',import.meta.url),'utf8')
    expect(template).toContain('photo.mediumUrl : photo.thumbnailUrl')
    expect(template).not.toMatch(/cached-image|catchtouch|swiper|displayUrl/)
    expect(template).toContain('catchtap="actions"')
    expect(template).toContain('wx:if="{{item.photos.length}}"')
    expect(styles).toContain('padding-top:66.6667%')
    expect(styles).not.toMatch(/gradient|font-family|position:fixed/)
    for(const match of template.matchAll(/src="(\/images\/[^"]+)"/g))expect(existsSync(new URL('../../miniprogram'+match[1],import.meta.url))).toBe(true)
    const config=JSON.parse(readFileSync(new URL('../../miniprogram/pages/meal-records/meal-records.json',import.meta.url),'utf8'))
    expect(config.enablePullDownRefresh).toBe(true);expect(config.disableScroll).not.toBe(true)
  })
  it('overrides native 184px button defaults so the month row cannot be squeezed out',()=>{
    const styles=readFileSync(new URL('../../miniprogram/pages/meal-records/meal-records.wxss',import.meta.url),'utf8')
    expect(styles).toMatch(/\.journal-page \.journal-icon-button\s*\{[^}]*width:88rpx/)
    expect(styles).toMatch(/\.journal-page \.journal-text-button\s*\{[^}]*width:auto/)
    expect(styles).toMatch(/\.journal-month-label\s*\{[^}]*white-space:nowrap/)
  })
})
