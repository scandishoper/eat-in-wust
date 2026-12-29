import { PageStatus, ReputationFeedItem, ReputationPeriod } from "../../data/models";
import {
  DISH_REPUTATION_CATEGORY_OPTIONS,
  getDishReputationCategory,
} from "../../data/dish-classification";
import { getCanteens, getReputationBoard, getReputationRevision, REPUTATION_CACHE_TTL_MS, RECENT_REPUTATION_UNAVAILABLE } from "../../services/food-data-service";

import { emptyFilter, MultiFilter, normalizeFilter } from '../../services/multi-filter';

interface ReputationDish extends ReputationFeedItem {
  ratingAverage: number;
  weightedScore: number;
  rank: number;
  ratingLabel: string;
  categoryLabel: string;
  provisionalStart: boolean;
}

function toReputationDish(item: ReputationFeedItem, period: ReputationPeriod): ReputationDish {
  const ratingAverage = item.averageRating || 0;
  const categoryId = getDishReputationCategory(item);
  const categoryLabel = categoryId
    ? DISH_REPUTATION_CATEGORY_OPTIONS.find((option) => option.id === categoryId)?.label || "其他"
    : item.category || "其他";
  return {
    ...item,
    ratingAverage,
    weightedScore: item.rankScore,
    isRanked: period === "all" || item.ratingCount >= 3,
    rank: 0,
    provisionalStart: false,
    ratingLabel: ratingAverage.toFixed(1),
    categoryLabel,
  };
}

function filterReputationDishes(
  dishes: ReputationDish[],
  filter: MultiFilter,
): ReputationDish[] {
  let rank = 0;
  let hasProvisional = false;
  return dishes
    .filter((dish) => (
      (!filter.canteenIds.length || filter.canteenIds.includes(dish.canteenId))
      && (!filter.categoryIds.length || filter.categoryIds.includes(getDishReputationCategory(dish) || ''))
    ))
    .map((dish) => {
      const provisionalStart = !dish.isRanked && !hasProvisional;
      if (!dish.isRanked) hasProvisional = true;
      return { ...dish, rank: dish.isRanked ? ++rank : 0, provisionalStart };
    });
}

interface ReputationRuntime { generation: number; disposed: boolean; loadedAt: number; revision: number; }
const runtimes = new WeakMap<object, ReputationRuntime>();
function runtime(instance: object): ReputationRuntime {
  let state = runtimes.get(instance);
  if (!state) {
    state = { generation: 0, disposed: false, loadedAt: 0, revision: -1 };
    runtimes.set(instance, state);
  }
  return state;
}

