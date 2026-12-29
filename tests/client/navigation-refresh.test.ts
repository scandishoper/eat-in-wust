import { readFileSync, existsSync } from 'node:fs'
import { createHash } from 'node:crypto'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'
import { describe, it, expect, vi } from 'vitest'

const read = (path:string) => readFileSync(new URL('../../miniprogram/'+path, import.meta.url),'utf8').replace(/\r\n/g,'\n')
function load(path:string, globals:Record<string,unknown>={}) {
  const exports:Record<string,any>={}
  runInNewContext(ts.transpileModule(read(path),{compilerOptions:{module:ts.ModuleKind.CommonJS,target:ts.ScriptTarget.ES2017}}).outputText,
    {exports,require:()=>({}),Date,setTimeout,clearTimeout,...globals})
  return exports
}
function instance(def:any, props:Record<string,unknown>={}) {
  const result:any={data:{...structuredClone(def.data),...props},setData(patch:object,callback?:()=>void){Object.assign(this.data,patch);callback?.()},triggerEvent:vi.fn()}
  for(const [key,value]of Object.entries(def.methods||def))if(typeof value==='function')result[key]=value.bind(result)
  return result
}
function shell(){
  let def:any
  const app={globalData:{mainTabIndex:0,reputationSection:'ranking'}}
  const nav=load('utils/main-navigation.ts'), share=load('utils/comment-share.ts')
  load('pages/main-tabs/main-tabs.ts',{Page:(v:any)=>def=v,getApp:()=>app,wx:{showShareMenu:vi.fn(),stopPullDownRefresh:vi.fn()},require:(path:string)=>path.includes('main-navigation')?nav:path.includes('comment-share')?share:{}})
  const page=instance(def), activated=vi.fn(),refresh=vi.fn()
  page.selectComponent=vi.fn(()=>({onTabActivated:activated,refreshForPullDown:refresh}));page.getTabBar=()=>({setSelected:vi.fn()})
  return {page,app,activated,refresh}
}
function feed(){
  let def:any
  const getDishFeed=vi.fn(async(..._args:any[]):Promise<any>=>({items:[{id:'a',cover:{mediumUrl:'medium'},image:'display'}],hasMore:true,nextCursor:'next'}))
  const favorites={getFavorites:vi.fn(()=>[] as any[]),addFavorite:vi.fn(()=>true),removeFavorite:vi.fn(()=>true)}
  const wx={navigateTo:vi.fn(),showToast:vi.fn()}
  load('components/home-dish-feed/index.ts',{Component:(v:any)=>def=v,wx,require:(p:string)=>p.includes('food-data-service')?{getDishFeed}:p.includes('favorite-service')?{favoriteService:favorites}:{createDishRecordSnapshot:(v:any)=>v}})
  const component=instance(def,{canteenId:''});def.lifetimes.attached.call(component)
  return {component,def,getDishFeed,favorites,wx}
}
function home(){
  let def:any
  const canteens=[{id:'canteen-a',name:'测试食堂',shortName:'测试'}]
  const stalls=[{id:'stall-a',name:'窗口甲',canteenId:'canteen-a',floorId:'floor-a',primaryCategory:'rice'}]
  const getCanteens=vi.fn(async()=>canteens)
  const snapshot={schemaVersion:1,version:'one',scope:'all',recommendationMode:'MANUAL',recommendations:[{id:'dish-a',name:'推荐菜',price:10,stallId:'stall-a'}],stalls}
  const getHomeFeed=vi.fn(async(..._args:any[]):Promise<any>=>({feed:snapshot,stale:false}))
  const peekHomeFeed=vi.fn((..._args:any[]):any=>undefined),isHomeFeedFresh=vi.fn(()=>true)
  const {homeRecommendationBatch}=load('services/home-feed-cache.ts')
  const getStallReputationRefreshToken=vi.fn(()=>0)
  const filter=load('services/multi-filter.ts'),wx={navigateTo:vi.fn(),showToast:vi.fn()}
  load('pages/home/home.ts',{Behavior:(v:any)=>{def=v;return v},wx,require:(p:string)=>p.includes('multi-filter')?filter:{getCanteens,getHomeFeed,peekHomeFeed,isHomeFeedFresh,homeRecommendationBatch,getStallReputationRefreshToken}})
  return {page:instance(def),getCanteens,getHomeFeed,peekHomeFeed,isHomeFeedFresh,snapshot,getStallReputationRefreshToken,wx}
}

