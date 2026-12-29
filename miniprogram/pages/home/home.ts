import { emptyFilter, MultiFilter, matchesWindowFilter, normalizeFilter } from '../../services/multi-filter';
import {
  Canteen,
  DishFeedItem,
  HomeFeed,
  PageStatus,
  StallFeedItem,
  StallPrimaryCategory,
} from "../../data/models";
import {
  getCanteens,
  getHomeFeed,
  peekHomeFeed,
  isHomeFeedFresh,
  homeRecommendationBatch,
  getStallReputationRefreshToken,
} from "../../services/food-data-service";

type HomeStallCategoryId = "all" | Exclude<StallPrimaryCategory, "other">;

const CAMPUS_SCOPE_ID = "campus-wust";
const SCOPE_ITEM_GAP = 110;
const SCOPE_DRUM_RADIUS = 150;
const SCOPE_DRUM_STEP_DEG = 35;
const SCOPE_SNAP_DURATION = 240;
const SCOPE_TAP_SNAP_DURATION = 150;
const SCOPE_RELEASE_DURATION = 220;
const SCOPE_POP_DURATION = 300;
// 标题滚轮只需接近 30fps；比每次 touchmove 都 setData 更稳定，也足够平滑。
const SCOPE_FRAME_INTERVAL = 32;
const SCOPE_WHEEL_VISIBLE_ITEM_COUNT = 5;
const SCOPE_DATA_LOAD_DELAY = 110;
const RECOMMENDATION_BATCH_SIZE = 5;
const RECOMMENDATION_BASELINE_RATING = 4.2;
const RECOMMENDATION_PRIOR_REVIEW_COUNT = 5;

let scopeTransitionTimer: ReturnType<typeof setTimeout> | undefined;
let scopeReleaseTimer: ReturnType<typeof setTimeout> | undefined;
let scopePopTimer: ReturnType<typeof setTimeout> | undefined;
let scopeDataLoadTimer: ReturnType<typeof setTimeout> | undefined;
let scopeWheelRenderTimer: ReturnType<typeof setTimeout> | undefined;
let scopeTouchStartY: number | undefined;
let scopeTouchStartPosition = 0;
let scopeTouchLastY = 0;
let scopeTouchLastTime = 0;
let scopeTouchVelocity = 0;
let scopeDidMove = false;
let scopeRpxPerPx = 2;
let scopeLivePosition = 0;
let scopeLastRenderAt = 0;
let lastLoadedScopeId = CAMPUS_SCOPE_ID;
let activeScopeSelectionToken = 0;
let activeStallRequestToken = 0;
let lastStallReputationRefreshToken = 0;

// 页面只保留已适配的快照用于换批；新鲜期、持久化及重新验证由数据 service 管理。
const homeFeedsByScopeId = new Map<string, HomeFeed>();

interface HomePillTab {
  id: HomeStallCategoryId;
  label: string;
}

interface HomeScope {
  id: string;
  name: string;
  canteenId?: string;
}

interface ScopeTouchPoint {
  clientY?: number;
  pageY?: number;
}

interface ScopeTouchEvent {
  touches?: ScopeTouchPoint[];
  changedTouches?: ScopeTouchPoint[];
}

interface ScopeWheelItem extends HomeScope {
  wheelId: string;
  style: string;
  isCurrent: boolean;
  labelSize: "regular" | "condensed";
}

type HomeDish = DishFeedItem;

const HOME_PILL_TABS: HomePillTab[] = [
  { id: "all", label: "全部" },
  { id: "rice", label: "饭" },
  { id: "noodles", label: "粉面" },
  { id: "snack", label: "小吃" },
  { id: "dessert", label: "甜点" },
  { id: "drink", label: "饮品" },
];

function getStallCategoryLabel(categoryId: HomeStallCategoryId): string {
  return HOME_PILL_TABS.find((item) => item.id === categoryId)?.label || "全部";
}

function getRecommendationDayKey(): string {
  const now = new Date();
  const year = now.getFullYear();
  const month = String(now.getMonth() + 1).padStart(2, "0");
  const day = String(now.getDate()).padStart(2, "0");
  return `${year}-${month}-${day}`;
}

/** 轻量、稳定的哈希：用于同分菜品的每日顺序，而非制造伪随机推荐。 */
function hashText(value: string): number {
  let hash = 2166136261;
  for (let index = 0; index < value.length; index += 1) {
    hash ^= value.charCodeAt(index);
    hash = Math.imul(hash, 16777619);
  }
  return hash >>> 0;
}