/** 口碑榜逻辑由 Main Tab Shell 中的 reputation-tab 组件复用。 */
export const reputationTabBehavior = Behavior({
  data: {
    status: "loading" as PageStatus,
    errorMessage: "",
    selectedPeriod: "recent" as ReputationPeriod,
    multiFilter: emptyFilter(),
    filterSummary: '不限',
    allRankedDishes: [] as ReputationDish[],
    visibleDishes: [] as ReputationDish[],
    isPullRefreshing: false,
  },

  lifetimes: {
    attached() {
      runtime(this).disposed = false;
      this.loadReputation();
    },
    detached() {
      runtime(this).disposed = true;
      runtime(this).generation += 1;
    },
  },

  methods: {
  onRankingRules() {
    const recent = this.data.selectedPeriod === "recent";
    wx.showModal({title: '榜单怎么算', content: recent
      ? '统计过去30天新增或实际改分的评分，每人每道菜只计一次，重复提交相同分数不刷新时间。满3人评分参与排名，不足3人仅展示。星级为近期平均分，排序以3.5分、5人权重平滑小样本，同分参考人数。旧评分没有改分历史，保守按首次评分时间计入。评论、点赞和私人饭迹不影响近期排名。'
      : '展示每道菜的累计平均分与评分人数。排名使用平滑后的综合分，减少少量满分对榜单的影响；同分时参考评分人数和评论数。点赞、回复和私人饭迹不影响排名。', showCancel: false, confirmText: '知道了', confirmColor: '#176345'});
  },
  onTabActivated() {
    const state = runtime(this);
    if (state.disposed) return;
    if (state.revision !== getReputationRevision()
      || (this.data.status !== "loading" && (!state.loadedAt || Date.now() - state.loadedAt >= REPUTATION_CACHE_TTL_MS))) {
      this.loadReputation();
    }
  },

  async loadReputation(refresh = false) {
    const state = runtime(this);
    if (state.disposed) return;
    const generation = ++state.generation;
    const period = this.data.selectedPeriod as ReputationPeriod;
    this.setData({ status: "loading", errorMessage: "", allRankedDishes: [], visibleDishes: [] });
    try {
      const boardTask = getReputationBoard(period, refresh);
      const revision = getReputationRevision();
      state.revision = revision;
      const [canteens, board] = await Promise.all([
        getCanteens(),
        boardTask,
      ]);
      if (state.disposed || generation !== state.generation) return;
      // A rating changed while this board was loading. Never display that
      // pre-mutation response or let it overwrite the refreshed board.
      if (revision !== getReputationRevision()) { await this.loadReputation(); return; }
      const allRankedDishes = board.items.map((item) => toReputationDish(item, period));
      // Keep selected categories even when a different period has no matches.
      const multiFilter = normalizeFilter(this.data.multiFilter, 'reputation');
      multiFilter.canteenIds = multiFilter.canteenIds.filter(id => canteens.some(c => c.id === id));
      const visibleDishes = filterReputationDishes(allRankedDishes, multiFilter);
      state.loadedAt = board.fetchedAt;
      this.setData({
        status: allRankedDishes.length ? "normal" : "empty",
        multiFilter,
        allRankedDishes,
        visibleDishes,
      });
    } catch (error) {
      if (state.disposed || generation !== state.generation) return;
      const unavailable = error instanceof Error && error.message === RECENT_REPUTATION_UNAVAILABLE;
      // Expected during a rolling deployment; the UI already explains it.
      if (!unavailable) console.error("加载口碑榜失败", error);
      this.setData({ status: "error", errorMessage: unavailable
        ? "近期榜暂未就绪，可先查看总榜。"
        : "口碑数据暂时没有加载出来，请稍后重试。" });
    }
  },

  onChangePeriod(event: { currentTarget: { dataset: { period: ReputationPeriod } } }) {
    const period = event.currentTarget.dataset.period;
    if ((period !== "recent" && period !== "all") || period === this.data.selectedPeriod) return;
    this.setData({ selectedPeriod: period });
    this.loadReputation();
  },
  onViewAll() { this.onChangePeriod({ currentTarget: { dataset: { period: "all" } } }); },
  onRetry() { this.loadReputation(true); },

  async refreshForPullDown() {
    await this.loadReputation(true);
  },

  async onPullDownRefresh() {
    if (this.data.isPullRefreshing) return;
    this.setData({ isPullRefreshing: true });
    try {
      await this.refreshForPullDown();
    } finally {
      if (!runtime(this).disposed) this.setData({ isPullRefreshing: false });
    }
  },

  onApplyMultiFilter(event: { detail: { value: MultiFilter; summary: string } }) {
    const multiFilter = normalizeFilter(event.detail.value, 'reputation');
    this.setData({
      multiFilter,
      filterSummary: event.detail.summary,
      visibleDishes: filterReputationDishes(this.data.allRankedDishes, multiFilter),
    });
  },

  onTapDish(event: { currentTarget: { dataset: { id: string } } }) {
    const dishId = event.currentTarget.dataset.id;
    if (dishId) wx.navigateTo({ url: `/pages/dish-detail/dish-detail?dishId=${encodeURIComponent(dishId)}` });
  },
  },
});