describe('four-tab navigation and privacy',()=>{
  it('preserves old public review links instead of opening the new private journal',()=>{
    const {page,app}=shell();page.onLoad({tab:'2'})
    expect(page.data).toMatchObject({currentTab:1,reviewsReady:true,reputationSection:'reviews',mealReady:false})
    expect(app.globalData.mainTabIndex).toBe(1)
    page.onLoad({tab:'3'});expect(page.data.currentTab).toBe(0)
  })
  it('mounts each section only when needed and preserves it when switching back',()=>{
    const {page,app}=shell();page.setActiveTab(2)
    expect(page.data).toMatchObject({mealReady:true,reputationReady:false,reviewsReady:false})
    expect(page.selectComponent).toHaveBeenLastCalledWith('#main-tab-meal')
    page.onReputationSection({currentTarget:{dataset:{section:'reviews'}}})
    expect(page.selectComponent).toHaveBeenLastCalledWith('#main-tab-reviews')
    expect(app.globalData.reputationSection).toBe('reviews')
    page.onReputationSection({currentTarget:{dataset:{section:'ranking'}}})
    expect(page.data).toMatchObject({mealReady:true,reviewsReady:true,reputationReady:true})
    expect(page.selectComponent).toHaveBeenLastCalledWith('#main-tab-reputation')
  })
  it('refreshes only the active ranking/review/meal section',async()=>{
    const {page,refresh}=shell();page.setActiveTab(2);await page.onPullDownRefresh()
    expect(page.selectComponent).toHaveBeenLastCalledWith('#main-tab-meal');expect(refresh).toHaveBeenCalledOnce()
  })
  it('never shares a private tab route or an automatic screenshot',()=>{
    const {page}=shell()
    for(const tab of [0,1,2,3]){
      page.data.currentTab=tab
      const message=page.onShareAppMessage({}),timeline=page.onShareTimeline()
      expect(message.imageUrl).toBe('/images/demo-meal.png')
      expect(timeline.imageUrl).toBe(message.imageUrl)
      if(tab>1){expect(message.path).toBe('/pages/main-tabs/main-tabs?tab=0');expect(timeline.query).toBe('tab=0')}
    }
  })
  it('keeps public comment sharing targeted to the comment thread',()=>{
    const {page}=shell(), id='10000000-0000-4000-8000-000000000001'
    expect(page.onShareAppMessage({from:'button',target:{dataset:{shareCommentId:id}}}).path).toBe('/pages/comment-thread/comment-thread?id='+id)
  })
  it('opens the journal through the existing shell and retains the standalone month route',()=>{
    const app={globalData:{}},setActiveTab=vi.fn(),switchTab=vi.fn();let pages:any[]=[{route:'pages/main-tabs/main-tabs',setActiveTab}]
    const nav=load('utils/main-navigation.ts',{getApp:()=>app,getCurrentPages:()=>pages,wx:{switchTab}})
    nav.openMainTab(2);expect(setActiveTab).toHaveBeenCalledWith(2);expect(switchTab).not.toHaveBeenCalled()
    pages=[];nav.openMainTab(2);expect(switchTab).toHaveBeenCalledWith({url:'/pages/main-tabs/main-tabs'})
    const config=JSON.parse(read('app.json'))
    expect(config.pages).toContain('pages/meal-records/meal-records')
    expect(config.tabBar.list.map((v:any)=>v.text)).toEqual(['吃什么','口碑','饭迹','我的'])
    for(const item of config.tabBar.list)expect(config.pages).toContain(item.pagePath)
  })
  it('keeps the original page adapter using the same journal controller',()=>{
    let def:any;const controller={data:{month:'2026-10'},onShow:vi.fn()}
    load('pages/meal-records/meal-records.ts',{Page:(v:any)=>def=v,require:()=>({createMealRecordsController:()=>controller})})
    expect(def).toBe(controller)
  })
  it('coalesces journal activation and disposes its private reset listener on detach',async()=>{
    let def:any,done:any;const onLoad=vi.fn(),onUnload=vi.fn(),onShow=vi.fn(()=>new Promise(resolve=>{done=resolve}))
    load('components/tab-pages/meal-tab/index.ts',{Component:(v:any)=>def=v,require:()=>({createMealRecordsController:()=>({data:{},onLoad,onShow,onUnload,load:vi.fn()})})})
    const tab=instance(def);def.lifetimes.attached.call(tab);expect(onLoad).toHaveBeenCalledOnce()
    const first=tab.onTabActivated();await tab.onTabActivated();expect(onShow).toHaveBeenCalledOnce();done();await first
    def.lifetimes.detached.call(tab);expect(onUnload).toHaveBeenCalledOnce()
  })
  it('allows first-login setup to reset private state before fetching with the new session',async()=>{
    let reset:any,done:any;const getMealRecords=vi.fn(async()=>({items:[],nextCursor:null})),view=load('utils/meal-view.ts')
    const controller=load('pages/meal-records/meal-records-controller.ts',{require:(p:string)=>p.includes('private-meal-session')?{observePrivateMealReset:(fn:any)=>{reset=fn}}:p.includes('api-client')?{ensureApiSession:()=>new Promise(resolve=>{done=resolve})}:p.includes('food-data-service')?{getMealRecords,getMealOverview:async()=>({total:0}),mealRevision:()=>0}:view}).createMealRecordsController()
    const page=instance(controller);page.onLoad({});const pending=page.load();reset();done();await pending
    expect(getMealRecords).toHaveBeenCalledOnce();expect(page.data.status).toBe('empty');expect(page.data.records).toEqual([])
  })
  it('does not keep counting review exposure after the feed is hidden',()=>{
    let def:any;const disconnect=vi.fn(),dispose=vi.fn(),observe=vi.fn()
    load('components/comment-content/index.ts',{Component:(v:any)=>def=v,wx:{nextTick:(fn:any)=>fn()},require:()=>({isReadingContextAllowed:()=>true,observeReadingContext:()=>()=>{},readingExposure:()=>({dispose,update:vi.fn()})})})
    const card=instance(def,{active:true,comment:{id:'c',status:'approved',likeCount:0}})
    card.createIntersectionObserver=()=>({relativeToViewport(){return this},observe,disconnect})
    def.lifetimes.ready.call(card);expect(observe).toHaveBeenCalledOnce()
    card.data.active=false;def.observers.active.call(card)
    expect(dispose).toHaveBeenCalledOnce();expect(disconnect).toHaveBeenCalledOnce();expect(observe).toHaveBeenCalledOnce()
  })
})

