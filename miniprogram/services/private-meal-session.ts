/** Private files are temp-only, never wx.saveFile/storage or the public image cache. */
let epoch = 0;
const files = new Set<string>();
const tasks = new Set<{abort(): void}>();
const listeners = new Set<() => void>();
const pins = new Map<string, number>();
const deferredRemoval = new Set<string>();
type PhotoEntry = {promise: Promise<string>; path?: string; expires: number};
const photos = new Map<string, PhotoEntry>();
let photoGeneration = 0;
export function holdPrivateFile(path: string) {
  pins.set(path,(pins.get(path)||0)+1);
  let released=false;
  return () => {
    if (released) return; released=true;
    const count=(pins.get(path)||1)-1;
    if(count) pins.set(path,count); else {pins.delete(path);if(deferredRemoval.delete(path)) discardPrivateFile(path);}
  };
}
function exists(path: string) { return new Promise<boolean>(resolve => wx.getFileSystemManager().access({path,success:()=>resolve(true),fail:()=>resolve(false)})); }
/** Small LRU of authenticated temporary downloads; no public/persistent cache. */
export async function cachedPrivatePhoto(key: string, download: () => Promise<string>): Promise<string> {
  const version=epoch,generation=photoGeneration;
  const previous=photos.get(key);
  if(previous) {
    const path=await previous.promise;
    if(version!==epoch||generation!==photoGeneration) throw Error('PRIVATE_SESSION_CHANGED');
    if(previous.expires>Date.now()&&await exists(path)) {
      if(version!==epoch||generation!==photoGeneration) throw Error('PRIVATE_SESSION_CHANGED');
      photos.delete(key);photos.set(key,previous);return path;
    }
    // Another waiter may already have replaced an expired/missing entry.
    if(photos.get(key)!==previous)return cachedPrivatePhoto(key,download);
    photos.delete(key);discardPrivateFile(path);
  }
  if(version!==epoch||generation!==photoGeneration) throw Error('PRIVATE_SESSION_CHANGED');
  const entry:PhotoEntry={expires:Date.now()+5*60*1000,promise:Promise.resolve('')};
  entry.promise=download().then(path=>{
    if(version!==epoch||generation!==photoGeneration) {discardPrivateFile(path);throw Error('PRIVATE_SESSION_CHANGED');}
    entry.path=path;return path;
  }).catch(error=>{if(photos.get(key)===entry)photos.delete(key);throw error;});
  photos.set(key,entry);
  while(photos.size>48) {
    const oldest=Array.from(photos.keys()).find(id=>!!photos.get(id)!.path);
    if(!oldest)break; // Never unlink a download before its waiting consumer can hold it.
    const old=photos.get(oldest)!;photos.delete(oldest);discardPrivateFile(old.path!);
  }
  return entry.promise;
}
export function clearPrivatePhotoCache() {
  photoGeneration++;
  for(const entry of photos.values()) if(entry.path) discardPrivateFile(entry.path);
  photos.clear();
}
export function privateMealEpoch() { return epoch; }
export function observePrivateMealReset(listener: () => void) { listeners.add(listener); return () => { listeners.delete(listener); }; }
export function trackPrivateTask(task: {abort(): void}) { tasks.add(task); return () => { tasks.delete(task); }; }
export function retainPrivateFile(path: string, version: number) {
  if (version !== epoch) { discardPrivateFile(path); return false; }
  files.add(path); return true;
}
export function discardPrivateFile(path: string) {
  if (!path) return;
  if(pins.has(path)) {deferredRemoval.add(path);return;}
  files.delete(path);
  wx.getFileSystemManager().unlink({filePath: path, fail() { /* Already removed by runtime. */ }});
}
export function clearPrivateMealSession() {
  epoch += 1;
  pins.clear();deferredRemoval.clear();clearPrivatePhotoCache();
  for (const task of tasks) task.abort(); tasks.clear();
  for (const path of Array.from(files)) discardPrivateFile(path);
  for (const listener of listeners) listener();
}
