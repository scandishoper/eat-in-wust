import {readFileSync} from 'node:fs'
import {runInNewContext} from 'node:vm'
import ts from 'typescript'
import {describe,it,expect,vi} from 'vitest'
function pageFor(){let definition:any,epoch=0;const drafts=new Map();const service={getDiscussionRefreshToken:()=>0,saveCommentAsMeal:vi.fn(async()=>({id:'meal'})),createMealRecord:vi.fn(async()=>({id:'meal'})),createComment:vi.fn()};const wx={showToast:vi.fn(),showModal:vi.fn(async()=>({confirm:true}))};const state={saveMealDraft:(key:string,data:any)=>drafts.set(key,data),clearMealDraft:(key:string)=>drafts.delete(key)};const source=readFileSync(new URL('../../miniprogram/pages/dish-detail/dish-detail.ts',import.meta.url),'utf8');runInNewContext(ts.transpileModule(source,{compilerOptions:{module:ts.ModuleKind.CommonJS,target:ts.ScriptTarget.ES2017}}).outputText,{exports:{},Page:(v:any)=>definition=v,wx,require:(p:string)=>p.includes('food-data-service')?service:p.includes('meal-record-state')?state:p.includes('private-meal-session')?{privateMealEpoch:()=>epoch}:p.includes('meal-view')?{mealRequestKey:()=> 'stable-key'}:{}});const page:any={data:structuredClone(definition.data),setData(v:object){Object.assign(this.data,v)}};for(const [k,v]of Object.entries(definition))if(typeof v==='function')page[k]=v.bind(page);Object.assign(page.data,{dishId:'dish',mealDate:'2026-10-06',mealTime:'12:00',pendingMealCommentId:'comment'});return {page,service,drafts,wx,reset:()=>{epoch++}}}
describe('comment to private meal partial success',()=>{
  it('is opt-in and keeps a stable import key when secondary fails',async()=>{const {page,service,drafts}=pageFor();expect(page.data.saveToMeal).toBe(false);service.saveCommentAsMeal.mockRejectedValueOnce(Error('offline'));await page.retryMealImport();expect(page.data.pendingMealCommentId).toBe('comment');expect(drafts.has('comment-meal:dish')).toBe(true);await page.retryMealImport();expect(service.saveCommentAsMeal).toHaveBeenCalledTimes(2);expect(service.saveCommentAsMeal).toHaveBeenLastCalledWith('comment','stable-key',{eatenAt:'2026-10-06T04:00:00.000Z',verdict:null});expect(page.data.pendingMealCommentId).toBe('');expect(drafts.size).toBe(0);expect(service.createComment).not.toHaveBeenCalled()})
  it('rating-only selection records a private meal without creating an empty comment or deriving verdict',async()=>{const {page,service}=pageFor();Object.assign(page.data,{pendingMealCommentId:'',pendingMealRating:true,selectedRating:5});await page.retryMealImport();expect(service.createMealRecord).toHaveBeenCalledWith('dish','stable-key',{eatenAt:'2026-10-06T04:00:00.000Z',verdict:null});expect(service.createComment).not.toHaveBeenCalled()})
  it('late import completion cannot repopulate an account after switching',async()=>{const {page,service,reset,wx}=pageFor();let done:any;service.saveCommentAsMeal.mockImplementationOnce(()=>new Promise(resolve=>{done=resolve}));const pending=page.retryMealImport();reset();Object.assign(page.data,{pendingMealCommentId:'',mealVerdict:null});done({id:'old-meal'});await pending;expect(wx.showToast).not.toHaveBeenCalled();expect(page.data.pendingMealCommentId).toBe('')})
  it('lets user abandon only the failed secondary operation',async()=>{const {page,service,drafts}=pageFor();page.rememberMealImport();await page.dismissMealImport();expect(drafts.size).toBe(0);expect(page.data.pendingMealCommentId).toBe('');expect(service.createComment).not.toHaveBeenCalled();expect(service.saveCommentAsMeal).not.toHaveBeenCalled()})
})

describe('meal form native control sizing',()=>{
  it.each(['pages/meal-record-edit/meal-record-edit.wxss','pages/catalog-leads/catalog-leads.wxss'])('gives %s an explicit input content height',path=>{
    const styles=readFileSync(new URL('../../miniprogram/'+path,import.meta.url),'utf8');
    const inputRule=styles.match(/\.meal-(?:custom|page) input\s*\{([^}]+)\}/)?.[1]||'';
    expect(inputRule).toContain('height:96rpx');
    expect(inputRule).toContain('padding:0');
  })
  it('overrides native full-width buttons without removing the compact timeline action',()=>{
    const shared=readFileSync(new URL('../../miniprogram/styles/meal-records.wxss',import.meta.url),'utf8');
    const timeline=readFileSync(new URL('../../miniprogram/pages/meal-records/meal-records.wxss',import.meta.url),'utf8');
    expect(shared).toContain('.meal-page .meal-button {width:100%');
    expect(timeline).toContain('.meal-button.meal-record-button {width:152rpx');
  })
})
