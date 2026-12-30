import { storagePrefix } from "../config/target";
interface LocalDataCacheIndexEntry {
  filePath: string;
  savedAt: number;
}

interface LocalDataCacheEnvelope<T> {
  version: number;
  key: string;
  savedAt: number;
  data: T;
}

const CACHE_VERSION = 1;
const CACHE_INDEX_KEY = storagePrefix + "eat-in-wust-local-data-cache-index-v1";
const MAX_CACHE_JSON_LENGTH = 8 * 1024 * 1024;
const MAX_STALE_CACHE_AGE_MS = 7 * 24 * 60 * 60 * 1000;

// 页面生命周期内优先使用内存快照，避免每个 service 调用都同步读文件和 JSON.parse。
const memoryEnvelopes = new Map<string, LocalDataCacheEnvelope<unknown>>();
const pendingRefreshes = new Map<string, Promise<unknown>>();
let memoryIndex: Record<string, LocalDataCacheIndexEntry> | undefined;

function getFileSystemManager(): any {
  return wx.getFileSystemManager();
}

function getUserDataPath(): string {
  return wx.env && typeof wx.env.USER_DATA_PATH === "string" ? wx.env.USER_DATA_PATH : "";
}

function hashKey(value: string): string {
  let hash = 2166136261;
  for (let index = 0; index < value.length; index += 1) {
    hash ^= value.charCodeAt(index);
    hash = Math.imul(hash, 16777619);
  }
  return (hash >>> 0).toString(16);
}

function readIndex(): Record<string, LocalDataCacheIndexEntry> {
  if (memoryIndex) return memoryIndex;
  try {
    const value = wx.getStorageSync(CACHE_INDEX_KEY);
    memoryIndex = value && typeof value === "object" ? value : {};
    return memoryIndex;
  } catch (_error) {
    memoryIndex = {};
    return memoryIndex;
  }
}

function writeIndex(index: Record<string, LocalDataCacheIndexEntry>): void {
  memoryIndex = index;
  try {
    wx.setStorageSync(CACHE_INDEX_KEY, index);
  } catch (_error) {
    // 本地缓存失败不应影响网络读取。
  }
}

function getCacheFilePath(key: string, index: Record<string, LocalDataCacheIndexEntry>): string {
  const existing = index[key]?.filePath;
  if (existing) return existing;
  const userDataPath = getUserDataPath();
  return userDataPath ? `${userDataPath}/eat-in-wust-data-${hashKey(storagePrefix + key)}.json` : "";
}

function readCachedEnvelope<T>(key: string): LocalDataCacheEnvelope<T> | undefined {
  const memoryEnvelope = memoryEnvelopes.get(key);
  if (memoryEnvelope) return memoryEnvelope as LocalDataCacheEnvelope<T>;

  const index = readIndex();
  const filePath = getCacheFilePath(key, index);
  if (!filePath) return undefined;

  try {
    const raw = getFileSystemManager().readFileSync({ filePath, encoding: "utf8" });
    const envelope = JSON.parse(String(raw)) as LocalDataCacheEnvelope<T>;
    if (envelope.version !== CACHE_VERSION || envelope.key !== key || !envelope.savedAt) return undefined;
    memoryEnvelopes.set(key, envelope as LocalDataCacheEnvelope<unknown>);
    return envelope;
  } catch (_error) {
    return undefined;
  }
}

function writeCachedEnvelope<T>(key: string, data: T): void {
  const filePath = getCacheFilePath(key, readIndex());
  if (!filePath || data === undefined) return;

  try {
    const envelope: LocalDataCacheEnvelope<T> = {
      version: CACHE_VERSION,
      key,
      savedAt: Date.now(),
      data,
    };
    const raw = JSON.stringify(envelope);
    if (raw.length > MAX_CACHE_JSON_LENGTH) return;

    getFileSystemManager().writeFileSync({ filePath, data: raw, encoding: "utf8" });
    const index = readIndex();
    index[key] = { filePath, savedAt: envelope.savedAt };
    memoryEnvelopes.set(key, envelope as LocalDataCacheEnvelope<unknown>);
    writeIndex(index);
  } catch (_error) {
    // 磁盘不足或权限异常时静默回退到正常网络读取。
  }
}

function refreshCachedData<T>(key: string, networkTask: () => Promise<T>): Promise<T> {
  const pending = pendingRefreshes.get(key) as Promise<T> | undefined;
  if (pending) return pending;

  const request = Promise.resolve().then(networkTask).then(
    (fresh) => {
      writeCachedEnvelope(key, fresh);
      if (pendingRefreshes.get(key) === request) pendingRefreshes.delete(key);
      return fresh;
    },
    (error) => {
      if (pendingRefreshes.get(key) === request) pendingRefreshes.delete(key);
      throw error;
    },
  );
  pendingRefreshes.set(key, request);
  return request;
}

/**
 * 读取持久化 JSON 快照：新鲜时直接使用；过期但仍在宽限期内时先返回旧快照，
 * 同时后台只发起一次刷新；没有可用快照时才等待网络，避免页面被慢请求挡住。
 */
export async function readLocalCachedData<T>(
  key: string,
  maxAgeMs: number,
  networkTask: () => Promise<T>,
): Promise<T> {
  const cached = readCachedEnvelope<T>(key);
  const cacheAge = cached ? Date.now() - cached.savedAt : Number.POSITIVE_INFINITY;
  if (cached && cacheAge >= 0 && cacheAge <= maxAgeMs) {
    return cached.data;
  }

  // 有可用旧快照时先渲染，网络刷新放到后台，避免过期缓存把整个页面挡在 loading。
  if (cached && cacheAge >= 0 && cacheAge <= MAX_STALE_CACHE_AGE_MS) {
    void refreshCachedData(key, networkTask).catch(() => undefined);
    return cached.data;
  }

  return refreshCachedData(key, networkTask);
}

/** 评分变化后让目录/封面快照尽快重新读取；其他缓存保持不动。 */
export function clearLocalDataCache(prefix = ""): void {
  const index = readIndex();
  let changed = false;
  for (const key of Object.keys(index)) {
    if (!key.startsWith(prefix)) continue;
    try {
      getFileSystemManager().unlinkSync({ filePath: index[key].filePath });
    } catch (_error) {
      // 文件已经被系统清理时继续删除索引即可。
    }
    delete index[key];
    memoryEnvelopes.delete(key);
    changed = true;
  }
  if (changed) writeIndex(index);
}
