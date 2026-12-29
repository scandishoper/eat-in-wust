import { emptyFilter, MultiFilter, normalizeFilter } from '../../services/multi-filter';
import { DishFeedItem, PageStatus } from '../../data/models';
import { getCanteens, randomWithFilters } from '../../services/food-data-service';
import { formatRating } from '../../utils/rating';

interface RandomDish extends DishFeedItem { displayTags: string[]; ratingLabel: string; }
const SWAP_OUT_DURATION = 150;
const SWAP_IN_DURATION = 210;
let swapOutTimer: ReturnType<typeof setTimeout> | undefined;
let swapInTimer: ReturnType<typeof setTimeout> | undefined;
let randomRequestId = 0;
function stopMotion() {
  if (swapOutTimer) clearTimeout(swapOutTimer);
  if (swapInTimer) clearTimeout(swapInTimer);
}
function toRandomDish(dish: DishFeedItem): RandomDish {
  return { ...dish, displayTags: dish.tags.slice(0, 2), ratingLabel: formatRating(dish.rating) };
}
Page({
  data: {
    multiFilter: emptyFilter(), filterSummary: '不限',
    status: 'loading' as PageStatus, errorMessage: '', suggestionError: '',
    currentDish: null as RandomDish | null, isSwapping: false, cardMotionClass: '',
  },
  onLoad() { this.loadRandomMeal(); },
  onUnload() { randomRequestId += 1; stopMotion(); },
  async onPullDownRefresh() {
    stopMotion();
    try { await this.loadSuggestion(this.data.currentDish?.id); }
    finally { wx.stopPullDownRefresh(); }
  },
  async loadRandomMeal() {
    const generation = ++randomRequestId;
    this.setData({ status: 'loading', errorMessage: '', currentDish: null });
    try {
      const canteens = await getCanteens();
      if (generation !== randomRequestId) return;
      if (!canteens.length) {
        this.setData({ status: 'empty', errorMessage: '暂时还没有食堂和菜品数据' });
        return;
      }
      await this.loadSuggestion();
    } catch (_error) {
      if (generation === randomRequestId) this.setData({ status: 'error', errorMessage: '随机推荐失败，请稍后重试' });
    }
  },
  async loadSuggestion(excludeDishId?: string, motionClass = ''): Promise<number> {
    const requestId = ++randomRequestId;
    this.setData({ status: 'normal', isSwapping: true, suggestionError: '', currentDish: null });
    try {
      const dish = await randomWithFilters(this.data.multiFilter, excludeDishId);
      if (requestId !== randomRequestId) return 0;
      this.setData({
        status: 'normal', errorMessage: '', suggestionError: '',
        currentDish: dish ? toRandomDish(dish) : null,
        isSwapping: false, cardMotionClass: dish ? motionClass : '',
      });
      return requestId;
    } catch (error) {
      if (requestId !== randomRequestId) return 0;
      const budgetNotReady = (error as { statusCode?: number }).statusCode === 400
        && ['under-15', 'under-20', 'under-30'].includes(this.data.multiFilter.budgetId);
      this.setData({
        status: 'normal', isSwapping: false, cardMotionClass: '',
        suggestionError: budgetNotReady ? '新的预算筛选暂未上线，请调整预算后重试' : '筛选结果加载失败，请稍后重试',
      });
      return 0;
    }
  },
  async onApplyMultiFilter(event: { detail: { value: MultiFilter; summary: string } }) {
    stopMotion();
    this.setData({
      multiFilter: normalizeFilter(event.detail.value, 'random'),
      filterSummary: event.detail.summary, cardMotionClass: '',
    });
    await this.loadSuggestion();
  },
  onRetrySuggestion() { this.loadSuggestion(); },
  onTapRandom() {
    if (this.data.isSwapping || !this.data.currentDish) return;
    stopMotion();
    const currentDishId = this.data.currentDish.id;
    const action = ++randomRequestId;
    this.setData({ isSwapping: true, cardMotionClass: 'random-decision-card--leaving' });
    swapOutTimer = setTimeout(async () => {
      if (action !== randomRequestId) return;
      const completed = await this.loadSuggestion(currentDishId, 'random-decision-card--entering');
      if (completed && completed === randomRequestId) swapInTimer = setTimeout(() => {
        if (completed === randomRequestId) this.setData({ cardMotionClass: '' });
      }, SWAP_IN_DURATION);
    }, SWAP_OUT_DURATION);
  },
  onTapDish() {
    if (this.data.isSwapping) return;
    const dishId = this.data.currentDish?.id;
    if (dishId) wx.navigateTo({ url: '/pages/dish-detail/dish-detail?dishId=' + encodeURIComponent(dishId) });
  },
  onRetry() { this.loadRandomMeal(); },
});
