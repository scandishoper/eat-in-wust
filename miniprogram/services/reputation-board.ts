import type { ReputationFeedItem, ReputationFeedPage, ReputationPeriod } from "../data/models";

export const REPUTATION_CACHE_TTL_MS = 5 * 60 * 1000;
export const RECENT_REPUTATION_UNAVAILABLE = "RECENT_REPUTATION_UNAVAILABLE";
export interface ReputationBoard {
  items: ReputationFeedItem[];
  period: ReputationPeriod;
  generatedAt?: string;
  fetchedAt: number;
}
type PageLoader = (options: { period: ReputationPeriod; cursor?: string; limit: number }) => Promise<ReputationFeedPage>;

/** Cache complete boards, not independently aging pages. Never use the catalog's
 * seven-day stale/offline fallback for a time-sensitive ranking. */
export function createReputationBoardCache(loadPage: PageLoader, now = () => Date.now()) {
  const entries = new Map<ReputationPeriod, { value: ReputationBoard; expiresAt: number }>();
  const pending = new Map<ReputationPeriod, Promise<ReputationBoard>>();
  let revision = 0;
  let namespace = "";
  function invalidate() { revision += 1; entries.clear(); pending.clear(); }
  async function load(period: ReputationPeriod): Promise<ReputationBoard> {
    const fetchedAt = now();
    const items: ReputationFeedItem[] = [];
    const ids = new Set<string>();
    const cursors = new Set<string>();
    let cursor: string | undefined;
    let generatedAt: string | undefined;
    // A malformed server must never keep the device fetching indefinitely.
    for (let count = 0; count < 500; count += 1) {
      const page = await loadPage({ period, ...(cursor === undefined ? {} : { cursor }), limit: 80 });
      if (period === "recent" && (page.period !== "recent" || page.minimumRatings !== 3
        || !page.windowStart || !Number.isFinite(Date.parse(page.windowStart))
        || !page.generatedAt || !Number.isFinite(Date.parse(page.generatedAt)))) {
        // Old servers silently ignore unknown query parameters. Do not relabel
        // their lifetime response as a recent board, even if it is empty.
        throw new Error(RECENT_REPUTATION_UNAVAILABLE);
      }
      if (period === "all" && page.period && page.period !== "all") throw new Error("榜单时间范围不匹配");
      if (count === 0) generatedAt = page.generatedAt;
      page.items.forEach((item) => {
        if (!ids.has(item.id)) { ids.add(item.id); items.push(item); }
      });
      if (!page.hasMore) return { items, period, ...(generatedAt ? { generatedAt } : {}), fetchedAt };
      if (!page.nextCursor || cursors.has(page.nextCursor)) throw new Error("口碑榜分页游标异常");
      cursors.add(page.nextCursor);
      cursor = page.nextCursor;
    }
    throw new Error("口碑榜分页超出安全范围");
  }
  return {
    invalidate,
    getRevision: () => revision,
    async get(period: ReputationPeriod, apiNamespace: string, refresh = false): Promise<ReputationBoard> {
      if (namespace !== apiNamespace) { namespace = apiNamespace; invalidate(); }
      if (refresh) invalidate();
      const entry = entries.get(period);
      if (entry && now() < entry.expiresAt) return entry.value;
      const running = pending.get(period);
      if (running) return running;
      const startedAt = now();
      const requestRevision = revision;
      const task = load(period).then((value) => {
        if (requestRevision === revision) entries.set(period, { value, expiresAt: startedAt + REPUTATION_CACHE_TTL_MS });
        if (pending.get(period) === task) pending.delete(period);
        return value;
      }, (error) => {
        if (pending.get(period) === task) pending.delete(period);
        throw error;
      });
      pending.set(period, task);
      return task;
    },
  };
}
