import { storagePrefix } from "../../config/target";
import { emptyFilter, MultiFilter, normalizeFilter } from '../../services/multi-filter';
import {
  Canteen,
  DishSearchResult,
  StallSearchResult,
} from "../../data/models";
import { createDishRecordSnapshot } from "../../data/personal-records";
import { favoriteService } from "../../services/favorite-service";
import { getCanteens, searchWithFilters } from "../../services/food-data-service";

type SearchPageStatus = "initial" | "typing" | "loading" | "empty" | "error" | "normal";
type SearchResultFilterId = "all" | "dishes" | "stalls";

interface SearchResultFilter {
  id: SearchResultFilterId;
  label: string;
}

interface SearchCanteenOption {
  id: string;
  label: string;
}

interface SearchDishCard {
  id: string;
  name: string;
  image?: string;
  price: number;
  priceText: string;
  stallName: string;
  floorName?: string;
  locationText?: string;
  rating: number | null;
  ratingCount: number;
  favorite: boolean;
  animationStyle: string;
}

interface SearchStallCard extends StallSearchResult {
  animationStyle: string;
}

const SEARCH_FILTERS: SearchResultFilter[] = [
  { id: "all", label: "全部" },
  { id: "dishes", label: "菜品" },
  { id: "stalls", label: "窗口" },
];

const SEARCH_DEBOUNCE_MS = 500;
const SEARCH_HISTORY_STORAGE_KEY = storagePrefix + "eat-in-wust-search-history-v1";
const SEARCH_HISTORY_LIMIT = 8;
let activeSearchRequest = 0;
let searchDebounceTimer: ReturnType<typeof setTimeout> | undefined;

function normalizeSearchKeyword(keyword: string): string {
  return (keyword || "").trim().replace(/\s+/g, " ");
}

function emptyPaging() {
  return {
    exactTotals: false,
    nextDishOffset: null as number | null,
    nextStallOffset: null as number | null,
    loadingMoreDishes: false,
    loadingMoreStalls: false,
    dishPageError: '',
    stallPageError: '',
  };
}
function uniqueResults<T extends { id: string }>(previous: T[], next: T[]): T[] {
  const ids = new Set(previous.map(item => item.id));
  return [...previous, ...next.filter(item => {
    if (ids.has(item.id)) return false;
    ids.add(item.id);
    return true;
  })];
}

function normalizeSearchHistory(value: unknown): string[] {
  if (!Array.isArray(value)) {
    return [];
  }

  const normalizedHistory: string[] = [];
  const normalizedKeys = new Set<string>();

  for (const item of value) {
    if (typeof item !== "string") {
      continue;
    }

    const keyword = normalizeSearchKeyword(item);
    const normalizedKey = keyword.toLocaleLowerCase();
    if (!keyword || normalizedKeys.has(normalizedKey)) {
      continue;
    }

    normalizedHistory.push(keyword);
    normalizedKeys.add(normalizedKey);
    if (normalizedHistory.length >= SEARCH_HISTORY_LIMIT) {
      break;
    }
  }

  return normalizedHistory;
}

function readSearchHistory(): string[] {
  try {
    return normalizeSearchHistory(wx.getStorageSync(SEARCH_HISTORY_STORAGE_KEY));
  } catch (error) {
    console.warn("读取搜索历史失败", error);
    return [];
  }
}

function clearSearchDebounceTimer(): void {
  if (searchDebounceTimer !== undefined) {
    clearTimeout(searchDebounceTimer);
    searchDebounceTimer = undefined;
  }
}

function createDishCard(
  result: DishSearchResult,
  index: number,
  favoriteDishIds: Set<string>,
): SearchDishCard {
  return {
    id: result.id,
    name: result.name,
    image: result.image,
    price: result.price,
    priceText: `¥${result.price}${result.unit ? `/${result.unit}` : ""}`,
    stallName: result.stallName,
    floorName: result.floorName,
    locationText: result.locationText,
    rating: typeof result.rating === "number" ? result.rating : null,
    ratingCount: typeof result.ratingCount === "number" ? result.ratingCount : 0,
    favorite: favoriteDishIds.has(result.id),
    animationStyle: `animation-delay: ${Math.min(index, 8) * 42}ms;`,
  };
}