describe('window-only home browsing',()=>{
  it('mounts only windows, without a hidden dish feed or mode/pagination callbacks',()=>{
    const xml=read('pages/home/home.wxml'),source=read('pages/home/home.ts')
    expect(read('components/multi-filter/index.wxml')).toContain('随便逛逛');expect(xml).toContain('mode="home"');expect(xml).toContain('<stall-card');expect(xml).toContain('<multi-filter')
    expect(xml).not.toMatch(/browseMode|home-browse-switch|home-dish-feed|全部窗口/)
    expect(source).not.toMatch(/browseMode|onBrowseMode|onBrowseMore|home-dish-feed/)
    expect(JSON.parse(read('components/tab-pages/home-tab/index.json')).usingComponents).not.toHaveProperty('home-dish-feed')
    expect(read('components/tab-pages/home-tab/index.wxml')).not.toContain('bindscrolltolower')
  })
  it('loads one public snapshot without per-window or full-catalog client requests',async()=>{
    const {page,getHomeFeed,wx}=home();await page.loadHome()
    expect(getHomeFeed).toHaveBeenCalledOnce();expect(getHomeFeed).toHaveBeenCalledWith(undefined,undefined)
    expect(page.data).toMatchObject({status:'normal',stallStatus:'normal'})
    expect(page.data.stalls.map((s:any)=>s.id)).toEqual(['stall-a']);expect(page.data.recommendationDishes[0].id).toBe('dish-a')
    page.onTapStallCard({detail:{id:'stall-a'}});expect(wx.navigateTo).toHaveBeenCalledWith({url:'/pages/stall-detail/stall-detail?stallId=stall-a'})
  })
  it('renders cached title/recommendations/windows before background revalidation',async()=>{
    const {page,getHomeFeed,peekHomeFeed,isHomeFeedFresh,snapshot}=home();let resolve:any
    peekHomeFeed.mockReturnValue(snapshot);isHomeFeedFresh.mockReturnValue(false)
    getHomeFeed.mockImplementationOnce(()=>new Promise(done=>{resolve=done}));await page.loadHome()
    expect(page.data.status).toBe('normal');expect(page.data.stallStatus).toBe('normal')
    resolve({feed:{...snapshot,version:'two',stalls:[]},stale:false});await vi.waitFor(()=>expect(page.data.stallStatus).toBe('empty'))
  })
  it('retries a failed first load and shows explicit cached/offline status',async()=>{
    const {page,getHomeFeed,snapshot}=home();getHomeFeed.mockRejectedValueOnce(Error('offline'))
    await page.loadHome();expect(page.data.status).toBe('error')
    getHomeFeed.mockResolvedValueOnce({feed:snapshot,stale:true});page.onRetry();await vi.waitFor(()=>expect(page.data.status).toBe('normal'))
    expect(page.data.homeIsStale).toBe(true);expect(getHomeFeed).toHaveBeenCalledTimes(2)
  })
  it('preserves filtering and refreshes windows on pull-down and changed ratings',async()=>{
    const {page,getHomeFeed,getStallReputationRefreshToken}=home();await page.loadHome()
    page.onApplyMultiFilter({detail:{value:{canteenIds:[],floorsByCanteen:{},categoryIds:['noodles'],budgetId:'all'},summary:'粉面'}})
    expect(page.data.stallStatus).toBe('empty');expect(getHomeFeed).toHaveBeenCalledOnce()
    await page.refreshForPullDown();expect(getHomeFeed).toHaveBeenLastCalledWith(undefined,true);expect(getHomeFeed).toHaveBeenCalledTimes(2)
    expect(page.data).toMatchObject({stallStatus:'empty',filterSummary:'粉面'})
    getStallReputationRefreshToken.mockReturnValue(1);page.onTabActivated()
    await vi.waitFor(()=>expect(getHomeFeed).toHaveBeenCalledTimes(3))
    page.onTabActivated();expect(getHomeFeed).toHaveBeenCalledTimes(3)
  })
  it('does not replace a new canteen window list with a late campus response',async()=>{
    const {page,getHomeFeed,snapshot}=home();let resolve:any
    getHomeFeed.mockImplementationOnce(()=>new Promise(done=>{resolve=done}));const old=page.loadHome()
    await vi.waitFor(()=>expect(getHomeFeed).toHaveBeenCalledOnce())
    page.data.selectedScopeId='canteen-a';await page.loadHome('canteen-a')
    expect(getHomeFeed).toHaveBeenLastCalledWith('canteen-a',undefined)
    resolve({feed:{...snapshot,stalls:[{id:'old-campus-stall'}]},stale:false});await old
    expect(page.data.stalls.map((s:any)=>s.id)).toEqual(['stall-a'])
  })
})