function getRecommendationScore(dish: HomeDish): number {
  const ratingCount = Math.max(0, Number(dish.ratingCount ?? dish.reviewCount) || 0);
  const rating = typeof dish.rating === "number" && dish.rating > 0
    ? Math.min(5, dish.rating)
    : null;

  // 有真实评价时使用贝叶斯平滑分，避免一两条 5 分评价压过大量 4.x 的菜品。
  const reputationScore = rating === null
    ? 0
    : ((rating * ratingCount) + (RECOMMENDATION_BASELINE_RATING * RECOMMENDATION_PRIOR_REVIEW_COUNT))
      / (ratingCount + RECOMMENDATION_PRIOR_REVIEW_COUNT);
  const reviewConfidence = Math.min(0.32, Math.log1p(ratingCount) * 0.06);
  return reputationScore + reviewConfidence;
}

function getRecommendationBatch(dishes: HomeDish[], scopeId: string, round: number): HomeDish[] {
  const dayKey = getRecommendationDayKey();
  const ranked = dishes
    .filter((dish) => Boolean(dish && dish.id && dish.name && Number.isFinite(dish.price)))
    .map((dish) => ({
      dish,
      // 只用于相近菜品的细微排序，保证一天内稳定，切换范围或次日才会自然变化。
      score: getRecommendationScore(dish) + (hashText(`${dayKey}:${scopeId}:${dish.id}`) % 1000) / 10000,
    }))
    .sort((left, right) => right.score - left.score || left.dish.id.localeCompare(right.dish.id))
    .map((item) => item.dish);

  if (ranked.length <= RECOMMENDATION_BATCH_SIZE) {
    return ranked.map(resolveRecommendationMedia);
  }

  const startIndex = (Math.max(0, round) * RECOMMENDATION_BATCH_SIZE) % ranked.length;
  const candidates = ranked.slice(startIndex).concat(ranked.slice(0, startIndex));
  const selected: HomeDish[] = [];
  const selectedIds = new Set<string>();
  const selectedStallIds = new Set<string>();
  const selectedCategories = new Set<string>();

  const add = (dish: HomeDish) => {
    if (selectedIds.has(dish.id) || selected.length >= RECOMMENDATION_BATCH_SIZE) {
      return;
    }
    selected.push(dish);
    selectedIds.add(dish.id);
    if (dish.stallId) selectedStallIds.add(dish.stallId);
    if (dish.category) selectedCategories.add(dish.category);
  };

  // 第一轮优先不同窗口与菜品类型；后两轮在候选不足时逐步放宽限制。
  candidates.forEach((dish) => {
    if (!selectedStallIds.has(dish.stallId) && !selectedCategories.has(dish.category)) add(dish);
  });
  candidates.forEach((dish) => {
    if (!selectedStallIds.has(dish.stallId)) add(dish);
  });
  candidates.forEach(add);

  return selected.map(resolveRecommendationMedia);
}

interface HomeLoadOptions {
  forceRefresh?: boolean;
  preserveCategory?: boolean;
}

/** 首页推荐卡比普通列表更大，使用 medium；列表缓存仍保持 thumbnail。 */
function resolveRecommendationMedia(dish: HomeDish): HomeDish {
  return dish.cover?.mediumUrl ? { ...dish, image: dish.cover.mediumUrl } : dish;
}


function getScopeName(canteen: Canteen): string {
  return (canteen.shortName || canteen.name).replace(/食堂$/, "");
}

function buildHomeScopes(canteens: Canteen[]): HomeScope[] {
  return [
    { id: CAMPUS_SCOPE_ID, name: "武科" },
    ...canteens.map((canteen) => ({
      id: canteen.id,
      // 标题滚轮统一显示短名称，例如“北苑”而不是“北苑食堂”。
      name: getScopeName(canteen),
      canteenId: canteen.id,
    })),
  ];
}

function getTouchY(event: ScopeTouchEvent): number | undefined {
  const touch = event.touches?.[0] || event.changedTouches?.[0];
  return touch?.clientY ?? touch?.pageY;
}

function normalizeScopePosition(position: number, scopeCount: number): number {
  if (!scopeCount) {
    return 0;
  }
  return ((position % scopeCount) + scopeCount) % scopeCount;
}

function getScopeLabelSize(name: string): ScopeWheelItem["labelSize"] {
  const characterCount = Array.from(name.trim()).length;
  return characterCount <= 3 ? "regular" : "condensed";
}