function applyFavoriteState(dishes: SearchDishCard[]): SearchDishCard[] {
  const favoriteDishIds = new Set(favoriteService.getFavorites().map((dish) => dish.dishId));
  return dishes.map((dish) => ({
    ...dish,
    favorite: favoriteDishIds.has(dish.id),
  }));
}

function createStallCard(result: StallSearchResult, index: number): SearchStallCard {
  return {
    ...result,
    locationText: result.locationText?.trim()
      || result.address?.trim()
      || `${result.canteenName || "未知食堂"} · ${result.floorName || "未知楼层"}`,
    animationStyle: `animation-delay: ${Math.min(index, 8) * 42}ms;`,
  };
}

function getVisibleDishes(
  dishes: SearchDishCard[],
  filterId: SearchResultFilterId,
): SearchDishCard[] {
  return filterId === "stalls" ? [] : dishes;
}

function getVisibleStalls(
  stalls: SearchStallCard[],
  filterId: SearchResultFilterId,
): SearchStallCard[] {
  return filterId === "dishes" ? [] : stalls;
}

Page({
  data: {
    ...emptyPaging(),
    multiFilter: emptyFilter(),
    filterSummary: '不限',
    status: "initial" as SearchPageStatus,
    inputFocused: false,
    query: "",
    canteenOptions: [{ id: "", label: "全部食堂" }] as SearchCanteenOption[],
    selectedCanteenId: "",
    selectedCanteenName: "全部食堂",
    selectedFloorId: "",
    selectedFloorName: "",
    canteenStatus: "loading" as "loading" | "normal" | "error",
    searchPlaceholder: "搜索菜品或窗口",
    searchHistory: [] as string[],
    resultFilters: SEARCH_FILTERS,
    selectedFilterId: "all" as SearchResultFilterId,
    dishResults: [] as SearchDishCard[],
    stallResults: [] as SearchStallCard[],
    visibleDishResults: [] as SearchDishCard[],
    visibleStallResults: [] as SearchStallCard[],
    dishCount: 0,
    stallCount: 0,
    totalCount: 0,
    visibleTotalCount: 0,
    emptyTitle: "暂时没有找到相关内容",
    emptyHint: "换一个菜名或窗口名试试",
    errorMessage: "",
  },

  onLoad(options: { canteenId?: string; floorId?: string }) {
    const selectedCanteenId = options.canteenId || "";
    this.setData({
      multiFilter: { ...emptyFilter(), canteenIds: selectedCanteenId ? [selectedCanteenId] : [], floorsByCanteen: selectedCanteenId && options.floorId ? {[selectedCanteenId]:[options.floorId]} : {} },
      filterSummary: selectedCanteenId ? '当前食堂' : '全部食堂',
      searchHistory: readSearchHistory(),
      selectedFloorId: selectedCanteenId ? (options.floorId || "") : "",
      selectedFloorName: selectedCanteenId && options.floorId ? "当前楼层" : "",
      selectedCanteenId,
      selectedCanteenName: selectedCanteenId ? "当前食堂" : "全部食堂",
      searchPlaceholder: selectedCanteenId ? "搜索当前食堂的菜品或窗口" : "搜索菜品或窗口",
    });
    this.loadCanteens();
  },

  async loadCanteens() {
    const initialFilter = this.data.multiFilter;
    this.setData({ canteenStatus: "loading" });
    try {
      const canteens = await getCanteens();
      // A filter confirmed while metadata was loading must not be overwritten.
      if (this.data.multiFilter !== initialFilter) return;
      const canteenOptions: SearchCanteenOption[] = [
        { id: "", label: "全部食堂" },
        ...canteens.map((canteen: Canteen) => ({
          id: canteen.id,
          label: (canteen.shortName || canteen.name).replace(/食堂$/, ""),
        })),
      ];
      const requestedId = this.data.selectedCanteenId;
      let decodedId = requestedId;
      try {
        decodedId = decodeURIComponent(requestedId);
      } catch (_error) {
        // 无效编码不会被当作食堂 ID；下方回退到全校范围。
      }
      const selected = canteenOptions.find((item) => item.id === requestedId)
        || canteenOptions.find((item) => item.id === decodedId);
      const selectedCanteenId = selected?.id || "";
      const selectedCanteenName = selected?.label || "全部食堂";
      this.setData({
        canteenOptions,
        canteenStatus: "normal",
        selectedCanteenId,
        selectedCanteenName,
        multiFilter: normalizeFilter({ ...initialFilter,
          canteenIds: selectedCanteenId ? [selectedCanteenId] : [],
          floorsByCanteen: selectedCanteenId && this.data.selectedFloorId ? { [selectedCanteenId]: [this.data.selectedFloorId] } : {},
        }, 'search'),
        ...(!selectedCanteenId ? { selectedFloorId: "", selectedFloorName: "" } : {}),
        searchPlaceholder: selectedCanteenId
          ? `搜索${selectedCanteenName}的菜品或窗口`
          : "搜索菜品或窗口",
      });
      if (!selected && this.data.query.trim()) this.runSearch(this.data.query);
    } catch (error) {
      console.warn("读取搜索食堂范围失败", error);
      this.setData({ canteenStatus: "error" });
    }
  },

  onFilterOpen() {
    this.setData({ inputFocused: false });
  },
  onApplyMultiFilter(event: {detail:{value:MultiFilter;summary:string}}) {
    clearSearchDebounceTimer(); activeSearchRequest += 1;
    this.setData({multiFilter:normalizeFilter(event.detail.value, 'search'),filterSummary:event.detail.summary,selectedCanteenId:'',selectedFloorId:'',selectedFloorName:'',searchPlaceholder:'搜索菜品或窗口',inputFocused:false});
    if(this.data.query.trim())this.runSearch(this.data.query);
  },
  onSelectCanteen(event: MiniProgramTapEvent) {
    const id = String(event.currentTarget.dataset.canteenId || "");
    this.selectCanteen(id);
  },

  selectCanteen(id: string) {
    const selected = this.data.canteenOptions.find((item) => item.id === id);
    if (!selected || id === this.data.selectedCanteenId) return;
    clearSearchDebounceTimer();
    activeSearchRequest += 1;
    const selectedCanteenId = id;
    this.setData({
      selectedCanteenId,
      selectedCanteenName: selected.label,
      selectedFloorId: "",
      selectedFloorName: "",
      multiFilter: { ...emptyFilter(), canteenIds: id ? [id] : [] },
      searchPlaceholder: selectedCanteenId
        ? `搜索${selected.label}的菜品或窗口`
        : "搜索菜品或窗口",
    });
    if (this.data.query.trim()) this.runSearch(this.data.query);
  },

  onSearchAllCanteens() {
    this.selectCanteen("");
  },

  onChangeFloor(event: { detail: { id: string; name: string; canteenId: string } }) {
    if (event.detail.canteenId !== this.data.selectedCanteenId) return;
    const changed = this.data.selectedFloorId !== event.detail.id;
    this.setData({ selectedFloorId: event.detail.id, selectedFloorName: event.detail.name,
      multiFilter: normalizeFilter({ ...this.data.multiFilter,
        floorsByCanteen: event.detail.id ? { [event.detail.canteenId]: [event.detail.id] } : {},
      }, 'search'),
    });
    if (changed && this.data.query.trim()) this.runSearch(this.data.query);
  },

  onSearchAllFloors() {
    this.onChangeFloor({ detail: { id: "", name: "", canteenId: this.data.selectedCanteenId } });
  },

  onReady() {
    this.setData({ inputFocused: true });
  },

  onShow() {
    this.syncFavoriteState();
  },

  onHide() {
    clearSearchDebounceTimer();
    this.setData({ inputFocused: false });
  },

  onUnload() {
    clearSearchDebounceTimer();
    activeSearchRequest += 1;
  },

  async onPullDownRefresh() {
    try {
      const query = this.data.query.trim();
      if (query) {
        await this.runSearch(query);
      } else {
        this.syncFavoriteState();
      }
    } finally {
      wx.stopPullDownRefresh();
    }
  },

  syncFavoriteState() {
    if (this.data.status !== "normal") {
      return;
    }
    const dishResults = applyFavoriteState(this.data.dishResults);
    const visibleDishResults = getVisibleDishes(dishResults, this.data.selectedFilterId);
    this.setData({ dishResults, visibleDishResults });
  },

  onSearchInput(event: MiniProgramInputEvent) {
    const query = event.detail.value;
    clearSearchDebounceTimer();
    activeSearchRequest += 1;

    if (!query.trim()) {
      this.resetSearch();
      return;
    }

    this.setData({
      query,
      status: "typing",
      ...emptyPaging(),
      dishResults: [],
      stallResults: [],
      visibleDishResults: [],
      visibleStallResults: [],
      dishCount: 0,
      stallCount: 0,
      totalCount: 0,
      visibleTotalCount: 0,
      errorMessage: "",
    });

    searchDebounceTimer = setTimeout(() => {
      searchDebounceTimer = undefined;
      this.runSearch(query);
    }, SEARCH_DEBOUNCE_MS);
  },

  onSearchConfirm(event: MiniProgramInputEvent) {
    clearSearchDebounceTimer();
    const keyword = normalizeSearchKeyword(event.detail.value);
    this.recordSearchHistory(keyword);
    this.runSearch(keyword);
  },

  onTapSearch() {
    clearSearchDebounceTimer();
    const keyword = normalizeSearchKeyword(this.data.query);
    this.recordSearchHistory(keyword);
    this.runSearch(keyword);
  },

  onTapSearchHistory(event: MiniProgramTapEvent) {
    const keyword = normalizeSearchKeyword(String(event.currentTarget.dataset.keyword || ""));
    if (!keyword) {
      return;
    }

    clearSearchDebounceTimer();
    activeSearchRequest += 1;
    this.setData({ query: keyword, inputFocused: false });
    this.recordSearchHistory(keyword);
    this.runSearch(keyword);
  },

  onClearSearchHistory() {
    try {
      wx.removeStorageSync(SEARCH_HISTORY_STORAGE_KEY);
      this.setData({ searchHistory: [] });
      wx.showToast({ title: "已清空搜索记录", icon: "none" });
    } catch (error) {
      console.warn("清空搜索历史失败", error);
      wx.showToast({ title: "清空失败，请重试", icon: "none" });
    }
  },

  recordSearchHistory(keyword: string) {
    const normalizedKeyword = normalizeSearchKeyword(keyword);
    if (!normalizedKeyword) {
      return;
    }

    const history = normalizeSearchHistory([
      normalizedKeyword,
      ...this.data.searchHistory,
    ]);

    try {
      wx.setStorageSync(SEARCH_HISTORY_STORAGE_KEY, history);
      this.setData({ searchHistory: history });
    } catch (error) {
      console.warn("保存搜索历史失败", error);
    }
  },

  onClearSearch() {
    clearSearchDebounceTimer();
    activeSearchRequest += 1;
    this.resetSearch();
  },

  resetSearch() {
    this.setData({
      ...emptyPaging(),
      query: "",
      status: "initial",
      selectedFilterId: "all",
      dishResults: [],
      stallResults: [],
      visibleDishResults: [],
      visibleStallResults: [],
      dishCount: 0,
      stallCount: 0,
      totalCount: 0,
      visibleTotalCount: 0,
      emptyTitle: "暂时没有找到相关内容",
      emptyHint: "换一个菜名或窗口名试试",
      errorMessage: "",
    });
  },

  async runSearch(keyword: string) {
    clearSearchDebounceTimer();
    const requestId = ++activeSearchRequest;
    const normalizedKeyword = normalizeSearchKeyword(keyword);
    if (!normalizedKeyword) {
      this.resetSearch();
      return;
    }

    this.setData({
      query: normalizedKeyword,
      status: "loading",
      ...emptyPaging(),
      dishResults: [],
      stallResults: [],
      visibleDishResults: [],
      visibleStallResults: [],
      dishCount: 0,
      stallCount: 0,
      totalCount: 0,
      visibleTotalCount: 0,
      errorMessage: "",
    });

    try {
      const result = await searchWithFilters(normalizedKeyword, this.data.multiFilter);
      const dishRecords = result.dishes; const stallRecords = result.stalls;

      if (requestId !== activeSearchRequest) {
        return;
      }

      // 菜品在数组与页面中都排在窗口之前，符合“先决定吃什么”的路径。
      const favoriteDishIds = new Set(favoriteService.getFavorites().map((dish) => dish.dishId));
      const dishResults = dishRecords.map((dish, index) => (
        createDishCard(dish, index, favoriteDishIds)
      ));
      const stallResults = stallRecords.map(createStallCard);
      const exactTotals = result.searchVersion === 1 && !!result.dishPage && !!result.stallPage;
      const dishCount = exactTotals ? result.dishPage!.total : dishResults.length;
      const stallCount = exactTotals ? result.stallPage!.total : stallResults.length;
      const totalCount = dishCount + stallCount;
      const selectedFilterId = this.data.selectedFilterId;
      const visibleDishResults = getVisibleDishes(dishResults, selectedFilterId);
      const visibleStallResults = getVisibleStalls(stallResults, selectedFilterId);

      this.setData({
        dishResults,
        stallResults,
        visibleDishResults,
        visibleStallResults,
        exactTotals,
        nextDishOffset: exactTotals ? result.dishPage!.nextOffset : null,
        nextStallOffset: exactTotals ? result.stallPage!.nextOffset : null,
        dishCount,
        stallCount,
        totalCount,
        visibleTotalCount: visibleDishResults.length + visibleStallResults.length,
        status: totalCount ? "normal" : "empty",
        emptyTitle: this.data.multiFilter.canteenIds.length
          ? `所选范围内没有找到“${normalizedKeyword}”`
          : `没有找到“${normalizedKeyword}”`,
        emptyHint: this.data.multiFilter.canteenIds.length ? "调整范围，或换个关键词试试" : "换一个菜名或窗口名试试",
      });
    } catch (error) {
      if (requestId !== activeSearchRequest) {
        return;
      }

      console.error("搜索数据失败", error);
      this.setData({
        status: "error",
        errorMessage: "搜索失败，请稍后重试",
      });
    }
  },

  onRetry() {
    this.runSearch(this.data.query);
  },

  onLoadMoreDishes() { return this.loadMore('dishes'); },
  onLoadMoreStalls() { return this.loadMore('stalls'); },
  async loadMore(type: 'dishes' | 'stalls') {
    const isDish = type === 'dishes';
    const offset = isDish ? this.data.nextDishOffset : this.data.nextStallOffset;
    const loading = isDish ? this.data.loadingMoreDishes : this.data.loadingMoreStalls;
    if (this.data.status !== 'normal' || offset === null || loading) return;
    const requestId = activeSearchRequest;
    const keyword = this.data.query;
    const filter = this.data.multiFilter;
    this.setData(isDish
      ? { loadingMoreDishes: true, dishPageError: '' }
      : { loadingMoreStalls: true, stallPageError: '' });
    try {
      const result = await searchWithFilters(keyword, filter, { type, offset });
      if (requestId !== activeSearchRequest) return;
      const page = isDish ? result.dishPage : result.stallPage;
      if (result.searchVersion !== 1 || !page || (page.nextOffset !== null && page.nextOffset <= offset)) {
        throw new Error('Invalid search page');
      }
      const favoriteIds = new Set(favoriteService.getFavorites().map(item => item.dishId));
      const dishResults = isDish
        ? uniqueResults(this.data.dishResults, result.dishes.map((dish, index) => createDishCard(dish, index, favoriteIds)))
        : this.data.dishResults;
      const stallResults = isDish
        ? this.data.stallResults
        : uniqueResults(this.data.stallResults, result.stalls.map(createStallCard));
      const visibleDishResults = getVisibleDishes(dishResults, this.data.selectedFilterId);
      const visibleStallResults = getVisibleStalls(stallResults, this.data.selectedFilterId);
      const dishCount = isDish ? page.total : this.data.dishCount;
      const stallCount = isDish ? this.data.stallCount : page.total;
      this.setData({
        dishResults, stallResults, visibleDishResults, visibleStallResults, dishCount, stallCount,
        totalCount: dishCount + stallCount,
        visibleTotalCount: visibleDishResults.length + visibleStallResults.length,
        ...(isDish ? { nextDishOffset: page.nextOffset } : { nextStallOffset: page.nextOffset }),
      });
    } catch (_error) {
      if (requestId === activeSearchRequest) {
        this.setData(isDish ? { dishPageError: '加载失败，点击重试' } : { stallPageError: '加载失败，点击重试' });
      }
    } finally {
      if (requestId === activeSearchRequest) {
        this.setData(isDish ? { loadingMoreDishes: false } : { loadingMoreStalls: false });
      }
    }
  },

  onChangeResultFilter(event: { detail: { id: string } }) {
    const filterId = event.detail.id as SearchResultFilterId;
    if (!SEARCH_FILTERS.some((filter) => filter.id === filterId)) {
      return;
    }

    const visibleDishResults = getVisibleDishes(this.data.dishResults, filterId);
    const visibleStallResults = getVisibleStalls(this.data.stallResults, filterId);
    this.setData({
      selectedFilterId: filterId,
      visibleDishResults,
      visibleStallResults,
      visibleTotalCount: visibleDishResults.length + visibleStallResults.length,
    });
  },

  onTapDishCard(event: { detail: { id: string } }) {
    const dishId = event.detail.id;
    if (!dishId) {
      return;
    }

    this.recordSearchHistory(this.data.query);
    wx.navigateTo({
      url: `/pages/dish-detail/dish-detail?dishId=${encodeURIComponent(dishId)}`,
    });
  },

  onToggleDishFavorite(event: { detail: { id?: string; favorite?: boolean } }) {
    const dishId = event.detail.id;
    const shouldFavorite = event.detail.favorite;
    const dish = this.data.dishResults.find((item) => item.id === dishId);
    if (!dishId || typeof shouldFavorite !== "boolean" || !dish) {
      return;
    }

    const success = shouldFavorite
      ? favoriteService.addFavorite(createDishRecordSnapshot(dish))
      : favoriteService.removeFavorite(dishId);
    if (!success) {
      wx.showToast({ title: "保存收藏失败，请重试", icon: "none" });
      return;
    }
    this.syncFavoriteState();
  },

  onTapStallResult(event: MiniProgramTapEvent) {
    const stallId = event.currentTarget.dataset.stallId;
    if (!stallId) {
      return;
    }

    this.recordSearchHistory(this.data.query);
    wx.navigateTo({
      url: `/pages/stall-detail/stall-detail?stallId=${encodeURIComponent(stallId)}`,
    });
  },

  onTapCatalogContribute(event: MiniProgramTapEvent) {
    const type = event.currentTarget.dataset.type === "STALL" ? "STALL" : "DISH";
    const name = normalizeSearchKeyword(this.data.query).slice(0, 60);
    this.recordSearchHistory(name);
    wx.navigateTo({
      url: `/pages/catalog-contribute/catalog-contribute?type=${type}&name=${encodeURIComponent(name)}`,
    });
  },
});
