import { storagePrefix } from "../config/target";
import { MultiFilter, filterQuery, randomCategoryQuery } from './multi-filter';
import type { HomeFeed } from '../data/models';
import { createHomeFeedCache, legacyHomeFeedVersion } from './home-feed-cache';
export { homeRecommendationBatch } from './home-feed-cache';
export { observeDiscussionLike, setDiscussionLike } from './discussion-interactions';
export { queueCommentRead, observeReadingContext, setDiscussionReading, isReadingContextAllowed } from './comment-reading';
import type { CommentReplyGroup } from '../data/models';
export { createMealRecord, updateMealRecord, deleteMealRecord, getMealRecord, getMealRecords, getMealSummary, getMealPhotos, getMealOverview, getRecentMealDishes, mealRevision, mealChangesSince } from './meal-record-service';
export { getMealCapabilities, getRecentMealFoods, createOpenMealRecord, updateMealSource, saveCommentAsMeal, getCatalogLeadRequests, submitCatalogLead, withdrawCatalogLead } from './meal-record-service';
import type { CommentReply, CommentThreadPage, ReplyNotification } from '../data/models';
import {
  Canteen,
  DishDetailData,
  Dish,
  DishFeedItem,
  DishFeedOptions,
  DishFeedPage,
  DishComment,
  DishRating,
  DishRatingSummary,
  DishSearchResult,
  Floor,
  Stall,
  StallFeedItem,
  StallFeedOptions,
  StallPrimaryCategory,
  StallRatingSummaryV2,
  StallSearchResult,
  RandomDishOptions,
  ReputationFeedPage,
  ReputationPeriod,
  SearchResultGroups,
  SearchPageOptions,
  CommentReportReason,
  PublicCommentFeedItem,
  PublicCommentFeedPage,
  CatalogSubmissionReceipt,
  CreateCatalogSubmissionInput,
  MyCatalogSubmission,
  UserProfile,
  UserExperienceProfile,
} from "../data/models";
import {
  ApiClientError,
  apiDeleteAuthenticated,
  apiGet,
  apiGetAuthenticated,
  apiGetOptionalAuthenticated,
  apiPostAuthenticated,
  apiPutAuthenticated,
  apiUploadAuthenticated,
} from "./api-client";
import {
  DEV_USE_TOP_RATED_DISH_AS_STALL_COVER,
  getEffectiveApiBaseUrl,
  resolveApiUrl,
} from "../config/food-data";
import { clearLocalDataCache, readLocalCachedData } from "./local-data-cache";
import { searchFood, SearchRead } from "./search-food";
import { pickRandomFloorDish } from "./random-floor";
import { createReputationBoardCache } from "./reputation-board";
export { REPUTATION_CACHE_TTL_MS, RECENT_REPUTATION_UNAVAILABLE } from "./reputation-board";

const reputationBoardCache = createReputationBoardCache((options) => getReputationFeed(options));
const homeFeedCache = createHomeFeedCache({
  environment: getEffectiveApiBaseUrl,
  read: key => wx.getStorageSync(storagePrefix + key),
  write: (key, value) => wx.setStorageSync(storagePrefix + key, value),
  request: async (scope, version) => {
    try {
      return await apiGet<HomeFeed | { schemaVersion: 1; version: string; unchanged: true }>('/home/feed', { canteenId: scope === 'all' ? undefined : scope, version });
    } catch (error) {
      // API rollback compatibility, not a fallback for an invalid/deleted canteen.
      if (!(error instanceof ApiClientError) || error.statusCode !== 404 || error.code === 'SCOPE_NOT_FOUND') throw error;
      const canteenId = scope === 'all' ? undefined : scope;
      const [dishes, stalls] = await Promise.all([apiGet<DishFeedPage>('/dishes/feed', { canteenId, limit: 80 }), apiGet<StallFeedItem[]>('/stalls/feed', { canteenId })]);
      return { schemaVersion: 1, version: legacyHomeFeedVersion([dishes.items, stalls]), scope, recommendationMode: 'LEGACY', recommendations: dishes.items, stalls };
    }
  },
});
function resolveHomeFeed(feed: HomeFeed): HomeFeed {
  return { ...feed, recommendations: feed.recommendations.map(resolveDishCardMedia), stalls: feed.stalls.map(toStallFeedItem) };
}
export function peekHomeFeed(canteenId?: string) {
  const feed = homeFeedCache.peek(canteenId || 'all');
  return feed ? resolveHomeFeed(feed) : undefined;
}
export function isHomeFeedFresh(canteenId?: string) { return homeFeedCache.fresh(canteenId || 'all'); }
export async function getHomeFeed(canteenId?: string, force = false) {
  const result = await homeFeedCache.get(canteenId || 'all', force);
  return { ...result, feed: resolveHomeFeed(result.feed) };
}
export function getReputationRevision(): number { return reputationBoardCache.getRevision(); }
export function getReputationBoard(period: ReputationPeriod, refresh = false) {
  return reputationBoardCache.get(period, getEffectiveApiBaseUrl(), refresh);
}

/** 评分提交成功后通知首页刷新窗口口碑卡片的轻量标记。 */
export const STALL_REPUTATION_REFRESH_STORAGE_KEY = storagePrefix + "stall-reputation-refresh-token";
/** 评分或评论改变后，通知“我的评价”页面按需刷新本地快照。 */
export const PERSONAL_EVALUATIONS_REFRESH_STORAGE_KEY = storagePrefix + "personal-evaluations-refresh-token";
/** 用户资料修改后，让“我的”页在下次显示时刷新。 */
export const USER_PROFILE_REFRESH_STORAGE_KEY = storagePrefix + "user-profile-refresh-token";
let discussionRefreshToken = 0;
export function getDiscussionRefreshToken(): number { return discussionRefreshToken; }

