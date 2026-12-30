import { storagePrefix } from "../config/target";
import { isAllowedImageUrl } from "../config/food-data";

interface ImageCacheEntry {
  filePath: string;
  savedAt: number;
  lastAccessAt: number;
}

const IMAGE_CACHE_INDEX_KEY = storagePrefix + "eat-in-wust-image-cache-index-v1";
const IMAGE_CACHE_MAX_ENTRIES = 1000;
const IMAGE_CACHE_MAX_AGE_MS = 90 * 24 * 60 * 60 * 1000;
interface PendingDownload {
  task: Promise<string>;
  listeners: Set<TempFileReadyListener>;
}

const pendingDownloads = new Map<string, PendingDownload>();
let memoryIndex: Record<string, ImageCacheEntry> | undefined;
// 同一运行周期内已验证过的文件不再为每个卡片重复调用同步 accessSync。
const verifiedImageUrls = new Set<string>();

type TempFileReadyListener = (filePath: string) => void;

function isRemoteImageUrl(value: string): boolean {
  return /^https?:\/\//i.test(value);
}

function readIndex(): Record<string, ImageCacheEntry> {
  if (memoryIndex) return memoryIndex;
  try {
    const value = wx.getStorageSync(IMAGE_CACHE_INDEX_KEY);
    memoryIndex = value && typeof value === "object" ? value : {};
    return memoryIndex;
  } catch (_error) {
    memoryIndex = {};
    return memoryIndex;
  }
}

function writeIndex(index: Record<string, ImageCacheEntry>): void {
  memoryIndex = index;
  try {
    wx.setStorageSync(IMAGE_CACHE_INDEX_KEY, index);
  } catch (_error) {
    // 图片缓存失败时仍然保留远程 URL。
  }
}

function fileExists(filePath: string): boolean {
  try {
    wx.getFileSystemManager().accessSync({ path: filePath });
    return true;
  } catch (_error) {
    return false;
  }
}

export function getCachedImagePath(url: string): string | undefined {
  if (!isAllowedImageUrl(url)) return undefined;
  if (!isRemoteImageUrl(url)) return url || undefined;

  const index = readIndex();
  const entry = index[url];
  if (!entry) return undefined;

  const expired = Date.now() - entry.savedAt > IMAGE_CACHE_MAX_AGE_MS;
  if (expired || (!verifiedImageUrls.has(url) && !fileExists(entry.filePath))) {
    if (expired) removeSavedFile(entry.filePath);
    delete index[url];
    verifiedImageUrls.delete(url);
    writeIndex(index);
    return undefined;
  }

  verifiedImageUrls.add(url);
  entry.lastAccessAt = Date.now();
  return entry.filePath;
}

function removeSavedFile(filePath: string): void {
  try {
    wx.getFileSystemManager().removeSavedFile({ filePath });
  } catch (_error) {
    try {
      wx.getFileSystemManager().unlinkSync({ filePath });
    } catch (_ignored) {
      // 文件可能已经被系统回收。
    }
  }
}

function removeCachedImage(url: string): void {
  const index = readIndex();
  const entry = index[url];
  if (!entry) return;
  removeSavedFile(entry.filePath);
  delete index[url];
  verifiedImageUrls.delete(url);
  writeIndex(index);
}

export function clearCachedImage(url: string): void {
  if (url) removeCachedImage(url);
}

function evictOldImages(index: Record<string, ImageCacheEntry>): void {
  const entries = Object.entries(index);
  if (entries.length <= IMAGE_CACHE_MAX_ENTRIES) return;

  entries
    .sort((left, right) => left[1].lastAccessAt - right[1].lastAccessAt)
    .slice(0, entries.length - IMAGE_CACHE_MAX_ENTRIES)
    .forEach(([url, entry]) => {
      removeSavedFile(entry.filePath);
      verifiedImageUrls.delete(url);
      delete index[url];
    });
  writeIndex(index);
}

/** 下载并保存一张公开媒体图；失败时返回原 URL，不影响页面展示。 */
export function cacheImage(url: string, onTempFileReady?: TempFileReadyListener): Promise<string> {
  if (!isAllowedImageUrl(url)) return Promise.resolve("");
  if (!isRemoteImageUrl(url)) return Promise.resolve(url);

  const cached = getCachedImagePath(url);
  if (cached) return Promise.resolve(cached);

  const pending = pendingDownloads.get(url);
  if (pending) {
    if (onTempFileReady) pending.listeners.add(onTempFileReady);
    return pending.task;
  }

  const listeners = new Set<TempFileReadyListener>();
  if (onTempFileReady) listeners.add(onTempFileReady);

  const task = new Promise<string>((resolve) => {
    wx.downloadFile({
      url,
      timeout: 15_000,
      success(response: { statusCode?: number; tempFilePath?: string }) {
        if (response.statusCode !== 200 || !response.tempFilePath) {
          resolve(url);
          return;
        }

        // 下载完成即可先交给 image 渲染；saveFile 只负责让它在下次进入页面时持久化命中。
        listeners.forEach((listener) => {
          try {
            listener(response.tempFilePath!);
          } catch (_error) {
            // 临时路径预览失败时仍继续完成持久化流程。
          }
        });
        listeners.clear();

        try {
          wx.getFileSystemManager().saveFile({
            tempFilePath: response.tempFilePath,
            success(saved: { savedFilePath?: string }) {
              if (!saved.savedFilePath) {
                resolve(url);
                return;
              }
              const now = Date.now();
              const index = readIndex();
              index[url] = { filePath: saved.savedFilePath, savedAt: now, lastAccessAt: now };
              verifiedImageUrls.add(url);
              writeIndex(index);
              evictOldImages(index);
              resolve(saved.savedFilePath);
            },
            fail() {
              resolve(url);
            },
          });
        } catch (_error) {
          resolve(url);
        }
      },
      fail() {
        resolve(url);
      },
    });
  }).then((result) => {
    pendingDownloads.delete(url);
    listeners.clear();
    return result;
  });

  pendingDownloads.set(url, { task, listeners });
  return task;
}
