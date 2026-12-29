import {readFileSync} from 'node:fs'
import {runInNewContext} from 'node:vm'
import ts from 'typescript'
import {describe,expect,it,vi} from 'vitest'
function setup() {
  let definition:any,logout=()=>{},listener=(state:any)=>{}
  const setDiscussionLike=vi.fn(async()=>({likeCount:4,likedByMe:true})),unsub=vi.fn(),toast=vi.fn()
  const services={setDiscussionLike,observeDiscussionLike:(_kind:string,_id:string,fn:(s:any)=>void)=>{listener=fn;return unsub}}
  runInNewContext(ts.transpileModule(readFileSync(new URL('../../miniprogram/components/discussion-actions/index.ts',import.meta.url),'utf8'),{compilerOptions:{module:ts.ModuleKind.CommonJS,target:ts.ScriptTarget.ES2019}}).outputText,
    {exports:{},Error,Component:(v:any)=>{definition=v},wx:{showToast:toast},require:(path:string)=>path.includes('api-client')?{observeApiLogout:(fn:()=>void)=>{logout=fn;return vi.fn()}}:services})
  const instance:any={data:{...definition.data,kind:'comment',targetId:'root'},setData(v:object){Object.assign(this.data,v)},triggerEvent:vi.fn()}
  for(const [name,fn] of Object.entries(definition.methods))instance[name]=(fn as Function).bind(instance)
  definition.observers['targetId, kind, likeCount, likedByMe'].call(instance,'root','comment',3,false)
  definition.lifetimes.attached.call(instance)
  return {instance,setDiscussionLike,logout:()=>logout(),listener:(s:any)=>listener(s),unsub,toast,detach:()=>definition.lifetimes.detached.call(instance)}
}
describe('like interactions',()=>{
  it('optimistically responds, prevents double submission, and accepts server counts',async()=>{
    const {instance,setDiscussionLike}=setup();let resolve:any
    setDiscussionLike.mockImplementationOnce(()=>new Promise(r=>{resolve=r}))
    const pending=instance.onLike();expect(instance.data).toMatchObject({liked:true,liveLikes:4,busy:true})
    await instance.onLike();expect(setDiscussionLike).toHaveBeenCalledOnce()
    resolve({likeCount:8,likedByMe:true});await pending;expect(instance.data).toMatchObject({liked:true,liveLikes:8,busy:false})
  })
  it('rolls back failed requests and can cancel an existing like',async()=>{
    const {instance,setDiscussionLike,toast}=setup();setDiscussionLike.mockRejectedValueOnce(Error('offline'))
    await instance.onLike();expect(instance.data).toMatchObject({liked:false,liveLikes:3,busy:false});expect(toast).toHaveBeenCalled()
    instance.data.liked=true;await instance.onLike();expect(setDiscussionLike).toHaveBeenLastCalledWith('comment','root',false)
  })
  it('shares state with other rendered copies and ignores late results after logout',async()=>{
    const {instance,setDiscussionLike,logout,listener,detach,unsub}=setup()
    listener({likeCount:9,likedByMe:true});expect(instance.data.liveLikes).toBe(9)
    let resolve:any;setDiscussionLike.mockImplementationOnce(()=>new Promise(r=>{resolve=r}))
    const pending=instance.onLike();logout();resolve({likeCount:9,likedByMe:true});await pending;expect(instance.data.liked).toBe(false)
    detach();expect(unsub).toHaveBeenCalled()
  })
})
