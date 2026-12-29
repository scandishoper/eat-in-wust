import {readFileSync} from 'node:fs'
import {runInNewContext} from 'node:vm'
import ts from 'typescript'
import {afterEach,describe,expect,it,vi} from 'vitest'
function load(path:string,scope:Record<string,unknown>={}) {
  const exports:any={}
  runInNewContext(ts.transpileModule(readFileSync(new URL('../../miniprogram/'+path+'.ts',import.meta.url),'utf8'),{compilerOptions:{module:ts.ModuleKind.CommonJS,target:ts.ScriptTarget.ES2019}}).outputText,
    {exports,setTimeout,clearTimeout,Date,...scope})
  return exports
}
describe('effective comment reading and safe sharing',()=>{
  afterEach(()=>vi.useRealTimers())
  it('requires 50 percent visibility for a continuous second and resets on leave',()=>{
    vi.useFakeTimers();const read=vi.fn(), tracker=load('utils/reading-exposure').readingExposure(read)
    tracker.update(.49);vi.advanceTimersByTime(2000);expect(read).not.toHaveBeenCalled()
    tracker.update(.6);vi.advanceTimersByTime(900);tracker.update(0);vi.advanceTimersByTime(2000);expect(read).not.toHaveBeenCalled()
    tracker.update(.5);vi.advanceTimersByTime(1000);expect(read).toHaveBeenCalledOnce()
    tracker.update(1);vi.advanceTimersByTime(2000);expect(read).toHaveBeenCalledOnce()
  })
  it('cancels when covered, hidden or detached, even while dwell is pending',()=>{
    vi.useFakeTimers();const read=vi.fn(), create=load('utils/reading-exposure').readingExposure
    const one=create(read);one.update(1);vi.advanceTimersByTime(500);one.update(1,false);vi.advanceTimersByTime(1000)
    const two=create(read);two.update(1);two.dispose();vi.advanceTimersByTime(1000);expect(read).not.toHaveBeenCalled()
  })
  function reading(session=true) {
    let logout=()=>{}
    const post=vi.fn(async(_path:string,_body:{commentIds:string[]})=>({accepted:true})),hasApiSession=vi.fn(()=>session)
    const mod=load('services/comment-reading',{require:()=>({apiPostExistingSession:post,hasApiSession,observeApiLogout:(fn:()=>void)=>{logout=fn}})})
    return {mod,post,hasApiSession,logout:()=>logout()}
  }
  it('does not login or report anonymous reads; merges list/detail reads into batches',async()=>{
    vi.useFakeTimers();const {mod,post,hasApiSession}=reading(false)
    mod.queueCommentRead('a');await vi.advanceTimersByTimeAsync(2500);expect(post).not.toHaveBeenCalled()
    hasApiSession.mockReturnValue(true);mod.queueCommentRead('a');mod.queueCommentRead('a');mod.queueCommentRead('b')
    await vi.advanceTimersByTimeAsync(2500);expect(post).toHaveBeenCalledExactlyOnceWith('/comments/reads',{commentIds:['a','b']})
    mod.queueCommentRead('a');await vi.advanceTimersByTimeAsync(2500);expect(post).toHaveBeenCalledOnce()
  })
  it('bounds reports to 30 and clears queued identity-scoped state on logout',async()=>{
    vi.useFakeTimers();const {mod,post,logout}=reading()
    for(let n=0;n<35;n++)mod.queueCommentRead(String(n))
    await vi.advanceTimersByTimeAsync(2100);expect(post.mock.calls[0]?.[1]?.commentIds).toHaveLength(30)
    logout();await vi.advanceTimersByTimeAsync(3000);expect(post).toHaveBeenCalledOnce()
    mod.queueCommentRead('0');await vi.advanceTimersByTimeAsync(2100);expect(post).toHaveBeenCalledTimes(2)
  })
  it('deduplicates by Shanghai day, and never loops failed reports',async()=>{
    vi.useFakeTimers();vi.setSystemTime(new Date('2026-10-06T15:59:55Z'))
    const {mod,post}=reading();mod.queueCommentRead('a');await vi.advanceTimersByTimeAsync(2100)
    vi.setSystemTime(new Date('2026-10-06T16:00:01Z'));mod.queueCommentRead('a');await vi.advanceTimersByTimeAsync(2100);expect(post).toHaveBeenCalledTimes(2)
    post.mockRejectedValueOnce(Error('offline'));mod.queueCommentRead('b');await vi.advanceTimersByTimeAsync(20000);expect(post).toHaveBeenCalledTimes(3)
  })
  it('suspends background list exposures while a discussion is open',()=>{
    const {mod}=reading();expect(mod.isReadingContextAllowed(false)).toBe(true)
    mod.setDiscussionReading(true);expect(mod.isReadingContextAllowed(false)).toBe(false);expect(mod.isReadingContextAllowed(true)).toBe(true)
  })
  it('shares only a discussion route with a fixed safe image, not a private screen capture',()=>{
    const {commentShare}=load('utils/comment-share'),id='10000000-0000-4000-8000-000000000001'
    const share=commentShare({from:'button',target:{dataset:{shareCommentId:id}}})
    expect(share.path).toBe('/pages/comment-thread/comment-thread?id='+id);expect(share.imageUrl).toBe('/images/demo-meal.png')
    expect(commentShare({from:'button',target:{dataset:{shareCommentId:'private&token=leak'}}})).toBeUndefined()
    expect(commentShare({from:'menu'},id).path).toContain(id)
  })
})
