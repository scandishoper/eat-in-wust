import type { HomeFeed } from '../data/models';

export const HOME_FRESH_MS = 60_000;
const OFFLINE_MS = 24 * 60 * 60_000;
const STORAGE_KEY = 'eat-home-feed-v1';
/** Rollback servers have no version; derive one so changed legacy data still refreshes. */
export function legacyHomeFeedVersion(value: unknown): string {
  const text = JSON.stringify(value) || '';
  let hash = 2166136261;
  for (let i = 0; i < text.length; i++) hash = Math.imul(hash ^ text.charCodeAt(i), 16777619);
  return `legacy-${(hash >>> 0).toString(16)}`;
}
interface Entry { feed: HomeFeed; checkedAt: number }
type Reply = HomeFeed | { schemaVersion: 1; version: string; unchanged: true };
interface Dependencies {
  request: (scope: string, version?: string) => Promise<Reply>;
  environment: () => string;
  read: (key: string) => unknown;
  write: (key: string, value: unknown) => void;
  now?: () => number;
}
export function createHomeFeedCache(deps: Dependencies) {
  const now = deps.now || Date.now;
  const entries = new Map<string, Entry>(), inflight = new Map<string, Promise<{ feed: HomeFeed; stale: boolean }>>();
  const keyFor = (scope: string) => JSON.stringify([deps.environment(), scope]);
  let restored = false;
  function restore() {
    if (restored) return; restored = true;
    try {
      const stored = deps.read(STORAGE_KEY);
      if (!Array.isArray(stored)) return;
      stored.slice(-8).forEach(item => {
        if (!Array.isArray(item) || item.length !== 2) return;
        const [key, e] = item;
        if (typeof key === 'string' && e && Number.isFinite(e.checkedAt) && valid(e.feed) && now() >= e.checkedAt && now() - e.checkedAt < OFFLINE_MS) entries.set(key, e);
      });
    } catch (_) { /* Corrupt/disabled storage must not prevent online access. */ }
  }
  function valid(feed: HomeFeed): boolean {
    return !!feed && feed.schemaVersion === 1 && typeof feed.version === 'string' && typeof feed.scope === 'string'
      && ['AUTO', 'MANUAL', 'MIXED', 'LEGACY'].includes(feed.recommendationMode)
      && Array.isArray(feed.recommendations) && feed.recommendations.length <= 80 && Array.isArray(feed.stalls)
      && feed.recommendations.every(r => !!r && typeof r.id === 'string') && feed.stalls.every(r => !!r && typeof r.id === 'string');
  }
  function save(key: string, value: Entry) {
    entries.delete(key); entries.set(key, value);
    while (entries.size > 8) entries.delete(entries.keys().next().value!);
    try { deps.write(STORAGE_KEY, Array.from(entries.entries())); } catch (_) { /* Memory cache still works. */ }
  }
  function peek(scope: string) {
    restore(); const e = entries.get(keyFor(scope));
    return e && now() >= e.checkedAt && now() - e.checkedAt < OFFLINE_MS ? e.feed : undefined;
  }
  function fresh(scope: string) {
    restore(); const e = entries.get(keyFor(scope));
    return !!e && now() >= e.checkedAt && now() - e.checkedAt < HOME_FRESH_MS;
  }
  function get(scope: string, force = false): Promise<{ feed: HomeFeed; stale: boolean }> {
    restore(); const key = keyFor(scope), existing = entries.get(key);
    if (inflight.has(key)) return inflight.get(key)!;
    if (!force && fresh(scope)) return Promise.resolve({ feed: existing!.feed, stale: false });
    const pending = (async () => {
      try {
        const response = await deps.request(scope, existing ? existing.feed.version : undefined);
        const feed = 'unchanged' in response && response.unchanged ? existing && existing.feed : response as HomeFeed;
        if (!feed || !valid(feed) || feed.scope !== scope || ('unchanged' in response && response.unchanged && response.version !== feed.version)) throw new Error('首页数据版本无效');
        save(key, { feed, checkedAt: now() });
        return { feed, stale: false };
      } catch (e) {
        // Do not mask explicit scope/auth/validation errors with obsolete content.
        const status = (e as { statusCode?: number }).statusCode;
        if (existing && (!status || status >= 500) && now() >= existing.checkedAt && now() - existing.checkedAt < OFFLINE_MS) return { feed: existing.feed, stale: true };
        throw e;
      } finally { inflight.delete(key); }
    })();
    inflight.set(key, pending); return pending;
  }
  return { get, peek, fresh };
}

/** Stable chunks, no re-ranking, wrapping or duplicates in a partial final batch. */
export function homeRecommendationBatch<T>(items: T[], round: number): T[] {
  const count = Math.ceil(items.length / 5);
  const offset = count ? (Math.max(0, Math.floor(round)) % count) * 5 : 0;
  return items.slice(offset, offset + 5);
}
