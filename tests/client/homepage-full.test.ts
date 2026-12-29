import { describe, it, expect, vi } from 'vitest'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'
const rows=Array.from({length:90},(_,i)=>({id:String(i),name:'菜'+i,price:10,rating:i%2?5:3,ratingCount:i+1,stallId:'s'+i%10,category:'c'+i%5}))
function cacheModule(){const exports:any={};runInNewContext(ts.transpileModule(readFileSync(new URL('../../miniprogram/services/home-feed-cache.ts',import.meta.url),'utf8'),{compilerOptions:{module:ts.ModuleKind.CommonJS,target:ts.ScriptTarget.ES2020}}).outputText,{exports,Date,Map,Set});return exports}
const {createHomeFeedCache,homeRecommendationBatch,legacyHomeFeedVersion}=cacheModule()
function fixture(){
 let now=100_000,environment='prod';const disk=new Map<string,any>(),feed={schemaVersion:1,version:'v1',scope:'all',recommendationMode:'MANUAL',recommendations:rows.slice(0,7),stalls:[]}
 const request=vi.fn(async(..._args:any[]):Promise<any>=>feed)
 const deps={request,environment:()=>environment,read:(key:string)=>disk.get(key),write:(key:string,v:any)=>disk.set(key,v),now:()=>now}
 return {cache:createHomeFeedCache(deps),deps,request,feed,disk,tick:(n:number)=>now+=n,env:(v:string)=>environment=v}
}
describe('homepage recommendation batches',()=>{
 it('chunks exact order with a short final batch and no reshuffle on wrap',()=>{
  const a=rows.slice(0,7);expect(homeRecommendationBatch(a,0)).toEqual(a.slice(0,5));expect(homeRecommendationBatch(a,1)).toEqual(a.slice(5));expect(homeRecommendationBatch(a,2)).toEqual(a.slice(0,5));expect(homeRecommendationBatch([],1)).toEqual([])
 })
})
describe('public homepage cache',()=>{
 it('detects changed content even after a server rollback',()=>{
  expect(legacyHomeFeedVersion(rows)).toEqual(legacyHomeFeedVersion(rows))
  expect(legacyHomeFeedVersion(rows)).not.toEqual(legacyHomeFeedVersion(rows.slice().reverse()))
 })
 it('reuses fresh data; force and TTL check version; unchanged response preserves content',async()=>{
  const f=fixture();await f.cache.get('all');await f.cache.get('all');expect(f.request).toHaveBeenCalledTimes(1)
  f.request.mockResolvedValue({schemaVersion:1,version:'v1',unchanged:true});await f.cache.get('all',true);expect(f.request).toHaveBeenLastCalledWith('all','v1')
  f.tick(60_001);const r=await f.cache.get('all');expect(r.feed).toEqual(f.feed);expect(r.stale).toBe(false);expect(f.request).toHaveBeenCalledTimes(3)
 })
 it('restores persistent data and replaces it when publication changes',async()=>{
  const f=fixture();await f.cache.get('all');const next=createHomeFeedCache(f.deps);expect(next.peek('all')).toEqual(f.feed)
  f.request.mockResolvedValue({...f.feed,version:'v2',recommendations:rows.slice(10,12)});expect((await next.get('all',true)).feed.recommendations).toEqual(rows.slice(10,12))
 })
 it('deduplicates in-flight requests including pull-down',async()=>{
  const f=fixture();let done:any;f.request.mockImplementation(()=>new Promise(r=>done=r));const a=f.cache.get('all'),b=f.cache.get('all',true);expect(f.request).toHaveBeenCalledTimes(1);done(f.feed);expect(await a).toEqual(await b)
 })
 it('marks offline content stale, expires it, and never extends age on failures',async()=>{
  const f=fixture();await f.cache.get('all');f.tick(61_000);f.request.mockRejectedValue(Error('offline'));expect((await f.cache.get('all')).stale).toBe(true);expect(f.cache.fresh('all')).toBe(false)
  f.tick(24*60*60_000);expect(f.cache.peek('all')).toBeUndefined();await expect(f.cache.get('all')).rejects.toThrow('offline')
 })
 it('isolates API environments and canteens and does not mask explicit errors',async()=>{
  const f=fixture();await f.cache.get('all');expect(f.cache.peek('north')).toBeUndefined();f.env('local');expect(f.cache.peek('all')).toBeUndefined();f.env('prod');f.request.mockRejectedValue({statusCode:404});await expect(f.cache.get('all',true)).rejects.toEqual({statusCode:404})
 })
 it('handles unavailable storage and invalid unchanged responses without crashing',async()=>{
  const f=fixture();f.deps.read=()=>{throw Error('storage')};f.deps.write=()=>{throw Error('quota')};const c=createHomeFeedCache(f.deps);expect((await c.get('all')).feed).toEqual(f.feed)
  f.request.mockResolvedValue({schemaVersion:1,unchanged:true,version:'missing'});await expect(createHomeFeedCache(f.deps).get('all')).rejects.toThrow('首页数据版本无效')
 })
})
