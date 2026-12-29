import {readFileSync,existsSync} from 'node:fs'
import {runInNewContext} from 'node:vm'
import ts from 'typescript'
import {describe,expect,it,vi} from 'vitest'

const root='10000000-0000-4000-8000-000000000001', replyId='10000000-0000-4000-8000-000000000002'
function setup() {
  class ApiError extends Error { constructor(message:string,readonly statusCode=0,readonly code='NETWORK_ERROR'){super(message)} }
  const comment={ id:root,dishId:'dish-1',authorLabel:'作者',images:[],imageDisplayUrls:[] }
  const response={ comment,items:[],ownReplies:[],nextCursor:undefined }
  const services={setDiscussionReading:vi.fn(),getCommentReplyGroup:vi.fn(),getCommentThread:vi.fn(async()=>response),createCommentReply:vi.fn(async()=>({id:replyId,status:'pending'})),deleteMyReply:vi.fn(async()=>({deleted:true})),reportReply:vi.fn(async()=>({alreadyReported:false}))}
  const wx={showToast:vi.fn(),navigateTo:vi.fn(),previewImage:vi.fn(),hideKeyboard:vi.fn(),stopPullDownRefresh:vi.fn(),showModal:vi.fn(async()=>({confirm:true})),showActionSheet:vi.fn(async()=>({tapIndex:0}))}
  let definition:any
  let logout = () => {}
  const unsubscribe = vi.fn()
  const setDiscussionOpen = vi.fn()
  const source=readFileSync(new URL('../../miniprogram/components/discussion-panel/index.ts',import.meta.url),'utf8')
  runInNewContext(ts.transpileModule(source,{compilerOptions:{module:ts.ModuleKind.CommonJS,target:ts.ScriptTarget.ES2017}}).outputText,{
    exports:{},require:(path:string)=>path.includes('food-data-service')?services:path.includes('api-client')?{ApiClientError:ApiError,observeApiLogout:(callback:()=>void)=>{logout=callback;return unsubscribe}}:{COMMENT_REPORT_REASON_LABELS:{spam:'广告或刷屏'}},
    wx,Error,getCurrentPages:()=>[{getTabBar:()=>({setDiscussionOpen})}],Component:(value:any)=>{definition=value},
  })
  const page:any={data:structuredClone(definition.data),setData(values:object){Object.assign(this.data,values)}}
  for(const [key,value] of Object.entries(definition.methods)) if(typeof value==='function') page[key]=value.bind(page)
  page.setData({commentId:root,composerOpen:true,visible:true})
  definition.lifetimes.attached.call(page)
  return {page,services,wx,ApiError,comment,response,logout:()=>logout(),detach:()=>definition.lifetimes.detached.call(page),unsubscribe,setDiscussionOpen}
}
describe('native discussion client',()=>{
  it('rejects stale pagination after refreshing the same discussion',async()=>{
    const {page,services,response}=setup();await page.loadThread()
    page.data.groups=[{id:replyId,root:null,items:[],nextCursor:'c',loading:false}]
    let resolve:any;services.getCommentReplyGroup.mockImplementationOnce(()=>new Promise(r=>{resolve=r}))
    const pending=page.onExpandGroup({currentTarget:{dataset:{id:replyId}}})
    services.getCommentThread.mockResolvedValueOnce({...response,groups:[],items:[]} as any)
    await page.loadThread();resolve({id:replyId,root:null,items:[{id:'stale'}]});await pending
    expect(page.data.groups).toEqual([]);expect(page.data.replies).toEqual([])
  })
  it('expands only the selected branch, preserves real recipients and flattens deeper descendants',async()=>{
    const {page,services,response}=setup()
    const parent={id:replyId,commentId:root,branchRootId:replyId,authorLabel:'甲',content:'一级',status:'approved',createdAt:Date.now()}
    const child={...parent,id:'child',replyToReplyId:replyId,authorLabel:'乙',content:'二级'}
    const deep={...parent,id:'deep',replyToReplyId:'child',authorLabel:'丙',content:'更深但仍在二级'}
    services.getCommentThread.mockResolvedValueOnce({...response,groups:[{id:replyId,root:parent,items:[child],replyCount:3,nextCursor:'branch-cursor'}],items:[parent,child]} as any)
    await page.loadThread()
    services.getCommentReplyGroup.mockResolvedValueOnce({id:replyId,root:parent,items:[child,deep],replyCount:2})
    await page.onExpandGroup({currentTarget:{dataset:{id:replyId}}})
    expect(services.getCommentReplyGroup).toHaveBeenCalledWith(root,replyId,'branch-cursor')
    expect(page.data.groups[0].visibleItems.map((r:any)=>r.id)).toEqual(['child','deep'])
    expect(page.data.groups[0].visibleItems[1].replyToReplyId).toBe('child')
    page.openComposer('deep');expect(page.data.replyToReplyId).toBe('deep')
    page.onCollapseGroup({currentTarget:{dataset:{id:replyId}}});expect(page.data.groups[0].expanded).toBe(false)
  })
  it('does not let a branch response repopulate a closed sheet',async()=>{
    const {page,services}=setup();await page.loadThread()
    page.data.groups=[{id:replyId,root:null,items:[],nextCursor:'c',loading:false}]
    let resolve:any;services.getCommentReplyGroup.mockImplementationOnce(()=>new Promise(r=>{resolve=r}))
    const pending=page.onExpandGroup({currentTarget:{dataset:{id:replyId}}});page.close()
    resolve({id:replyId,root:null,items:[{id:'late'}]});await pending
    expect(page.data.groups[0].items).toEqual([])
  })
  it('hides the custom tab bar only while a sheet is open and restores on close/logout/detach',async()=>{
    const {page,setDiscussionOpen,logout,detach}=setup()
    await page.open({id:root});expect(setDiscussionOpen).toHaveBeenLastCalledWith(true)
    page.close();expect(setDiscussionOpen).toHaveBeenLastCalledWith(false)
    await page.open({id:root});logout();expect(setDiscussionOpen).toHaveBeenLastCalledWith(false)
    await page.open({id:root});detach();expect(setDiscussionOpen).toHaveBeenLastCalledWith(false)
  })
  it('keeps drafts separate by discussion and recipient, without persistent storage',async()=>{
    const {page}=setup();await page.open({id:root,compose:true})
    page.onInput({detail:{value:'给原作者'}})
    page.data.replies=[{id:replyId,authorLabel:'同学',status:'approved'}]
    page.openComposer(replyId);expect(page.data.draft).toBe('')
    page.onInput({detail:{value:'给回复者'}})
    page.openComposer('');expect(page.data.draft).toBe('给原作者')
    page.openComposer(replyId);expect(page.data.draft).toBe('给回复者')
    page.close();await page.open({id:'another',compose:true});expect(page.data.draft).toBe('')
    page.close();await page.open({id:root,compose:true});expect(page.data.draft).toBe('给原作者')
  })
  it('does not let a late response replace the newly opened thread',async()=>{
    const {page,services,response}=setup();let resolve:any
    services.getCommentThread.mockImplementationOnce(()=>new Promise(r=>{resolve=r}))
    const first=page.open({id:root})
    services.getCommentThread.mockResolvedValueOnce({...response,comment:{...response.comment,id:'new-root'}})
    await page.open({id:'new-root'})
    resolve(response);await first
    expect(page.data.comment.id).toBe('new-root')
  })
  it('dismisses without navigating or refreshing its parent and ignores late completion',async()=>{
    const {page,services,response,wx}=setup();let resolve:any
    services.getCommentThread.mockImplementationOnce(()=>new Promise(r=>{resolve=r}))
    const pending=page.open({id:root});page.close();resolve(response);await pending
    expect(page.data.visible).toBe(false);expect(page.data.comment).toBe(null)
    expect(wx.navigateTo).not.toHaveBeenCalled()
  })
  it('does not silently send to the root when a reply target disappears',async()=>{
    const {page,services,ApiError}=setup();await page.loadThread()
    page.data.replies=[{id:replyId,authorLabel:'同学',status:'approved'}]
    page.openComposer(replyId);page.onInput({detail:{value:'只回复这位同学'}})
    services.createCommentReply.mockRejectedValueOnce(new ApiError('目标不可见',400,'REPLY_TARGET_UNAVAILABLE'))
    await page.onSubmit();await page.onSubmit()
    expect(services.createCommentReply).toHaveBeenCalledOnce()
    expect(page.data.replyToReplyId).toBe(replyId);expect(page.data.draft).toBe('只回复这位同学')
    expect(page.data.targetUnavailable).toBe(true)
    page.onReplyRoot();expect(page.data.targetUnavailable).toBe(false);expect(page.data.draft).toBe('')
  })
  it('clears private drafts and ignores in-flight reads on logout',async()=>{
    const {page,services,response,logout,detach,unsubscribe}=setup();await page.loadThread()
    page.onInput({detail:{value:'旧账号的草稿'}});page.saveDraft()
    let resolve:any;services.getCommentThread.mockImplementationOnce(()=>new Promise(r=>{resolve=r}))
    const pending=page.loadThread();logout();resolve(response);await pending
    expect(page.data.visible).toBe(false);expect(page.data.draft).toBe('');expect(page.data.ownReplies).toEqual([])
    await page.open({id:root,compose:true});expect(page.data.draft).toBe('')
    detach();expect(unsubscribe).toHaveBeenCalledOnce()
  })
  it('opens the explicitly selected reply after fetching and only refreshes local summaries',async()=>{
    const {page,services,response}=setup();const onChange=vi.fn()
    services.getCommentThread.mockResolvedValueOnce({...response,items:[{id:replyId,authorLabel:'同学',status:'approved',createdAt:Date.now()}]} as any)
    await page.open({id:root,compose:true,targetId:replyId,onChange})
    expect(page.data.replyToReplyId).toBe(replyId);expect(page.data.inputFocus).toBe(true)
    expect(services.getCommentThread).toHaveBeenCalledWith(root,undefined,replyId,undefined,true)
    expect(onChange).toHaveBeenCalledOnce()
  })
  it('does not put a target-unavailable compose request into an accidental root reply',async()=>{
    const {page}=setup();await page.open({id:root,compose:true,targetId:'missing'})
    expect(page.data.targetUnavailable).toBe(true);expect(page.data.inputFocus).toBe(false)
  })
  it('resets keyboard offset on close and does not dismiss an in-flight submit',async()=>{
    const {page}=setup();await page.loadThread()
    page.onKeyboard({detail:{height:300}});expect(page.data.keyboardHeight).toBe(300)
    page.setData({submitting:true});page.close();expect(page.data.visible).toBe(true)
    page.setData({submitting:false});page.close();expect(page.data.keyboardHeight).toBe(0)
    page.onKeyboard({detail:{height:300}});expect(page.data.keyboardHeight).toBe(0)
  })
  it('automatically opens a composer when entering through Reply without forcing login on read',async()=>{
    const {page,services}=setup();await page.loadThread()
    expect(page.data.status).toBe('normal');expect(page.data.inputFocus).toBe(true)
    expect(page.data.replyToLabel).toBe('作者')
    expect(services.getCommentThread).toHaveBeenCalledWith(root,undefined,undefined,undefined,true)
  })
  it('preserves draft and request key after a failed upload, uses same key for retry, and clears only on success',async()=>{
    const {page,services,wx}=setup();await page.loadThread()
    page.onInput({detail:{value:'  味道如何？  '}})
    services.createCommentReply.mockRejectedValueOnce(Error('网络失败'))
    await page.onSubmit()
    const key=page.data.requestKey
    expect(key).toMatch(/^[0-9a-f-]{36}$/);expect(page.data.draft).toBe('  味道如何？  ')
    expect(page.data.submitError).toBe('网络失败');expect(page.data.composerOpen).toBe(true)
    await page.onSubmit()
    expect(services.createCommentReply.mock.calls[0]).toEqual([root,'味道如何？',key,undefined])
    expect(services.createCommentReply.mock.calls[1]).toEqual([root,'味道如何？',key,undefined])
    expect(page.data.draft).toBe('');expect(page.data.submitting).toBe(false)
    expect(wx.showToast).toHaveBeenCalledWith({title:'已提交，审核中',icon:'none'})
  })
  it('prevents double submits and does not change an in-flight payload',async()=>{
    const {page,services}=setup();await page.loadThread();page.onInput({detail:{value:'回复'}})
    let resolve:any
    services.createCommentReply.mockImplementationOnce(()=>new Promise(r=>{resolve=r}))
    const first=page.onSubmit();page.onInput({detail:{value:'误触修改'}});await page.onSubmit()
    expect(services.createCommentReply).toHaveBeenCalledOnce();expect(page.data.draft).toBe('回复')
    resolve({id:replyId,status:'pending'});await first
  })
  it('refuses empty/overlong content and allows 500 emoji code points',async()=>{
    const {page,services}=setup();await page.loadThread()
    for(const draft of ['  ','🙂'.repeat(501)]) { page.onInput({detail:{value:draft}});await page.onSubmit() }
    expect(services.createCommentReply).not.toHaveBeenCalled()
    page.onInput({detail:{value:'🙂'.repeat(500)}});await page.onSubmit()
    expect(services.createCommentReply).toHaveBeenCalledOnce()
  })
  it('discards rendered content for an unavailable root, while keeping the failed draft',async()=>{
    const {page,services,ApiError}=setup();await page.loadThread();page.onInput({detail:{value:'保留草稿'}})
    services.getCommentThread.mockRejectedValueOnce(new ApiError('原评论已不可见',404))
    await page.loadThread()
    expect(page.data.comment).toBe(null);expect(page.data.replies).toEqual([])
    expect(page.data.threadUnavailable).toBe(true);expect(page.data.composerOpen).toBe(false);expect(page.data.draft).toBe('保留草稿')
  })
  it('can target a published reply but not a private pending one',async()=>{
    const {page}=setup();await page.loadThread()
    page.data.replies=[{id:replyId,authorLabel:'同学',status:'approved'}]
    page.openComposer(replyId);expect(page.data.replyToReplyId).toBe(replyId);expect(page.data.replyToLabel).toBe('同学')
    page.data.ownReplies=[{id:'private',authorLabel:'我',status:'pending'}]
    page.openComposer('private');expect(page.data.replyToReplyId).toBe(replyId)
  })
  it('uses existing dishId routes and display files only for image preview',async()=>{
    const {page,wx}=setup();await page.loadThread();page.onOpenDish()
    expect(wx.navigateTo).toHaveBeenCalledWith({url:'/pages/dish-detail/dish-detail?dishId=dish-1'})
    page.data.comment={...page.data.comment,images:['thumbnail.webp'],imageDisplayUrls:['display.webp']}
    page.onPreview({currentTarget:{dataset:{index:0}}})
    expect(wx.previewImage).toHaveBeenCalledWith({current:'display.webp',urls:['display.webp']})
  })
  it('registers complete native page files and isolates reply taps from parent dish taps',()=>{
    const app=JSON.parse(readFileSync(new URL('../../miniprogram/app.json',import.meta.url),'utf8'))
    for(const route of ['pages/comment-thread/comment-thread','pages/reply-notifications/reply-notifications']) {
      expect(app.pages).toContain(route)
      for(const extension of ['ts','wxml','wxss','json']) expect(existsSync(new URL(`../../miniprogram/${route}.${extension}`,import.meta.url))).toBe(true)
    }
    const template=readFileSync(new URL('../../miniprogram/components/comment-replies/index.wxml',import.meta.url),'utf8')
    expect(template).toContain('bind:reply="onReply"');expect(template).toContain('catchtap="onOpen"')
    const actions=readFileSync(new URL('../../miniprogram/components/discussion-actions/index.wxml',import.meta.url),'utf8')
    expect(actions).toContain('catchtap="onReply"')
    expect(template).not.toContain('catchtouchmove')
  })
})