function buildScopeWheelItems(scopes: HomeScope[], position: number): ScopeWheelItem[] {
  const scopeCount = scopes.length;
  if (!scopeCount) {
    return [];
  }

  const selectedPosition = Math.round(position);
  const firstPosition = selectedPosition - Math.floor(SCOPE_WHEEL_VISIBLE_ITEM_COUNT / 2);

  return Array.from({ length: SCOPE_WHEEL_VISIBLE_ITEM_COUNT }, (_, offset) => {
    const wheelPosition = firstPosition + offset;
    const scopeIndex = normalizeScopePosition(wheelPosition, scopeCount);
    const scope = scopes[scopeIndex];
    const delta = wheelPosition - position;
    const distance = Math.abs(delta);
    const angleDeg = delta * SCOPE_DRUM_STEP_DEG;
    const angle = (angleDeg * Math.PI) / 180;
    const opacity = Math.max(0, 1 - distance * 0.92);
    const y = Math.sin(angle) * SCOPE_DRUM_RADIUS;
    const z = (Math.cos(angle) - 1) * SCOPE_DRUM_RADIUS;
    const zIndex = 40 - Math.round(distance * 4);

    return {
      ...scope,
      wheelId: `${wheelPosition}:${scope.id}`,
      isCurrent: wheelPosition === selectedPosition && distance < 0.5,
      labelSize: getScopeLabelSize(scope.name),
      // 保留滚筒的远近感；不在逐帧变化时使用 filter: blur，避免低端真机掉帧。
      style: `transform: translate3d(0, ${y.toFixed(2)}rpx, ${z.toFixed(2)}rpx) rotateX(${-angleDeg.toFixed(2)}deg); opacity: ${opacity.toFixed(3)}; z-index: ${zIndex};`,
    };
  });
}

function getScopeSelectedCanteen(scope: HomeScope, canteens: Canteen[]): Canteen | null {
  return scope.canteenId
    ? canteens.find((canteen) => canteen.id === scope.canteenId) || null
    : null;
}

function recommendationBatch(feed: HomeFeed, scope: string, round: number): HomeDish[] {
  return feed.recommendationMode === 'LEGACY'
    ? getRecommendationBatch(feed.recommendations, scope, round)
    : homeRecommendationBatch(feed.recommendations, round).map(resolveRecommendationMedia);
}