describe('standalone dish feed (not mounted by home)',()=>{
  it('loads only one small page and prefers the medium cover',async()=>{
    const {component,getDishFeed}=feed();await vi.waitFor(()=>expect(component.data.status).toBe('normal'))
    expect(getDishFeed).toHaveBeenCalledOnce();expect(getDishFeed).toHaveBeenCalledWith({canteenId:undefined,browseCategory:undefined,limit:20,cursor:undefined})
    expect(component.data.items[0].image).toBe('medium')
  })
  it('deduplicates pagination and refuses a non-advancing cursor',async()=>{
    const {component,getDishFeed}=feed();await vi.waitFor(()=>expect(component.data.status).toBe('normal'))
    getDishFeed.mockResolvedValueOnce({items:[{id:'a'},{id:'b'}],hasMore:true,nextCursor:'two'});await component.more()
    expect(component.data.items.map((v:any)=>v.id)).toEqual(['a','b'])
    getDishFeed.mockResolvedValueOnce({items:[{id:'c'}],hasMore:true,nextCursor:'two'});await component.more()
    expect(component.data.moreError).toBe(true);expect(component.data.items).toHaveLength(2)
  })
  it('does not repeatedly fetch the campus sample when there is no cursor',async()=>{
    const {component,getDishFeed,wx}=feed();await vi.waitFor(()=>expect(component.data.status).toBe('normal'))
    getDishFeed.mockResolvedValueOnce({items:[{id:'a'}],hasMore:true});await component.reload();await component.more()
    expect(getDishFeed).toHaveBeenCalledTimes(2);component.search();expect(wx.navigateTo).toHaveBeenCalledWith({url:'/pages/search/search'})
  })
  it('prevents a stale response from overwriting a newly selected canteen',async()=>{
    const {component,getDishFeed}=feed();await vi.waitFor(()=>expect(component.data.status).toBe('normal'))
    let done:any;getDishFeed.mockImplementationOnce(()=>new Promise(resolve=>{done=resolve}));const old=component.reload()
    component.data.canteenId='new';getDishFeed.mockResolvedValueOnce({items:[{id:'new'}],hasMore:false});await component.reload()
    done({items:[{id:'old'}],hasMore:false});await old;expect(component.data.items.map((v:any)=>v.id)).toEqual(['new'])
  })
  it('supports retry/empty and favorite updates without extra network requests',async()=>{
    const {component,getDishFeed,favorites}=feed();await vi.waitFor(()=>expect(component.data.status).toBe('normal'))
    favorites.getFavorites.mockReturnValue([{dishId:'a'}]);component.syncFavorites();expect(component.data.items[0].favorite).toBe(true);expect(getDishFeed).toHaveBeenCalledOnce()
    getDishFeed.mockRejectedValueOnce(Error('offline'));await component.reload();expect(component.data.status).toBe('error')
    getDishFeed.mockResolvedValueOnce({items:[],hasMore:false});await component.reload();expect(component.data.status).toBe('empty')
  })
  it('ignores responses after detach',async()=>{
    const {component,getDishFeed,def}=feed();await vi.waitFor(()=>expect(component.data.status).toBe('normal'))
    let done:any;getDishFeed.mockImplementationOnce(()=>new Promise(resolve=>{done=resolve}));const pending=component.reload();def.lifetimes.detached.call(component)
    done({items:[{id:'late'}],hasMore:false});await pending;expect(component.data.items).toEqual([])
  })
})

