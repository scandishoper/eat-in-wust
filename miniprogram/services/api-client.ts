import { foodDataConfig } from "../config/food-data";
import { getLoginCode, sessionKey as SESSION_STORAGE_KEY } from "../config/target";
import { clearPrivateMealSession, privateMealEpoch, retainPrivateFile, trackPrivateTask, discardPrivateFile, cachedPrivatePhoto } from './private-meal-session';

interface ApiEnvelope<T> {
  data?: T;
  error?: { code?: string; message?: string; requestId?: string };
}

interface WeChatSessionPayload {
  token: string;
  expiresAt: string;
  user: { nickname: string; avatarMediaId: string | null };
}

let sessionTokenMemory: string | undefined;
let loginPromise: Promise<WeChatSessionPayload> | undefined;
let authGeneration = 0;
const logoutListeners = new Set<() => void>();
/** Ephemeral UI drafts follow explicit logout, not transparent session renewal. */
export function observeApiLogout(listener: () => void) {
  logoutListeners.add(listener);
  return () => { logoutListeners.delete(listener); };
}

export class ApiClientError extends Error {
  readonly statusCode: number;
  readonly code: string;
  readonly requestId?: string;

  constructor(message: string, statusCode = 0, code = "NETWORK_ERROR", requestId?: string) {
    super(message);
    this.name = "ApiClientError";
    this.statusCode = statusCode;
    this.code = code;
    this.requestId = requestId;
  }
}

type ApiQuery = object;

function toQueryString(query: ApiQuery): string {
  const typedQuery = query as Record<string, string | number | undefined>;
  const entries = Object.keys(typedQuery)
    .filter((key) => typedQuery[key] !== undefined && typedQuery[key] !== "")
    .map((key) => `${encodeURIComponent(key)}=${encodeURIComponent(String(typedQuery[key]))}`);
  return entries.length ? `?${entries.join("&")}` : "";
}

function requestOnce<T>(
  path: string,
  query: ApiQuery,
  method: "GET" | "POST" | "PUT" | "DELETE" = "GET",
  data?: object,
  token?: string,
): Promise<T> {
  return new Promise((resolve, reject) => {
    wx.request({
      url: `${foodDataConfig.apiBaseUrl}${path}${toQueryString(query)}`,
      method,
      timeout: 10_000,
      header: {
        Accept: "application/json",
        ...(data ? { "Content-Type": "application/json" } : {}),
        ...(token ? { Authorization: `Bearer ${token}` } : {}),
      },
      data,
      success(response) {
        const body = (response.data || {}) as ApiEnvelope<T>;
        if (response.statusCode >= 200 && response.statusCode < 300 && body.data !== undefined) {
          resolve(body.data);
          return;
        }
        reject(new ApiClientError(
          body.error?.message || "菜品服务暂时不可用",
          response.statusCode,
          body.error?.code || "HTTP_ERROR",
          body.error?.requestId,
        ));
      },
      fail(error) {
        reject(new ApiClientError(error.errMsg || "网络请求失败"));
      },
    });
  });
}

/** GET 是幂等读取：仅网络失败重试一次，不重试明确的 HTTP 业务错误。 */
export async function apiGet<T>(
  path: string,
  query: ApiQuery = {},
): Promise<T> {
  try {
    return await requestOnce<T>(path, query);
  } catch (error) {
    if (error instanceof ApiClientError && error.statusCode === 0) {
      return requestOnce<T>(path, query);
    }
    throw error;
  }
}

/**
 * Public reads may use an already-established session to enrich the response, but must
 * never trigger wx.login. An expired token falls back to the same anonymous public read.
 */
export async function apiGetOptionalAuthenticated<T>(
  path: string,
  query: ApiQuery = {},
): Promise<T> {
  const token = getStoredSessionToken();
  if (!token) return apiGet<T>(path, query);
  try {
    return await requestOnce<T>(path, query, "GET", undefined, token);
  } catch (error) {
    if (error instanceof ApiClientError && error.statusCode === 401) {
      return apiGet<T>(path, query);
    }
    if (error instanceof ApiClientError && error.statusCode === 0) {
      return requestOnce<T>(path, query, "GET", undefined, token);
    }
    throw error;
  }
}

export async function apiPost<T>(path: string, data: object, token?: string): Promise<T> {
  return requestOnce<T>(path, {}, "POST", data, token);
}

/** Telemetry must not acquire/renew a session or prompt a login. */
export async function apiPostExistingSession<T>(path: string, data: object): Promise<T | undefined> {
  const token = getStoredSessionToken();
  if (!token) return undefined;
  return requestOnce<T>(path, {}, 'POST', data, token);
}
export function hasApiSession(): boolean { return Boolean(getStoredSessionToken()); }

export async function apiPut<T>(path: string, data: object, token?: string): Promise<T> {
  return requestOnce<T>(path, {}, "PUT", data, token);
}

function getStoredSessionToken(): string {
  if (sessionTokenMemory !== undefined) return sessionTokenMemory;
  try {
    const token = wx.getStorageSync(SESSION_STORAGE_KEY);
    sessionTokenMemory = typeof token === "string" ? token : "";
    return sessionTokenMemory;
  } catch (_error) {
    sessionTokenMemory = "";
    return "";
  }
}

function saveSessionToken(token: string): void {
  if (getStoredSessionToken() !== token) clearPrivateMealSession();
  sessionTokenMemory = token;
  wx.setStorageSync(SESSION_STORAGE_KEY, token);
}