/** 首页主业务逻辑由 Main Tab Shell 中的 home-tab 组件复用。 */
export const homeTabBehavior = Behavior({
  data: {
    multiFilter: emptyFilter(),
    filterSummary: '不限',
    status: "loading" as PageStatus,
    errorMessage: "",
    canteens: [] as Canteen[],
    scopeOptions: [] as HomeScope[],
    scopeWheelItems: [] as ScopeWheelItem[],
    scopePosition: 0,
    selectedScopeId: CAMPUS_SCOPE_ID,
    floorCanteenId: "",
    selectedFloorId: "",
    selectedFloorName: "",
    allStalls: [] as StallFeedItem[],
    isScopeTitleTransitioning: false,
    isScopePressed: false,
    isScopeReleasing: false,
    isScopeSettledPop: false,
    isScopeLoading: false,
    canteen: null as Canteen | null,
    pillTabs: HOME_PILL_TABS,
    selectedCategoryId: "all" as HomeStallCategoryId,
    selectedCategoryLabel: "全部",
    recommendationDishes: [] as HomeDish[],
    recommendationRound: 0,
    canRefreshRecommendations: false,
    homeIsStale: false,
    stallStatus: "loading" as PageStatus,
    stallErrorMessage: "",
    stalls: [] as StallFeedItem[],
    isPullRefreshing: false,
  },

  lifetimes: {
    attached() {
      this.loadHome();
    },
    detached() {
      this.disposeHomeTab();
    },
  },

  methods: {
  onTabActivated() {
    const refreshToken = getStallReputationRefreshToken();
    const ratingsChanged = !!refreshToken && refreshToken !== lastStallReputationRefreshToken;
    lastStallReputationRefreshToken = refreshToken;
    const scope = this.data.scopeOptions.find(s => s.id === this.data.selectedScopeId);
    if (this.data.status === 'normal' && !this.data.isScopeLoading && scope && (ratingsChanged || !isHomeFeedFresh(scope.canteenId))) {
      this.refreshHomeSnapshot(ratingsChanged);
    }
  },

  async refreshHomeSnapshot(force = false) {
    const scope = this.data.scopeOptions.find(s => s.id === this.data.selectedScopeId);
    if (!scope || this.data.isScopeLoading) return;
    const token = activeScopeSelectionToken;
    try {
      const result = await getHomeFeed(scope.canteenId, force);
      if (token !== activeScopeSelectionToken || this.data.selectedScopeId !== scope.id) return;
      const old = homeFeedsByScopeId.get(scope.id);
      homeFeedsByScopeId.set(scope.id, result.feed);
      const allStalls = result.feed.stalls;
      const stalls = allStalls.filter(s => matchesWindowFilter(s, this.data.multiFilter));
      this.setData({
        allStalls, stalls, stallStatus: stalls.length ? 'normal' : 'empty', stallErrorMessage: '', homeIsStale: result.stale,
        ...(!old || old.version !== result.feed.version ? { recommendationDishes: recommendationBatch(result.feed, scope.id, 0), recommendationRound: 0, canRefreshRecommendations: result.feed.recommendations.length > RECOMMENDATION_BATCH_SIZE } : {}),
      });
    } catch (_) {
      if (token === activeScopeSelectionToken && this.data.selectedScopeId === scope.id) this.setData({ homeIsStale: true });
    }
  },

  async loadHome(
    scopeId = CAMPUS_SCOPE_ID,
    requestedScopePosition?: number,
    options: HomeLoadOptions = {},
  ) {
    const preserveVisibleContent = this.data.status === "normal";
    const selectionToken = ++activeScopeSelectionToken;
    const stallRequestToken = ++activeStallRequestToken;
    const requestedCategoryId = options.preserveCategory
      ? this.data.selectedCategoryId
      : "all";

    this.setData({
      ...(preserveVisibleContent ? { isScopeLoading: true } : { status: "loading" }),
      errorMessage: "",
      stallStatus: "loading",
      stallErrorMessage: "",
      stalls: [],
    });

    try {
      // 首次加载由 Go 服务提供食堂列表；切换食堂时复用已加载列表，
      // 避免重复请求 selector 数据。
      const canteenRecords = !options.forceRefresh && this.data.canteens.length
        ? this.data.canteens
        : await getCanteens();

      if (canteenRecords.length === 0) {
        this.setData({
          status: "empty",
          canteen: null,
          canteens: [],
          scopeOptions: [],
          scopeWheelItems: [],
          scopePosition: 0,
          selectedScopeId: CAMPUS_SCOPE_ID,
          floorCanteenId: "",
          selectedFloorId: "",
          selectedFloorName: "",
          allStalls: [],
          isScopeTitleTransitioning: false,
          isScopePressed: false,
          isScopeReleasing: false,
          isScopeLoading: false,
          pillTabs: HOME_PILL_TABS,
          selectedCategoryId: "all",
          selectedCategoryLabel: "全部",
          recommendationDishes: [],
          recommendationRound: 0,
          stallStatus: "empty",
          stallErrorMessage: "",
          stalls: [],
        });
        return;
      }

      const scopeOptions = buildHomeScopes(canteenRecords);
      const selectedScope = scopeOptions.find((item) => item.id === scopeId);

      if (!selectedScope) {
        const errorMessage = "当前食堂不存在，请重新选择。";
        if (preserveVisibleContent) {
          const currentScopeIndex = Math.max(
            scopeOptions.findIndex((scope) => scope.id === this.data.selectedScopeId),
            0,
          );
          this.setData({
            isScopeLoading: false,
            scopePosition: currentScopeIndex,
            scopeWheelItems: buildScopeWheelItems(scopeOptions, currentScopeIndex),
            isScopeTitleTransitioning: false,
            errorMessage,
          });
          wx.showToast({ title: "食堂切换失败，请重试", icon: "none" });
          return;
        }

        this.setData({
          status: "error",
          isScopeLoading: false,
          errorMessage,
        });
        return;
      }

      // Cached public content renders immediately; background revalidation bypasses
      // the old long-lived catalog caches. Both sections share one atomic snapshot.
      const cached = options.forceRefresh ? undefined : peekHomeFeed(selectedScope.canteenId);
      const result = cached ? { feed: cached, stale: false } : await getHomeFeed(selectedScope.canteenId, options.forceRefresh);
      const feed = result.feed;

      // 用户可能已在请求完成前继续切到下一个食堂；旧请求不得覆盖新选择。
      if (this.data.selectedScopeId !== scopeId || selectionToken !== activeScopeSelectionToken) {
        return;
      }

      const selectedCategoryId: HomeStallCategoryId = requestedCategoryId;
      const selectedScopeIndex = Math.max(
        scopeOptions.findIndex((scope) => scope.id === selectedScope.id),
        0,
      );
      const scopePosition = requestedScopePosition ?? selectedScopeIndex;

      await new Promise<void>((resolve) => {
        this.setData({
          status: "normal",
          canteen: getScopeSelectedCanteen(selectedScope, canteenRecords),
          canteens: canteenRecords,
          scopeOptions,
          scopeWheelItems: buildScopeWheelItems(scopeOptions, scopePosition),
          scopePosition,
          selectedScopeId: selectedScope.id,
          floorCanteenId: selectedScope.canteenId || "",
          isScopeTitleTransitioning: false,
          isScopePressed: false,
          isScopeReleasing: false,
          isScopeLoading: false,
          pillTabs: HOME_PILL_TABS,
          selectedCategoryId,
          selectedCategoryLabel: getStallCategoryLabel(selectedCategoryId),
          recommendationDishes: recommendationBatch(feed, selectedScope.id, 0),
          recommendationRound: 0,
          canRefreshRecommendations: feed.recommendations.length > RECOMMENDATION_BATCH_SIZE,
          homeIsStale: result.stale,
          stallStatus: "loading",
          stallErrorMessage: "",
          stalls: [],
        }, resolve);
      });
      homeFeedsByScopeId.set(selectedScope.id, feed);
      lastLoadedScopeId = selectedScope.id;

      if (
        this.data.selectedScopeId !== scopeId
        || selectionToken !== activeScopeSelectionToken
        || stallRequestToken !== activeStallRequestToken
        || this.data.selectedCategoryId !== selectedCategoryId
      ) {
        return;
      }

      const allStalls = feed.stalls;
      const stalls = allStalls.filter((stall) => matchesWindowFilter(stall, this.data.multiFilter));
      this.setData({
        allStalls,
        stallStatus: stalls.length ? "normal" : "empty",
        stallErrorMessage: "",
        stalls,
      });
      if (cached && !isHomeFeedFresh(selectedScope.canteenId)) void this.refreshHomeSnapshot();
    } catch (error) {
      console.error("加载首页失败", error);
      const errorMessage = "加载食堂信息失败，请检查网络后重试。";

      // 已经切换到其他食堂时，旧请求的失败也不能回退当前标题或内容。
      if (this.data.selectedScopeId !== scopeId || selectionToken !== activeScopeSelectionToken) {
        return;
      }

      // 食堂切换失败时保留上一次可见内容，并把滚轮回退到对应范围，
      // 防止后端异常把已可用的首页替换成错误页。
      if (preserveVisibleContent) {
        const fallbackScopeIndex = Math.max(
          this.data.scopeOptions.findIndex((scope) => scope.id === lastLoadedScopeId),
          0,
        );
        this.setData({
          isScopeLoading: false,
          scopePosition: fallbackScopeIndex,
          scopeWheelItems: buildScopeWheelItems(this.data.scopeOptions, fallbackScopeIndex),
          selectedScopeId: lastLoadedScopeId,
          floorCanteenId: this.data.scopeOptions.find((scope) => scope.id === lastLoadedScopeId)?.canteenId || "",
          selectedFloorId: "",
          selectedFloorName: "",
          allStalls: [],
          stalls: [],
          stallStatus: "error",
          stallErrorMessage: "窗口加载失败，请重试",
          isScopeTitleTransitioning: false,
          isScopePressed: false,
          isScopeReleasing: false,
          isScopeSettledPop: false,
          errorMessage,
        });
        wx.showToast({ title: "加载失败，已保留当前内容", icon: "none" });
        return;
      }

      this.setData({
        status: "error",
        isScopeLoading: false,
        errorMessage,
      });
    }
  },

  onRetry() {
    this.loadHome(this.data.selectedScopeId, this.data.scopePosition);
  },

  async refreshForPullDown() {
    await this.loadHome(this.data.selectedScopeId, this.data.scopePosition, {
      forceRefresh: true,
      preserveCategory: true,
    });
  },

  async onPullDownRefresh() {
    if (this.data.isPullRefreshing) return;
    this.setData({ isPullRefreshing: true });
    try {
      await this.refreshForPullDown();
    } finally {
      this.setData({ isPullRefreshing: false });
    }
  },

  async loadStallsForCategory(categoryId: HomeStallCategoryId, scopeId = this.data.selectedScopeId) {
    const scope = this.data.scopeOptions.find((item) => item.id === scopeId);
    if (!scope) {
      this.setData({
        stallStatus: "error",
        stallErrorMessage: "当前食堂不存在，请重新选择。",
        stalls: [],
      });
      return;
    }

    const requestToken = ++activeStallRequestToken;
    this.setData({
      selectedCategoryId: categoryId,
      selectedCategoryLabel: getStallCategoryLabel(categoryId),
      stallStatus: "loading",
      stallErrorMessage: "",
      stalls: [],
    });

    try {
      const result = await getHomeFeed(scope.canteenId, true);
      const allStalls = result.feed.stalls.filter(s => categoryId === 'all' || s.primaryCategory === categoryId);
      if (requestToken !== activeStallRequestToken || this.data.selectedScopeId !== scopeId) {
        return;
      }
      const stalls = allStalls.filter((stall) => matchesWindowFilter(stall, this.data.multiFilter));
      this.setData({
        allStalls,
        stallStatus: stalls.length ? "normal" : "empty",
        stalls,
        homeIsStale: result.stale,
      });
    } catch (error) {
      console.error("加载首页窗口失败", error);
      if (requestToken !== activeStallRequestToken || this.data.selectedScopeId !== scopeId) {
        return;
      }
      this.setData({
        stallStatus: "error",
        stallErrorMessage: "窗口信息加载失败，请检查网络后重试。",
        stalls: [],
      });
    }
  },

  onApplyMultiFilter(event:{detail:{value:MultiFilter;summary:string}}) {
    const multiFilter=normalizeFilter(event.detail.value, 'home', this.data.floorCanteenId);
    const stalls=this.data.allStalls.filter(stall=>matchesWindowFilter(stall,multiFilter));
    this.setData({multiFilter,filterSummary:event.detail.summary,stalls,...(['normal','empty'].includes(this.data.stallStatus)?{stallStatus:stalls.length?'normal':'empty'}:{})});
  },
  onRetryStalls() {
    this.loadStallsForCategory(this.data.selectedCategoryId, this.data.selectedScopeId);
  },

  onChangeFloor(event: { detail: { id: string; name: string; canteenId: string } }) {
    if (event.detail.canteenId !== this.data.floorCanteenId) return;
    const stalls = this.data.allStalls.filter((stall) => !event.detail.id || stall.floorId === event.detail.id);
    this.setData({
      selectedFloorId: event.detail.id,
      selectedFloorName: event.detail.name,
      stalls,
      ...(["normal", "empty"].includes(this.data.stallStatus) ? { stallStatus: stalls.length ? "normal" : "empty" } : {}),
    });
  },

  onResetFloor() { this.onChangeFloor({ detail: { id: "", name: "", canteenId: this.data.floorCanteenId } }); },

  disposeHomeTab() {
    activeScopeSelectionToken += 1;
    activeStallRequestToken += 1;
    homeFeedsByScopeId.clear();
    if (scopeTransitionTimer) {
      clearTimeout(scopeTransitionTimer);
    }
    if (scopeReleaseTimer) {
      clearTimeout(scopeReleaseTimer);
    }
    if (scopePopTimer) {
      clearTimeout(scopePopTimer);
    }
    if (scopeDataLoadTimer) {
      clearTimeout(scopeDataLoadTimer);
    }
    if (scopeWheelRenderTimer) {
      clearTimeout(scopeWheelRenderTimer);
    }
  },

  onScopeTouchStart(event: ScopeTouchEvent) {
    if (this.data.isScopeTitleTransitioning) {
      return;
    }

    const touchY = getTouchY(event);
    if (touchY === undefined) {
      return;
    }

    const windowWidth = wx.getSystemInfoSync().windowWidth || 375;
    scopeRpxPerPx = 750 / windowWidth;
    scopeTouchStartY = touchY;
    scopeTouchStartPosition = this.data.scopePosition;
    scopeTouchLastY = touchY;
    scopeTouchLastTime = Date.now();
    scopeTouchVelocity = 0;
    scopeDidMove = false;
    scopeLivePosition = this.data.scopePosition;
    if (scopeReleaseTimer) {
      clearTimeout(scopeReleaseTimer);
    }
    if (scopeTransitionTimer) {
      clearTimeout(scopeTransitionTimer);
    }
    if (scopePopTimer) {
      clearTimeout(scopePopTimer);
    }
    if (scopeWheelRenderTimer) {
      clearTimeout(scopeWheelRenderTimer);
      scopeWheelRenderTimer = undefined;
    }
    this.setData({
      isScopePressed: true,
      isScopeReleasing: false,
      isScopeSettledPop: false,
    });
  },

  onScopeTouchMove(event: ScopeTouchEvent) {
    if (scopeTouchStartY === undefined || this.data.isScopeTitleTransitioning) {
      return;
    }

    const touchY = getTouchY(event);
    if (touchY === undefined) {
      return;
    }

    const now = Date.now();
    const deltaY = touchY - scopeTouchStartY;
    const movedDistance = Math.abs(deltaY * scopeRpxPerPx);
    const position = scopeTouchStartPosition - (deltaY * scopeRpxPerPx) / SCOPE_ITEM_GAP;
    const elapsed = Math.max(1, now - scopeTouchLastTime);
    scopeTouchVelocity = ((touchY - scopeTouchLastY) * scopeRpxPerPx) / elapsed;
    scopeTouchLastY = touchY;
    scopeTouchLastTime = now;
    if (!scopeDidMove && movedDistance > 8) {
      scopeDidMove = true;
      // 用户确实开始切换范围后，才废弃旧请求；单纯点击不会取消正在准备的数据。
      activeScopeSelectionToken += 1;
      if (scopeDataLoadTimer) {
        clearTimeout(scopeDataLoadTimer);
        scopeDataLoadTimer = undefined;
      }
    }

    this.renderScopeWheel(position);
  },

  onScopeTouchEnd() {
    if (scopeTouchStartY === undefined) {
      return;
    }

    scopeTouchStartY = undefined;
    const scopeCount = this.data.scopeOptions.length;
    if (!scopeCount) {
      return;
    }

    this.renderScopeWheel(scopeLivePosition, true);
    const projectedPosition = scopeLivePosition - (scopeTouchVelocity * 95) / SCOPE_ITEM_GAP;
    const targetPosition = Math.round(projectedPosition);
    const targetScope = this.data.scopeOptions[
      normalizeScopePosition(targetPosition, scopeCount)
    ];

    if (scopeTransitionTimer) {
      clearTimeout(scopeTransitionTimer);
    }

    this.setData({
      isScopeTitleTransitioning: true,
      isScopePressed: false,
      isScopeReleasing: true,
      isScopeSettledPop: false,
    });

    scopeReleaseTimer = setTimeout(() => {
      this.setData({ isScopeReleasing: false });
    }, SCOPE_RELEASE_DURATION);

    this.animateScopeTo(
      targetScope,
      targetPosition,
      scopeDidMove ? SCOPE_SNAP_DURATION : SCOPE_TAP_SNAP_DURATION,
    );
  },

  onScopeTouchCancel() {
    this.onScopeTouchEnd();
  },

  /**
   * 手指移动事件的触发频率通常高于小程序视图层可稳定提交的频率。
   * 此处保留最新位置，并把标题滚轮的 setData 节流到约 30fps。
   */
  renderScopeWheel(position: number, force = false) {
    scopeLivePosition = position;

    const commit = () => {
      scopeWheelRenderTimer = undefined;
      scopeLastRenderAt = Date.now();
      this.setData({
        scopePosition: scopeLivePosition,
        scopeWheelItems: buildScopeWheelItems(this.data.scopeOptions, scopeLivePosition),
      });
    };

    if (force) {
      if (scopeWheelRenderTimer) {
        clearTimeout(scopeWheelRenderTimer);
        scopeWheelRenderTimer = undefined;
      }
      commit();
      return;
    }

    if (scopeWheelRenderTimer) {
      return;
    }

    const elapsed = Date.now() - scopeLastRenderAt;
    const delay = Math.max(0, SCOPE_FRAME_INTERVAL - elapsed);
    scopeWheelRenderTimer = setTimeout(commit, delay);
  },

  animateScopeTo(targetScope: HomeScope, targetPosition: number, duration: number) {
    const startPosition = scopeLivePosition;
    const positionDelta = targetPosition - startPosition;
    const startTime = Date.now();
    let reboundStarted = false;

    const startSettledPop = () => {
      if (reboundStarted) {
        return;
      }

      reboundStarted = true;
      if (scopePopTimer) {
        clearTimeout(scopePopTimer);
      }
      this.setData({ isScopeSettledPop: true });
      scopePopTimer = setTimeout(() => {
        this.setData({ isScopeSettledPop: false });
      }, SCOPE_POP_DURATION);
    };

    const step = () => {
      const elapsed = Date.now() - startTime;
      const progress = Math.min(1, elapsed / duration);
      const easedProgress = 1 - Math.pow(1 - progress, 3);
      const scopePosition = startPosition + positionDelta * easedProgress;

      this.renderScopeWheel(scopePosition, true);

      if (progress >= 0.46) {
        startSettledPop();
      }

      if (progress < 1) {
        scopeTransitionTimer = setTimeout(step, SCOPE_FRAME_INTERVAL);
        return;
      }

      const shouldLoadScopeData = targetScope.id !== this.data.selectedScopeId;
      this.setData({
        scopePosition: targetPosition,
        scopeWheelItems: buildScopeWheelItems(this.data.scopeOptions, targetPosition),
        selectedScopeId: targetScope.id,
        ...(shouldLoadScopeData ? { multiFilter: normalizeFilter({ ...emptyFilter(), categoryIds: this.data.multiFilter.categoryIds }, 'home', targetScope.canteenId || ''), filterSummary: '不限', floorCanteenId: targetScope.canteenId || "", selectedFloorId: "", selectedFloorName: "", allStalls: [], stalls: [], stallStatus: "loading" } : {}),
        canteen: getScopeSelectedCanteen(targetScope, this.data.canteens),
        isScopeTitleTransitioning: false,
      });
      scopeLivePosition = targetPosition;
      startSettledPop();

      if (shouldLoadScopeData) {
        if (scopeDataLoadTimer) {
          clearTimeout(scopeDataLoadTimer);
        }
        // 先完整呈现标题归位，再开始网络与数据适配，避免北苑大菜单拖慢滚轮。
        scopeDataLoadTimer = setTimeout(() => {
          scopeDataLoadTimer = undefined;
          this.loadHome(targetScope.id, targetPosition);
        }, SCOPE_DATA_LOAD_DELAY);
      }
    };

    step();
  },

  onTapSearch() {
    const scope = this.data.scopeOptions.find((item) => item.id === this.data.selectedScopeId);
    const canteenId = scope?.canteenId;
    wx.navigateTo({
      url: canteenId
        ? `/pages/search/search?canteenId=${encodeURIComponent(canteenId)}${this.data.selectedFloorId ? `&floorId=${encodeURIComponent(this.data.selectedFloorId)}` : ""}`
        : "/pages/search/search",
    });
  },

  onTapRandom() {
    wx.navigateTo({
      url: "/pages/random/random",
    });
  },

  onTapProfile() {
    this.triggerEvent("requesttab", { index: 2 });
  },

  onChangePillTab(event: { detail: { id: string } }) {
    // 范围切换期间不发起窗口查询，避免旧食堂的结果覆盖新范围。
    if (this.data.isScopeLoading) {
      return;
    }

    const categoryId = event.detail.id as HomeStallCategoryId;

    if (!HOME_PILL_TABS.some((item) => item.id === categoryId)) {
      return;
    }

    this.loadStallsForCategory(categoryId);
  },

  onSelectRecommendation(event: { detail: { dishId: string } }) {
    const dishId = event.detail.dishId;

    if (!dishId) {
      return;
    }

    wx.navigateTo({
      url: `/pages/dish-detail/dish-detail?dishId=${encodeURIComponent(dishId)}`,
    });
  },

  async onRefreshRecommendation() {
    const scope = this.data.scopeOptions.find((item) => item.id === this.data.selectedScopeId);
    if (!scope || this.data.isScopeLoading) return;
    const before = homeFeedsByScopeId.get(scope.id);
    const version = before && before.version;
    if (!isHomeFeedFresh(scope.canteenId)) await this.refreshHomeSnapshot();
    if (this.data.selectedScopeId !== scope.id) return;
    const feed = homeFeedsByScopeId.get(scope.id);
    if (!feed || feed.recommendations.length <= RECOMMENDATION_BATCH_SIZE) {
      return;
    }
    const recommendationRound = version === feed.version ? this.data.recommendationRound + 1 : 0;
    this.setData({
      recommendationRound,
      recommendationDishes: recommendationBatch(feed, scope.id, recommendationRound),
    });
  },

  onTapStallCard(event: { detail: { id: string } }) {
    const stallId = event.detail.id;

    if (!stallId) {
      return;
    }

    wx.navigateTo({
      url: `/pages/stall-detail/stall-detail?stallId=${encodeURIComponent(stallId)}`,
    });
  },
  },
});