describe('preserved signature interactions',()=>{
  const hash=(value:string)=>createHash('sha256').update(value.trim()).digest('hex')
  it('keeps the title, recommendation markup and styles with the local dice icon',()=>{
    const xml=read('pages/home/home.wxml')
      .replace('    <view wx:if="{{homeIsStale}}" class="home-cache-notice" bindtap="onPullDownRefresh">暂时显示已缓存内容 · 点击刷新</view>\n','')
      .replace('wx:if="{{canRefreshRecommendations}}" ','').replace('wx:if="{{recommendationDishes.length}}" ','')
      .replace('      <view wx:else class="home-stall-state"><text class="home-stall-state__hint">这里暂时还没有推荐菜品，可以先逛逛窗口</text></view>\n','')
    const css=read('pages/home/home.wxss').replace('.home-cache-notice { color: var(--color-text-secondary); font-size: 24rpx; padding: 16rpx 0; }','')
    expect(hash(xml.slice(0,xml.indexOf('    <view class="section-header home-all-stalls-header">')))).toBe('adecb92022f31f4c34f63df655ff5520b9270be3ff383eeac9dd50f3d294ea93')
    expect(hash(css)).toBe('08a6b6a06d23bd24e5a47cc7b15960d54574d1abc0930b79bb2fbaf7f2270ea5')
  })
  it('keeps title wheel direction/animation methods unchanged',()=>{
    const source=read('pages/home/home.ts'),ast=ts.createSourceFile('home.ts',source,ts.ScriptTarget.Latest,true),blocks:string[]=[]
    const names=['buildScopeWheelItems','onScopeTouchStart','onScopeTouchMove','onScopeTouchEnd','onScopeTouchCancel','renderScopeWheel','animateScopeTo']
    // The only allowed change is preserving category filters on scope changes;
    // animation, gestures and title rendering must retain the original fingerprint.
    function visit(n:ts.Node){if((ts.isFunctionDeclaration(n)||ts.isMethodDeclaration(n))&&n.name&&names.includes(n.name.getText(ast)))blocks.push(n.getText(ast).replace("normalizeFilter({ ...emptyFilter(), categoryIds: this.data.multiFilter.categoryIds }, 'home', targetScope.canteenId || '')", 'emptyFilter()'));ts.forEachChild(n,visit)}
    visit(ast);expect(blocks).toHaveLength(names.length);expect(hash(blocks.join('\n'))).toBe('6ed2fe8ccbbb54ea98e9cff1f69d820a9986dc050258f854576a208efd7b9767')
  })
  it('has no global swipe and keeps all local page assets resolvable',()=>{
    expect(read('pages/main-tabs/main-tabs.wxml')).not.toMatch(/<swiper|bindtouchmove|catchtouchmove/)
    for(const path of ['pages/home/home.wxml','pages/meal-records/meal-records.wxml'])
      for(const match of read(path).matchAll(/src="(\/images\/[^"]+)"/g))expect(existsSync(new URL('../../miniprogram'+match[1],import.meta.url))).toBe(true)
  })
})
