import {readFileSync} from 'node:fs'
import {runInNewContext} from 'node:vm'
import ts from 'typescript'
import {describe,expect,it,vi} from 'vitest'

function component(path:string, scope:Record<string,unknown>) {
  let definition:any
  runInNewContext(ts.transpileModule(readFileSync(new URL(`../../miniprogram/${path}.ts`,import.meta.url),'utf8'),{compilerOptions:{module:ts.ModuleKind.CommonJS,target:ts.ScriptTarget.ES2017}}).outputText,
    {exports:{},Component:(value:any)=>{definition=value},...scope})
  const instance:any={data:structuredClone(definition.data),setData(values:object){Object.assign(this.data,values)},triggerEvent:vi.fn()}
  Object.entries(definition.methods).forEach(([name,method]:[string,any])=>{instance[name]=method.bind(instance)})
  return {instance,definition}
}
function entry() {
  class ApiError extends Error {constructor(readonly statusCode:number){super('unavailable')}}
  const getCommentThread=vi.fn(async()=>({comment:{replyCount:9},items:Array.from({length:9},(_,i)=>({id:String(i),content:'公开回复',status:'approved'})),ownReplies:[{id:'private'}]}))
  const open=vi.fn(),navigateTo=vi.fn(),selectComponent=vi.fn(()=>({open}))
  const {instance,definition}=component('components/comment-replies/index',{require:()=>({getCommentThread,ApiClientError:ApiError}),wx:{navigateTo},getCurrentPages:()=>[{selectComponent}]})
  Object.assign(instance.data,{commentId:'root',count:9,previews:[{id:'preview'}]})
  definition.observers['commentId, count, previews'].call(instance,'root',9,instance.data.previews)
  return {instance,definition,getCommentThread,open,navigateTo,selectComponent,ApiError}
}
describe('discussion sheet entry and evaluation presentation',()=>{
  it('separates evaluations with the original bordered white cards and gaps without replacing gestures',()=>{
    const css=readFileSync(new URL('../../miniprogram/pages/reviews/reviews.wxss',import.meta.url),'utf8')
    const card=css.match(/\.review-card\s*\{([^}]*)\}/)?.[1]
    expect(card).toContain('padding: var(--space-16)')
    expect(card).toContain('border: 1rpx solid var(--color-divider)')
    expect(card).toContain('border-radius: var(--radius-md)')
    expect(card).toContain('background: var(--color-surface)')
    expect(card).not.toContain('border-bottom:')
    expect(css).toMatch(/\.review-card\s*\+\s*\.review-card\s*\{[^}]*margin-top: var\(--space-16\)/)
    const template=readFileSync(new URL('../../miniprogram/pages/reviews/reviews.wxml',import.meta.url),'utf8')
    for (const event of ['Start','Move','End','Cancel']) expect(template).toContain('="onReviewTouch'+event+'"')
    expect(template).toContain('<comment-content active="{{active}}"')
    expect(template).toContain('<comment-replies ')
  })
  it('keeps collapsed previews bounded at two, including after collapse',async()=>{
    const {instance,definition}=entry()
    const previews=Array.from({length:4},(_,i)=>({id:'preview-'+i,content:'预览'}))
    instance.data.previews=previews
    definition.observers['commentId, count, previews'].call(instance,'root',4,previews)
    expect(instance.data.visibleReplies.map((r:any)=>r.id)).toEqual(['preview-0','preview-1'])
    await instance.onExpand();await instance.onExpand()
    expect(instance.data.visibleReplies).toHaveLength(2)
  })
  it('places preview text and reply action on one row without shrinking the touch target',()=>{
    const css=readFileSync(new URL('../../miniprogram/components/comment-replies/index.wxss',import.meta.url),'utf8')
    expect(css).toMatch(/\.discussion-entry__reply\s*\{[^}]*display: flex/)
    expect(css).toMatch(/\.discussion-entry__text--clamped\s*\{[^}]*white-space: nowrap;[^}]*text-overflow: ellipsis/)
    expect(css).toMatch(/\.discussion-entry__reply-action\s*\{[^}]*min-width: 72rpx;[^}]*min-height: 72rpx/)
    const template=readFileSync(new URL('../../miniprogram/components/comment-replies/index.wxml',import.meta.url),'utf8')
    expect(template).toContain('wx:elif="{{visibleReplies.length || liveCount}}"')
    expect(template).toContain('catchtap="onReplyTarget"');expect(template).toContain('catchtap="onOpen"')
  })
  it('has zero extra per-card reads until expand and never puts private replies inline',async()=>{
    const {instance,getCommentThread}=entry();expect(getCommentThread).not.toHaveBeenCalled()
    await instance.onExpand();expect(instance.data.visibleReplies).toHaveLength(5)
    expect(instance.data.visibleReplies.some((r:any)=>r.id==='private')).toBe(false)
    await instance.onExpand();expect(instance.data.expanded).toBe(false);expect(getCommentThread).toHaveBeenCalledOnce()
  })
  it('opens the root-level sheet instead of navigating away from the feed',()=>{
    const {instance,open,navigateTo,selectComponent}=entry();instance.onReply()
    expect(selectComponent).toHaveBeenCalledWith('#discussion-panel')
    expect(open).toHaveBeenCalledWith(expect.objectContaining({id:'root',compose:true}))
    expect(navigateTo).not.toHaveBeenCalled()
    instance.onReplyTarget({currentTarget:{dataset:{id:'reply'}}})
    expect(open).toHaveBeenLastCalledWith(expect.objectContaining({targetId:'reply',compose:true}))
  })
  it('preserves the dedicated route when no sheet host is available',()=>{
    const {instance,selectComponent,navigateTo}=entry();selectComponent.mockReturnValueOnce(null as any);instance.onReply()
    expect(navigateTo).toHaveBeenCalledWith({url:'/pages/comment-thread/comment-thread?id=root&compose=1'})
  })
  it('clears previews when the root disappears and distinguishes failure from no replies',async()=>{
    const {instance,getCommentThread,ApiError}=entry();getCommentThread.mockRejectedValueOnce(new ApiError(404))
    await instance.onExpand();expect(instance.data.status).toBe('error');expect(instance.data.unavailable).toBe(true);expect(instance.data.visibleReplies).toEqual([])
  })
  it('does not let expansion finish after collapse or component reuse',async()=>{
    const {instance,getCommentThread}=entry();let resolve:any
    getCommentThread.mockImplementationOnce(()=>new Promise(r=>{resolve=r}))
    const pending=instance.onExpand();await instance.onExpand();resolve({comment:{replyCount:9},items:[{id:'late'}]});await pending
    expect(instance.data.expanded).toBe(false);expect(instance.data.visibleReplies[0].id).toBe('preview')
  })
  it('uses display images for full preview and keeps photo taps separate from dish navigation',()=>{
    const previewImage=vi.fn()
    const {instance}=component('components/comment-content/index',{require:()=>({formatExperienceTitle:()=>''}),wx:{previewImage}})
    instance.data.comment={images:['small-1','small-2'],imageDisplayUrls:['large-1']}
    instance.onPreview({currentTarget:{dataset:{index:0}}})
    expect(previewImage).toHaveBeenCalledWith({current:'large-1',urls:['large-1','small-2']})
    expect(instance.triggerEvent).not.toHaveBeenCalled()
    instance.onDish();expect(instance.triggerEvent).toHaveBeenCalledWith('dish')
  })
  it('supports image-only reviews and expands long original text',()=>{
    const {instance,definition}=component('components/comment-content/index',{require:()=>({formatExperienceTitle:()=>''})})
    definition.observers.comment.call(instance,{authorLabel:'同学',content:'',images:['image'],ratingSnapshot:4.5,createdAt:Date.now()})
    expect(instance.data.rating).toBe('4.5');expect(instance.data.longContent).toBe(false)
    definition.observers.comment.call(instance,{authorLabel:'同学',content:'字'.repeat(120),createdAt:Date.now()})
    expect(instance.data.longContent).toBe(true);instance.toggleText();expect(instance.data.expanded).toBe(true)
  })
  it('registers a host outside the scroll content, with one composer and no card-level dish tap',()=>{
    const read=(p:string)=>readFileSync(new URL('../../miniprogram/'+p,import.meta.url),'utf8')
    for (const page of ['main-tabs/main-tabs','dish-detail/dish-detail','stall-detail/stall-detail','my-evaluations/my-evaluations']) {
      expect(JSON.parse(read('pages/'+page+'.json')).usingComponents['discussion-panel']).toBe('/components/discussion-panel/index')
      expect(read('pages/'+page+'.wxml').trim()).toMatch(/<discussion-panel id="discussion-panel" \/>$/)
    }
    expect(read('pages/reviews/reviews.wxml')).not.toContain('bindtap="onTapComment"')
    expect(read('pages/reviews/reviews.wxml')).toContain('bind:dish="onTapComment"')
    const panel=read('components/discussion-panel/index.wxml')
    expect(panel.match(/<textarea /g)).toHaveLength(1)
    expect(panel).toContain('adjust-position="false"');expect(panel).toContain('bindkeyboardheightchange="onKeyboard"')
  })
})