function resolveCommentMediaUrls(comment: DishComment): DishComment {
  return {
    ...comment,
    images: Array.isArray(comment.images) ? comment.images.map(resolveApiUrl) : [],
    imageDisplayUrls: Array.isArray(comment.imageDisplayUrls) ? comment.imageDisplayUrls.map(resolveApiUrl) : [],
    authorAvatarFileId: comment.authorAvatarFileId ? resolveAvatarMediaUrl(comment.authorAvatarFileId) : "",
    replyPreview: (comment.replyPreview || []).map(resolveReply),
  };
}

/** 头像只需缩略图；后端 profile 返回的 avatar URL 是 display 路由。 */
function resolveAvatarMediaUrl(value: string): string {
  const resolved = resolveApiUrl(value);
  return resolved.replace(/(\/api\/v1\/media\/[^/?#]+)(?:\/thumbnail|\/medium)?$/, "$1/thumbnail");
}

/** 评价主列表图片占用更大展示面积，使用 medium 避免 320px 缩略图被放大。 */
function resolveCommentFeedMediaUrl(value: string): string {
  const resolved = resolveApiUrl(value);
  return resolved.replace(/(\/api\/v1\/media\/[^/?#]+)(?:\/thumbnail|\/medium)?$/, "$1/medium");
}

function resolveProfileMediaUrl(profile: UserProfile): UserProfile {
  return {
    ...profile,
    avatarFileId: profile.avatarFileId ? resolveAvatarMediaUrl(profile.avatarFileId) : "",
  };
}

interface DishMediaSource {
  cover?: Dish["cover"];
  image?: string;
}

function resolvePublicCommentFeedItem(item: PublicCommentFeedItem): PublicCommentFeedItem {
  const resolved = resolveCommentMediaUrls(item);
  return {
    ...resolved,
    images: resolved.images.map(resolveCommentFeedMediaUrl),
    dishImage: item.dishImage ? resolveApiUrl(item.dishImage) : undefined,
  } as PublicCommentFeedItem;
}

/** 将后端相对的菜品封面 URL 解析为当前 API 环境的绝对 URL。 */
function resolveDishCoverUrls<T extends DishMediaSource>(dish: T): T {
  if (!dish.cover) return dish;
  return {
    ...dish,
    cover: {
      ...dish.cover,
      thumbnailUrl: resolveApiUrl(dish.cover.thumbnailUrl),
      mediumUrl: resolveApiUrl(dish.cover.mediumUrl),
      displayUrl: resolveApiUrl(dish.cover.displayUrl),
    },
  };
}

/** 小尺寸榜单行使用 thumbnail；无封面时保留现有静态 image fallback。 */
function resolveDishThumbnailMedia<T extends DishMediaSource>(dish: T): T {
  const resolved = resolveDishCoverUrls(dish);
  return resolved.cover ? { ...resolved, image: resolved.cover.thumbnailUrl } : resolved;
}

/** 双列菜品卡和推荐卡使用 medium，避免 320px 缩略图在高像素密度屏幕上被放大。 */
function resolveDishCardMedia<T extends DishMediaSource>(dish: T): T {
  const resolved = resolveDishCoverUrls(dish);
  return resolved.cover ? { ...resolved, image: resolved.cover.mediumUrl } : resolved;
}

/** 菜品详情和随机大卡使用 display。 */
function resolveDishDisplayMedia<T extends DishMediaSource>(dish: T): T {
  const resolved = resolveDishCoverUrls(dish);
  return resolved.cover ? { ...resolved, image: resolved.cover.displayUrl } : resolved;
}

export function markStallReputationChanged(): void {
  // Memory invalidation must still work when wx storage is unavailable/full.
  reputationBoardCache.invalidate();
  try {
    wx.setStorageSync(STALL_REPUTATION_REFRESH_STORAGE_KEY, Date.now());
    clearLocalDataCache("catalog:");
  } catch (error) {
    console.warn("mark stall reputation changed failed", error);
  }
}

export function getStallReputationRefreshToken(): number {
  try {
    const value = Number(wx.getStorageSync(STALL_REPUTATION_REFRESH_STORAGE_KEY));
    return Number.isFinite(value) && value > 0 ? value : 0;
  } catch (error) {
    console.warn("read stall reputation refresh token failed", error);
    return 0;
  }
}

export function markPersonalEvaluationsChanged(): void {
  try {
    wx.setStorageSync(PERSONAL_EVALUATIONS_REFRESH_STORAGE_KEY, Date.now());
  } catch (error) {
    console.warn("mark personal evaluations changed failed", error);
  }
}

export function getPersonalEvaluationsRefreshToken(): number {
  try {
    const value = Number(wx.getStorageSync(PERSONAL_EVALUATIONS_REFRESH_STORAGE_KEY));
    return Number.isFinite(value) && value > 0 ? value : 0;
  } catch (error) {
    console.warn("read personal evaluations refresh token failed", error);
    return 0;
  }
}

export function markUserProfileChanged(): void {
  try {
    wx.setStorageSync(USER_PROFILE_REFRESH_STORAGE_KEY, Date.now());
  } catch (error) {
    console.warn("mark user profile changed failed", error);
  }
}

export function getUserProfileRefreshToken(): number {
  try {
    const value = Number(wx.getStorageSync(USER_PROFILE_REFRESH_STORAGE_KEY));
    return Number.isFinite(value) && value > 0 ? value : 0;
  } catch (error) {
    console.warn("read user profile refresh token failed", error);
    return 0;
  }
}

interface ApiDishRatingState {
  dishId: string;
  averageScore: number | null;
  ratingCount: number;
  currentUserRating: DishRating | null;
}

const searchRequestCache = new Map<string, Promise<SearchResultGroups>>();

const STATIC_REFERENCE_CACHE_TTL_MS = 12 * 60 * 60 * 1000;
const CATALOG_CACHE_TTL_MS = 60 * 60 * 1000;
const RATING_CATALOG_CACHE_TTL_MS = 10 * 60 * 1000;
const REFERENCE_CACHE_VERSION = "v2-donglanan";
const CATALOG_LOCATION_CACHE_VERSION = "v1-stall-address";
// 窗口响应新增了后端每日生成的 derivedCover；提升版本，避免旧版
// “无封面”快照在最长离线宽限期内继续遮蔽最新目录数据。
const STALL_FEED_CACHE_VERSION = "v4-address";

function getCatalogCacheKey(key: string): string {
  // 按服务地址隔离首页快照。
  return `catalog:${getEffectiveApiBaseUrl()}:${key}`;
}

export class FoodDataError extends Error {
  readonly operation: string;
  readonly originalError: unknown;

  constructor(operation: string, originalError: unknown) {
    super(`Food data operation failed: ${operation}`);
    this.name = "FoodDataError";
    this.operation = operation;
    this.originalError = originalError;
  }
}

/** 新应用静态业务数据只通过 Go HTTP API 读取，不再保留旧提供方或 Mock 运行时分支。 */
async function readStaticData<T>(operation: string, httpTask: () => Promise<T>): Promise<T> {
  try {
    return await httpTask();
  } catch (error) {
    throw new FoodDataError(operation, error);
  }
}

async function readCachedStaticData<T>(
  operation: string,
  key: string,
  maxAgeMs: number,
  httpTask: () => Promise<T>,
): Promise<T> {
  return readStaticData(operation, () => readLocalCachedData(getCatalogCacheKey(key), maxAgeMs, httpTask));
}

function normalizeStallPrimaryCategory(value: unknown): StallPrimaryCategory {
  return value === "rice"
    || value === "noodles"
    || value === "snack"
    || value === "dessert"
    || value === "drink"
    || value === "other"
    ? value
    : "other";
}

function normalizeStall<T extends Stall | StallFeedItem>(stall: T): T & { primaryCategory: StallPrimaryCategory } {
  const derivedCover = stall.derivedCover ? {
    ...stall.derivedCover,
    thumbnailUrl: resolveApiUrl(stall.derivedCover.thumbnailUrl),
    mediumUrl: resolveApiUrl(stall.derivedCover.mediumUrl),
    displayUrl: resolveApiUrl(stall.derivedCover.displayUrl),
  } : null;
  return {
    ...stall,
    primaryCategory: normalizeStallPrimaryCategory(stall.primaryCategory),
    derivedCover,
  } as T & { primaryCategory: StallPrimaryCategory };
}

/** 首页双列窗口卡使用 medium。 */
function resolveStallCardMedia<T extends Stall | StallFeedItem>(stall: T): T & { primaryCategory: StallPrimaryCategory } {
  const resolved = normalizeStall(stall);
  return DEV_USE_TOP_RATED_DISH_AS_STALL_COVER && resolved.derivedCover?.mediumUrl
    ? { ...resolved, image: resolved.derivedCover.mediumUrl }
    : resolved;
}

/** 窗口详情头图使用 display。 */
function resolveStallDisplayMedia<T extends Stall>(stall: T): T & { primaryCategory: StallPrimaryCategory } {
  const resolved = normalizeStall(stall);
  return DEV_USE_TOP_RATED_DISH_AS_STALL_COVER && resolved.derivedCover?.displayUrl
    ? { ...resolved, image: resolved.derivedCover.displayUrl }
    : resolved;
}

function toStallFeedItem(stall: StallFeedItem | (Stall & { floorName?: string })): StallFeedItem {
  const { dishIds: _dishIds, ...feedItem } = stall as Stall & { floorName?: string };
  const normalized = resolveStallCardMedia(feedItem as StallFeedItem);
  return {
    ...normalized,
    floorName: normalized.floorName || "楼层待补充",
  };
}

async function requestStallFeed(options: StallFeedOptions): Promise<StallFeedItem[]> {
  try {
    return await apiGet<StallFeedItem[]>("/stalls/feed", {
      canteenId: options.canteenId,
      floorId: options.floorId,
      primaryCategory: options.primaryCategory,
    });
  } catch (error) {
    // 滚动部署或服务端尚未升级时兼容旧目录接口。只对明确的 404
    // 回退，避免把新接口的真实服务异常静默掩盖成第二次请求。
    if (!(error instanceof ApiClientError) || error.statusCode !== 404) throw error;
    return apiGet<Array<Stall & { floorName?: string }>>("/stalls", {
      canteenId: options.canteenId,
      floorId: options.floorId,
      primaryCategory: options.primaryCategory,
    }).then((stalls) => stalls.map(toStallFeedItem));
  }
}

export async function getCanteens(): Promise<Canteen[]> {
  return readCachedStaticData("getCanteens", `canteens:${REFERENCE_CACHE_VERSION}`, STATIC_REFERENCE_CACHE_TTL_MS, () => apiGet<Canteen[]>("/canteens"));
}

export async function getCanteenById(id: string): Promise<Canteen | undefined> {
  return readCachedStaticData("getCanteenById", `canteen:${id}`, STATIC_REFERENCE_CACHE_TTL_MS, () => apiGet<Canteen>(`/canteens/${encodeURIComponent(id)}`).catch((error: { statusCode?: number }) => error.statusCode === 404 ? undefined : Promise.reject(error)));
}

export async function getFloorsByCanteen(canteenId: string): Promise<Floor[]> {
  return readCachedStaticData("getFloorsByCanteen", `floors:canteen:${canteenId}`, STATIC_REFERENCE_CACHE_TTL_MS, () => apiGet<Floor[]>(`/canteens/${encodeURIComponent(canteenId)}/floors`));
}

export async function getFloorById(id: string): Promise<Floor | undefined> {
  return readCachedStaticData("getFloorById", `floor:${id}`, STATIC_REFERENCE_CACHE_TTL_MS, () => apiGet<Floor>(`/floors/${encodeURIComponent(id)}`).catch((error: { statusCode?: number }) => error.statusCode === 404 ? undefined : Promise.reject(error)));
}

export async function getStallsByFloor(floorId: string): Promise<Stall[]> {
  const stalls = await readCachedStaticData(
    "getStallsByFloor",
    `stalls:${CATALOG_LOCATION_CACHE_VERSION}:floor:${floorId}`,
    CATALOG_CACHE_TTL_MS,
    () => apiGet<Stall[]>("/stalls", { floorId }).then((items) => items.map(normalizeStall)),
  );
  return stalls.map(resolveStallCardMedia);
}

export async function getStallsByCanteen(canteenId: string): Promise<Stall[]> {
  const stalls = await readCachedStaticData(
    "getStallsByCanteen",
    `stalls:${CATALOG_LOCATION_CACHE_VERSION}:canteen:${canteenId}`,
    CATALOG_CACHE_TTL_MS,
    () => apiGet<Stall[]>("/stalls", { canteenId }).then((items) => items.map(normalizeStall)),
  );
  return stalls.map(resolveStallCardMedia);
}

/**
 * 首页窗口流：按食堂和窗口主营类型查询，并在 service 层一次补全楼层名称。
 * primaryCategory 是窗口自身的稳定字段，不从菜品类别反推。
 */
export async function getStallFeed(options: StallFeedOptions = {}): Promise<StallFeedItem[]> {
  const stalls = await readCachedStaticData(
    "getStallFeed",
    `stalls:feed:${STALL_FEED_CACHE_VERSION}:${options.canteenId || "all"}:${options.floorId || "all"}:${options.primaryCategory || "all"}`,
    RATING_CATALOG_CACHE_TTL_MS,
    () => requestStallFeed(options).then((stalls) => stalls.map(toStallFeedItem)),
  );
  // 已缓存的旧快照可能仍把 image 指向 thumbnail；读取后重新映射即可立即生效。
  return stalls.filter((stall) => (!options.canteenId || stall.canteenId === options.canteenId) && (!options.floorId || stall.floorId === options.floorId)).map(toStallFeedItem);
}

export async function getStallById(id: string): Promise<Stall | undefined> {
  const stall = await readCachedStaticData("getStallById", `stall:${CATALOG_LOCATION_CACHE_VERSION}:${id}`, RATING_CATALOG_CACHE_TTL_MS, () => apiGet<Stall>(`/stalls/${encodeURIComponent(id)}`).then(normalizeStall).catch((error: { statusCode?: number }) => error.statusCode === 404 ? undefined : Promise.reject(error)));
  return stall ? resolveStallDisplayMedia(stall) : undefined;
}

export async function getDishesByStall(stallId: string): Promise<Dish[]> {
  const dishes = await readCachedStaticData("getDishesByStall", `dishes:${CATALOG_LOCATION_CACHE_VERSION}:stall:${stallId}`, CATALOG_CACHE_TTL_MS, () => apiGet<Dish[]>(`/stalls/${encodeURIComponent(stallId)}/dishes`).then((items) => items.map(resolveDishCardMedia)));
  return dishes.map(resolveDishCardMedia);
}

export async function getDishesByCanteen(canteenId?: string): Promise<Dish[]> {
  const scopeKey = canteenId || "all";
  return readCachedStaticData("getDishesByCanteen", `dishes:${CATALOG_LOCATION_CACHE_VERSION}:canteen:${scopeKey}`, CATALOG_CACHE_TTL_MS, () => apiGet<Dish[]>("/dishes", canteenId ? { canteenId } : {}).then((items) => items.map(resolveDishThumbnailMedia)));
}

/** 批量读取指定菜品。用于个人评价等跨窗口聚合页，避免根据评分/评论逐条查菜品。 */
export async function getDishesByIds(dishIds: string[]): Promise<Dish[]> {
  const ids = Array.from(new Set(dishIds.filter(Boolean)));
  if (!ids.length) return [];

  return readCachedStaticData("getDishesByIds", `dishes:${CATALOG_LOCATION_CACHE_VERSION}:ids:${ids.slice().sort().join(",")}`, CATALOG_CACHE_TTL_MS, () => apiGet<Dish[]>("/dishes", { ids: ids.join(",") }).then((items) => items.map(resolveDishThumbnailMedia)));
}

/** 批量读取窗口，供跨菜品记录页补齐窗口名称，避免逐条关联查询。 */
export async function getStallsByIds(stallIds: string[]): Promise<Stall[]> {
  const ids = Array.from(new Set(stallIds.filter(Boolean)));
  if (!ids.length) return [];

  return readCachedStaticData("getStallsByIds", `stalls:${CATALOG_LOCATION_CACHE_VERSION}:ids:${ids.slice().sort().join(",")}`, CATALOG_CACHE_TTL_MS, () => apiGet<Stall[]>("/stalls", { ids: ids.join(",") }));
}

/** 批量读取楼层，作为个人记录中的位置 metadata，不参与任何筛选。 */
export async function getFloorsByIds(floorIds: string[]): Promise<Floor[]> {
  const ids = Array.from(new Set(floorIds.filter(Boolean)));
  if (!ids.length) return [];

  return readCachedStaticData("getFloorsByIds", `floors:ids:${ids.slice().sort().join(",")}`, STATIC_REFERENCE_CACHE_TTL_MS, () => apiGet<Floor[]>("/floors", { ids: ids.join(",") }));
}

export async function getDishById(id: string): Promise<Dish | undefined> {
  const dish = await readCachedStaticData("getDishById", `dish:${CATALOG_LOCATION_CACHE_VERSION}:${id}`, RATING_CATALOG_CACHE_TTL_MS, () => apiGet<Dish>(`/dishes/${encodeURIComponent(id)}`).then(resolveDishDisplayMedia).catch((error: { statusCode?: number }) => error.statusCode === 404 ? undefined : Promise.reject(error)));
  return dish ? resolveDishDisplayMedia(dish) : undefined;
}

/**
 * 首页与菜品流的轻量读取入口：云函数完成窗口、楼层和口碑的批量拼装，
 * 客户端只接收当前页实际需要渲染的卡片字段。
 */
export async function getDishFeed(options: DishFeedOptions = {}): Promise<DishFeedPage> {
  return readCachedStaticData("getDishFeed", `dishes:${CATALOG_LOCATION_CACHE_VERSION}:feed:${JSON.stringify(options)}`, RATING_CATALOG_CACHE_TTL_MS, () => apiGet<DishFeedPage>("/dishes/feed", options).then((page) => ({ ...page, items: page.items.map(resolveDishThumbnailMedia) })));
}

/** 菜品详情主体由服务端一次补全位置与口碑，避免客户端多次关联查询。 */
export async function getDishDetail(dishId: string): Promise<DishDetailData | undefined> {
  if (!dishId) {
    return undefined;
  }
  const dish = await readCachedStaticData("getDishDetail", `dish-detail:${CATALOG_LOCATION_CACHE_VERSION}:${dishId}`, RATING_CATALOG_CACHE_TTL_MS, () => apiGet<DishDetailData>(`/dishes/${encodeURIComponent(dishId)}`).then(resolveDishDisplayMedia).catch((error: { statusCode?: number }) => error.statusCode === 404 ? undefined : Promise.reject(error)));
  return dish ? resolveDishDisplayMedia(dish) : undefined;
}

/** 默认使用服务端随机；楼层模式缓存完整食堂目录以兼容尚未支持楼层筛选的接口。 */
export async function getRandomDishSuggestion(
  options: RandomDishOptions = {},
): Promise<DishFeedItem | undefined> {
  if (options.floorId) {
    if (!options.canteenId) throw new Error("筛选楼层前请选择食堂");
    const dishes = await readCachedStaticData<DishFeedItem[]>("randomFloorCatalog", `random-floor:${options.canteenId}`, RATING_CATALOG_CACHE_TTL_MS,
      () => apiGet<DishFeedItem[]>("/dishes", { canteenId: options.canteenId }));
    const chosen = pickRandomFloorDish(dishes, options);
    return chosen ? resolveDishDisplayMedia(chosen) : undefined;
  }
  const { browseCategories, ...query } = options;
  const browseCategory = browseCategories?.length
    ? Array.from(new Set(browseCategories)).join(",")
    : query.browseCategory;
  return readStaticData("getRandomDishSuggestion", () => apiGet<DishFeedItem | undefined>("/recommendations/random", {
    ...query,
    browseCategory,
  }).then((dish) => dish ? resolveDishDisplayMedia(dish) : undefined));
}

/**
 * V2 口碑榜由服务端直接聚合 ratings 与已审核 comments。
 * 排名评分和评分人数仅来自 ratings；评论数只用于辅助展示和同分可信度判断。
 */
export async function getReputationFeed(options: {
  period?: ReputationPeriod;
  canteenId?: string;
  category?: string;
  cursor?: string;
  limit?: number;
} = {}): Promise<ReputationFeedPage> {
  return readStaticData("getReputationFeed", () => apiGet<ReputationFeedPage>("/reputation", options).then((page) => ({ ...page, items: page.items.map(resolveDishThumbnailMedia) })));
}

/** 返回当前微信用户对一道菜的当前评分；不存在时为 undefined。 */
export async function getMyRating(dishId: string): Promise<DishRating | undefined> {
  const state = await getDishRatingState(dishId);
  return state.currentUserRating || undefined;
}

/** 返回当前用户全部当前评分；身份仅来自 Go Bearer session。 */
export async function getMyRatings(): Promise<DishRating[]> {
  try {
    const response = await apiGetAuthenticated<{ items: DishRating[] }>("/me/ratings", { limit: 100 });
    return Array.isArray(response.items) ? response.items : [];
  } catch (error) {
    throw new FoodDataError("getMyRatings", error);
  }
}

/** 创建或更新当前用户对该菜的唯一评分。 */
export async function setRating(dishId: string, score: number): Promise<DishRating> {
  if (!dishId || !Number.isInteger(score * 2) || score < 1 || score > 5) {
    throw new Error("评分需要在 1 到 5 分之间");
  }
  try {
    const response = await apiPutAuthenticated<ApiDishRatingState>(
      `/dishes/${encodeURIComponent(dishId)}/rating`,
      { score },
    );
    const rating = response.currentUserRating;
    if (!rating) throw new Error("评分提交后未返回当前评分");
    markStallReputationChanged();
    markPersonalEvaluationsChanged();
    return rating;
  } catch (error) {
    throw new FoodDataError("setRating", error);
  }
}

/** setRating 已是 upsert；保留此别名让调用方表达“修改已有评分”的意图。 */
export async function updateRating(dishId: string, score: number): Promise<DishRating> {
  return setRating(dishId, score);
}

/** 仅删除当前用户对该菜的评分；不会删除任何历史评论。 */
export async function removeRating(dishId: string): Promise<boolean> {
  if (!dishId) return false;
  try {
    const result = await apiDeleteAuthenticated<{ removed: boolean }>(
      `/dishes/${encodeURIComponent(dishId)}/rating`,
    );
    if (result.removed) {
      markStallReputationChanged();
      markPersonalEvaluationsChanged();
    }
    return result.removed;
  } catch (error) {
    throw new FoodDataError("removeRating", error);
  }
}

/** 菜品评分状态在一次 HTTP 读取中返回当前用户评分和公开汇总。 */
export async function getDishRatingState(dishId: string): Promise<ApiDishRatingState> {
  if (!dishId) return { dishId: "", averageScore: null, ratingCount: 0, currentUserRating: null };
  try {
    return await apiGetAuthenticated<ApiDishRatingState>(`/dishes/${encodeURIComponent(dishId)}/rating`);
  } catch (error) {
    throw new FoodDataError("getDishRatingState", error);
  }
}

/** 菜品评分汇总只基于 PostgreSQL ratings，不从 comments 或 legacy review 推导。 */
export async function getDishRatingSummary(dishId: string): Promise<DishRatingSummary> {
  if (!dishId) return { dishId: "", ratingAverage: null, ratingCount: 0 };
  try {
    const response = await apiGet<ApiDishRatingState>(`/dishes/${encodeURIComponent(dishId)}/rating`);
    return { dishId: response.dishId, ratingAverage: response.averageScore, ratingCount: response.ratingCount };
  } catch (error) {
    throw new FoodDataError("getDishRatingSummary", error);
  }
}

/** 窗口评分汇总直接基于同一 stallId 的全部 ratings。 */
export async function getStallRatingSummary(stallId: string): Promise<StallRatingSummaryV2> {
  if (!stallId) {
    return { stallId: "", ratingAverage: null, ratingCount: 0, ratingBreakdown: [] };
  }
  try {
    const response = await apiGet<{
      stallId: string;
      averageScore: number | null;
      ratingCount: number;
      ratingBreakdown: StallRatingSummaryV2["ratingBreakdown"];
    }>(`/stalls/${encodeURIComponent(stallId)}/rating-summary`);
    return {
      stallId: response.stallId,
      ratingAverage: response.averageScore,
      ratingCount: response.ratingCount,
      ratingBreakdown: response.ratingBreakdown,
    };
  } catch (error) {
    throw new FoodDataError("getStallRatingSummary", error);
  }
}

/**
 * 一次返回窗口下各菜品的 V2 评分汇总，供窗口详情排序使用。
 * 服务端按 stallId 读取 ratings 后聚合，避免页面为每道菜发起一次评分查询。
 */
export async function getDishRatingSummariesByStall(stallId: string): Promise<DishRatingSummary[]> {
  if (!stallId) return [];
  try {
    const response = await apiGet<Array<{ dishId: string; averageScore: number | null; ratingCount: number }>>(
      `/stalls/${encodeURIComponent(stallId)}/dish-rating-summaries`,
    );
    return response.map((item) => ({
      dishId: item.dishId,
      ratingAverage: item.averageScore,
      ratingCount: item.ratingCount,
    }));
  } catch (error) {
    throw new FoodDataError("getDishRatingSummariesByStall", error);
  }
}

/**
 * 评论至少包含文字或一张已上传图片；后端从 Bearer session 获取作者并固化当前评分快照。
 * 不提供旧后端 fallback，评论图片由 Go 私有媒体流程处理。
 */
export async function createComment(
  dishId: string,
  content: string,
  mediaIds: string[] = [],
  meal?: { mealRecordId?: string; mealMediaIds?: string[]; requestKey?: string },
): Promise<DishComment> {
  if (!dishId || (!content.trim() && !mediaIds.length && !meal?.mealMediaIds?.length)) {
    throw new Error("评论至少需要文字或一张图片");
  }
  try {
    const comment = await apiPostAuthenticated<DishComment>(
      `/dishes/${encodeURIComponent(dishId)}/comments`,
      { content, mediaIds, ...meal },
    );
    // 评论数属于口碑辅助信息；提交后让短期口碑快照下次重新读取。
    markStallReputationChanged();
    markPersonalEvaluationsChanged();
    return resolveCommentMediaUrls(comment);
  } catch (error) {
    throw new FoodDataError("createComment", error);
  }
}

/** 仅返回审核通过的菜品评论。 */
export async function getCommentsByDish(dishId: string): Promise<DishComment[]> {
  if (!dishId) return [];
  try {
    const response = await apiGetOptionalAuthenticated<{ items: DishComment[] }>(`/dishes/${encodeURIComponent(dishId)}/comments`, { limit: 50 });
    return Array.isArray(response.items) ? response.items.map(resolveCommentMediaUrls) : [];
  } catch (error) {
    throw new FoodDataError("getCommentsByDish", error);
  }
}

/** 仅返回审核通过的窗口评论；每条评论已由服务端保存可信 stallId。 */
export async function getCommentsByStall(stallId: string): Promise<DishComment[]> {
  if (!stallId) return [];
  try {
    const response = await apiGetOptionalAuthenticated<{ items: DishComment[] }>(`/stalls/${encodeURIComponent(stallId)}/comments`, { limit: 50 });
    return Array.isArray(response.items) ? response.items.map(resolveCommentMediaUrls) : [];
  } catch (error) {
    throw new FoodDataError("getCommentsByStall", error);
  }
}

/** 返回当前用户自己的未删除评论，包含 pending / rejected 状态以支持后续“我的评论”。 */
export async function getMyComments(): Promise<DishComment[]> {
  try {
    const response = await apiGetAuthenticated<{ items: DishComment[] }>("/me/comments", { limit: 100 });
    return Array.isArray(response.items) ? response.items.map(resolveCommentMediaUrls) : [];
  } catch (error) {
    throw new FoodDataError("getMyComments", error);
  }
}

/** 仅将当前用户自己的评论标记为 deleted；不触碰对应 Rating。 */
export async function deleteMyComment(commentId: string): Promise<boolean> {
  if (!commentId) return false;
  try {
    const result = await apiDeleteAuthenticated<{ deleted: boolean }>(`/comments/${encodeURIComponent(commentId)}`);
    if (result.deleted) {
      markStallReputationChanged();
      markPersonalEvaluationsChanged();
    }
    return result.deleted;
  } catch (error) {
    throw new FoodDataError("deleteMyComment", error);
  }
}

/** 读取当前用户可编辑的资料；资料不存在时返回安全的本地默认值。 */
export async function getMyUserProfile(): Promise<UserProfile> {
  try {
    return resolveProfileMediaUrl(await apiGetAuthenticated<UserProfile>("/me/profile"));
  } catch (error) {
    throw new FoodDataError("getMyUserProfile", error);
  }
}

/** 更新昵称；身份关系仅由 Go Bearer session 确认。 */
export async function updateMyUserProfile(
  displayName: string,
  _avatarFileId: string,
): Promise<UserProfile> {
  try {
    const profile = await apiPutAuthenticated<UserProfile>("/me/profile", { displayName });
    markUserProfileChanged();
    return resolveProfileMediaUrl(profile);
  } catch (error) {
    throw new FoodDataError("updateMyUserProfile", error);
  }
}

export async function uploadUserMedia(filePath: string, purpose: "COMMENT" | "AVATAR"): Promise<{ id: string }> {
  return apiUploadAuthenticated<{ id: string }>("/media/uploads", filePath, { purpose });
}

/** 最新公开评价流；只消费服务端已审核内容，并使用游标增量分页。 */
export async function getPublicCommentFeed(options: {
  canteenIds?: string;
  canteenId?: string;
  cursor?: string;
  limit?: number;
} = {}): Promise<PublicCommentFeedPage> {
  try {
    const page = await apiGetOptionalAuthenticated<PublicCommentFeedPage>("/comments/feed", options);
    const items = Array.isArray(page.items) ? page.items.map(resolvePublicCommentFeedItem) : [];
    return {
      items,
      nextCursor: page.nextCursor,
      hasMore: Boolean(page.hasMore && page.nextCursor),
    };
  } catch (error) {
    throw new FoodDataError("getPublicCommentFeed", error);
  }
}

/** 用户投稿先写入私有审核队列；客户端不能直接创建正式窗口或菜品。 */
export async function createCatalogSubmission(
  input: CreateCatalogSubmissionInput,
): Promise<CatalogSubmissionReceipt> {
  return apiPostAuthenticated<CatalogSubmissionReceipt>("/catalog-submissions", input);
}

/** 只读取当前登录用户自己的投稿，不暴露其他用户或后台审核数据。 */
export async function getMyCatalogSubmissions(limit = 20): Promise<MyCatalogSubmission[]> {
  const result = await apiGetAuthenticated<{ items: MyCatalogSubmission[] }>(
    "/me/catalog-submissions",
    { limit },
  );
  return Array.isArray(result.items) ? result.items : [];
}

export async function setMyAvatar(mediaId: string): Promise<void> { await apiPutAuthenticated("/me/avatar", { mediaId }); markUserProfileChanged(); }

/** 每位用户对同一公开评论只能提交一次举报。 */
export async function reportComment(
  commentId: string,
  reason: CommentReportReason,
): Promise<{ created: boolean; alreadyReported: boolean }> {
  if (!commentId) throw new Error("缺少评论 ID");
  try {
    return await apiPostAuthenticated<{ created: boolean; alreadyReported: boolean }>(
      `/comments/${encodeURIComponent(commentId)}/reports`,
      { reason },
    );
  } catch (error) {
    throw new FoodDataError("reportComment", error);
  }
}

function resolveReply(reply: CommentReply): CommentReply {
  return { ...reply, authorAvatarFileId: reply.authorAvatarFileId ? resolveAvatarMediaUrl(reply.authorAvatarFileId) : '' };
}

/** Discussion reads bypass the long-lived catalog cache. Pending content stays private. */
export async function getCommentThread(commentId: string, cursor?: string, focusId?: string, ownCursor?: string, grouped = false): Promise<CommentThreadPage> {
  const result = await apiGetOptionalAuthenticated<CommentThreadPage>(`/comments/${encodeURIComponent(commentId)}/replies`, { limit: 20, cursor, focusId, ownCursor, grouped: grouped ? '1' : undefined });
  discussionRefreshToken += 1;
  return { ...result, comment: resolvePublicCommentFeedItem(result.comment), items: result.items.map(resolveReply),
    groups: result.groups?.map(resolveReplyGroup), ownReplies: result.ownReplies.map(resolveReply), focusedReply: result.focusedReply ? resolveReply(result.focusedReply) : undefined };
}

function resolveReplyGroup(group: CommentReplyGroup): CommentReplyGroup {
  return { ...group, root: group.root ? resolveReply(group.root) : null, items: group.items.map(resolveReply) };
}
export async function getCommentReplyGroup(commentId: string, groupId: string, cursor?: string): Promise<CommentReplyGroup> {
  return resolveReplyGroup(await apiGetOptionalAuthenticated<CommentReplyGroup>(`/comments/${encodeURIComponent(commentId)}/reply-groups/${encodeURIComponent(groupId)}`, { limit: 20, cursor }));
}

export async function createCommentReply(commentId: string, content: string, requestKey: string, replyToReplyId?: string): Promise<{ id: string; status: string }> {
  const result = await apiPostAuthenticated<{ id: string; status: string }>(`/comments/${encodeURIComponent(commentId)}/replies`, { content, requestKey, ...(replyToReplyId ? { replyToReplyId } : {}) });
  discussionRefreshToken += 1;
  return result;
}

export async function deleteMyReply(replyId: string): Promise<{ deleted: boolean }> {
  const result = await apiDeleteAuthenticated<{ deleted: boolean }>(`/replies/${encodeURIComponent(replyId)}`);
  discussionRefreshToken += 1;
  return result;
}

export async function reportReply(replyId: string, reason: CommentReportReason): Promise<{ alreadyReported: boolean }> {
  return apiPostAuthenticated(`/replies/${encodeURIComponent(replyId)}/reports`, { reason });
}

export async function getReplyNotifications(cursor?: string): Promise<{ items: ReplyNotification[]; nextCursor?: string }> {
  return apiGetAuthenticated('/me/reply-notifications', { limit: 20, cursor });
}

export async function getReplyUnreadCount(): Promise<number> {
  const result = await apiGetOptionalAuthenticated<{ count: number }>('/me/reply-notifications/unread');
  return result.count;
}

export async function markReplyNotificationRead(id?: string): Promise<void> {
  await apiPutAuthenticated(id ? `/me/reply-notifications/${encodeURIComponent(id)}/read` : '/me/reply-notifications/read-all', {});
}

/** 用户经验由 Go/PostgreSQL 的受信任账本计算；客户端只读结果。 */
export async function getCurrentUserExperience(): Promise<UserExperienceProfile> {
  try {
    return await apiGetAuthenticated<UserExperienceProfile>("/me/experience");
  } catch (error) {
    throw new FoodDataError("getCurrentUserExperience", error);
  }
}

async function getSearchResultGroups(keyword: string, canteenId?: string, floorId?: string): Promise<SearchResultGroups> {
  const normalizedKeyword = keyword.trim();
  if (!normalizedKeyword) {
    return { dishes: [], stalls: [], total: 0 };
  }
  const cacheKey = JSON.stringify([getEffectiveApiBaseUrl(), canteenId || "", floorId || "", normalizedKeyword.toLocaleLowerCase()]);
  const cachedRequest = searchRequestCache.get(cacheKey);
  if (cachedRequest) {
    return cachedRequest;
  }

  const readSearchCatalog: SearchRead = <T>(path: string, query: Record<string, string | undefined> = {}) => (
    readCachedStaticData<T>("searchCatalog", `search-scope:${path}:${JSON.stringify(query)}`, RATING_CATALOG_CACHE_TTL_MS, () => apiGet<T>(path, query))
  );
  const request = readStaticData("searchFood", () => searchFood(normalizedKeyword, canteenId, apiGet, readSearchCatalog, floorId)).then(
    (result) => {
      searchRequestCache.delete(cacheKey);
      return {
        ...result,
        dishes: result.dishes.map(resolveDishCardMedia),
      };
    },
    (error) => {
      searchRequestCache.delete(cacheKey);
      throw error;
    },
  );
  searchRequestCache.set(cacheKey, request);
  return request;
}

export async function searchStalls(keyword: string, canteenId?: string, floorId?: string): Promise<StallSearchResult[]> {
  return (await getSearchResultGroups(keyword, canteenId, floorId)).stalls;
}

export async function searchDishes(keyword: string, canteenId?: string, floorId?: string): Promise<DishSearchResult[]> {
  return (await getSearchResultGroups(keyword, canteenId, floorId)).dishes;
}

export async function getRandomDish(): Promise<Dish | undefined> {
  return readStaticData("getRandomDish", () => apiGet<Dish | undefined>("/recommendations/random").then((dish) => dish ? resolveDishDisplayMedia(dish) : undefined));
}

/** Multi-filter requests are resolved on the server before truncation/random selection. */
export async function searchWithFilters(keyword: string, value: MultiFilter, page?: SearchPageOptions): Promise<SearchResultGroups> {
 const result = await apiGet<SearchResultGroups & {filterVersion?:number}>('/search',{q:keyword,...filterQuery(value),
   ...(page?.type ? {type:page.type} : {}), ...(page?.offset !== undefined ? {offset:String(page.offset)} : {}), ...(page?.limit ? {limit:String(page.limit)} : {})});
 if(result.filterVersion!==2)throw new Error('筛选服务版本尚未更新');
 if(page && result.searchVersion!==1)throw new Error('搜索分页服务尚未更新');
 return {...result,dishes:result.dishes.map(resolveDishThumbnailMedia)};
}
export async function randomWithFilters(value: MultiFilter, excludeDishId?:string): Promise<DishFeedItem|undefined> {
 const dish = await apiGet<DishFeedItem|null>('/recommendations/random',{...filterQuery(value),browseCategory:randomCategoryQuery(value),budgetId:value.budgetId,excludeDishId});
 return dish ? resolveDishDisplayMedia(dish) : undefined;
}