/** 登录凭证来自构建时选定的环境，仅在当前请求中使用。 */
export async function loginWithWechat(): Promise<WeChatSessionPayload> {
  if (loginPromise) return loginPromise;

  const generation = authGeneration;
  const request = (async () => {
    const code = await getLoginCode();
    if (generation !== authGeneration) throw new ApiClientError('登录状态已改变');
    const session = await apiPost<WeChatSessionPayload>("/auth/wechat", { code });
    if (generation !== authGeneration) throw new ApiClientError('登录状态已改变');
    saveSessionToken(session.token);
    return session;
  })();
  loginPromise = request;
  try {
    return await request;
  } finally {
    if (loginPromise === request) loginPromise = undefined;
  }
}

export async function apiGetAuthenticated<T>(path: string, query: ApiQuery = {}): Promise<T> {
  return requestAuthenticated<T>(path, query, "GET");
}

async function requestAuthenticated<T>(
  path: string,
  query: ApiQuery,
  method: "GET" | "POST" | "PUT" | "DELETE",
  data?: object,
): Promise<T> {
  const generation = authGeneration;
  const token = getStoredSessionToken() || (await loginWithWechat()).token;
  if (generation !== authGeneration) throw new ApiClientError('登录状态已改变');
  try {
    return await requestOnce<T>(path, query, method, data, token);
  } catch (error) {
    if (error instanceof ApiClientError && error.statusCode === 401 && generation === authGeneration && token === getStoredSessionToken()) {
      const session = await loginWithWechat();
      return requestOnce<T>(path, query, method, data, session.token);
    }
    throw error;
  }
}

export async function apiPutAuthenticated<T>(path: string, data: object): Promise<T> {
  return requestAuthenticated<T>(path, {}, "PUT", data);
}

export async function apiPostAuthenticated<T>(path: string, data: object): Promise<T> {
  return requestAuthenticated<T>(path, {}, "POST", data);
}

export async function apiDeleteAuthenticated<T>(path: string): Promise<T> {
  // 微信运行时可能为无 body 的写请求附带 application/json；发送空对象保持 Go 解析稳定。
  return requestAuthenticated<T>(path, {}, "DELETE", {});
}

export async function apiUploadAuthenticated<T>(path: string, filePath: string, formData: Record<string, string>): Promise<T> {
  const epoch = privateMealEpoch();
  const token = getStoredSessionToken() || (await loginWithWechat()).token;
  const privateUpload = formData.purpose === 'MEAL_RECORD';
  if (privateUpload && epoch !== privateMealEpoch()) throw new ApiClientError('登录状态已改变，请重试');
  return new Promise((resolve, reject) => {
    let untrack = () => {};
    const task = wx.uploadFile({
    url: `${foodDataConfig.apiBaseUrl}${path}`, filePath, name: "file", formData,
    header: { Authorization: `Bearer ${token}` },
    success(response) { if (privateUpload && epoch !== privateMealEpoch()) { reject(new ApiClientError('登录状态已改变')); return; } try { const body = JSON.parse(response.data || "{}") as ApiEnvelope<T>; if (response.statusCode >= 200 && response.statusCode < 300 && body.data !== undefined) resolve(body.data); else reject(new ApiClientError(body.error?.message || "图片上传失败", response.statusCode, body.error?.code || "HTTP_ERROR")); } catch { reject(new ApiClientError("图片上传响应无效", response.statusCode)) } },
    fail(error) { reject(new ApiClientError(error.errMsg || "图片上传失败")) },
    complete() { untrack(); },
    });
    if (privateUpload) untrack = trackPrivateTask(task);
  });
}

export async function logoutApiSession(): Promise<void> {
  const token = getStoredSessionToken();
  authGeneration += 1;
  for (const listener of logoutListeners) {
    try { listener(); } catch { /* A detached UI must not interrupt logout. */ }
  }
  loginPromise = undefined;
  sessionTokenMemory = '';
  wx.removeStorageSync(SESSION_STORAGE_KEY);
  clearPrivateMealSession();
  if (!token) return;
  try {
    await apiPost<{ loggedOut: boolean }>("/auth/logout", {}, token);
  } finally {
    sessionTokenMemory = "";
    wx.removeStorageSync(SESSION_STORAGE_KEY);
    clearPrivateMealSession();
  }
}

export async function ensureApiSession() { return getStoredSessionToken() || (await loginWithWechat()).token; }

/** Only the dedicated private route may receive our session token. */
export async function apiDownloadMealPhoto(path: string): Promise<string> {
  if (!/^\/api\/v1\/me\/meal-records\/media\/[0-9a-f-]{36}\/(thumbnail|medium|display)$/.test(path)) throw new Error('INVALID_PRIVATE_MEDIA');
  await ensureApiSession();
  return cachedPrivatePhoto(path,()=>downloadMealPhoto(path));
}
async function downloadMealPhoto(path: string, renewed = false): Promise<string> {
  const token = getStoredSessionToken() || (await loginWithWechat()).token;
  const version = privateMealEpoch();
  const download = (bearer: string) => new Promise<string>((resolve,reject) => {
    let untrack = () => {};
    const task = wx.downloadFile({url: `${foodDataConfig.apiBaseUrl}${path.slice('/api/v1'.length)}`,header: {Authorization: `Bearer ${bearer}`},
      success(res) {
        if (res.statusCode === 200 && retainPrivateFile(res.tempFilePath, version)) resolve(res.tempFilePath);
        else { discardPrivateFile(res.tempFilePath); reject(new ApiClientError('饭图暂时不可用',res.statusCode)); }
      },fail() { reject(new ApiClientError('饭图下载失败')); },complete() { untrack(); },
    }); untrack = trackPrivateTask(task);
  });
  try { return await download(token); }
  catch (error) {
    if (!renewed && error instanceof ApiClientError && error.statusCode === 401 && version === privateMealEpoch()) {
      await loginWithWechat(); return downloadMealPhoto(path, true);
    }
    throw error;
  }
}
