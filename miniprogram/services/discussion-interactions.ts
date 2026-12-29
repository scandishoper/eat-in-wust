import { apiDeleteAuthenticated, apiPutAuthenticated, observeApiLogout } from './api-client';
export type LikeState = {likeCount: number; likedByMe: boolean};
type Kind = 'comment' | 'reply';
const listeners = new Map<string, Set<(state: LikeState) => void>>();
const pending = new Set<string>();
let epoch = 0;
observeApiLogout(() => { epoch++; pending.clear(); for (const list of listeners.values()) for (const fn of list) fn({ likeCount: -1, likedByMe: false }); });
export function observeDiscussionLike(kind: Kind, id: string, listener: (state: LikeState) => void) {
  const key = kind + ':' + id;
  let list = listeners.get(key); if (!list) { list = new Set(); listeners.set(key, list); }
  list.add(listener);
  return () => { list!.delete(listener); if (!list!.size) listeners.delete(key); };
}
export async function setDiscussionLike(kind: Kind, id: string, liked: boolean): Promise<LikeState> {
  const key = kind + ':' + id, version = epoch;
  if (pending.has(key)) throw new Error('操作进行中');
  pending.add(key);
  try {
    const path = `/${kind === 'comment' ? 'comments' : 'replies'}/${encodeURIComponent(id)}/like`;
    const result = liked ? await apiPutAuthenticated<LikeState>(path, {}) : await apiDeleteAuthenticated<LikeState>(path);
    if (epoch !== version) throw new Error('登录状态已改变');
    for (const fn of listeners.get(key) || []) fn(result);
    return result;
  } finally { if (epoch === version) pending.delete(key); }
}
