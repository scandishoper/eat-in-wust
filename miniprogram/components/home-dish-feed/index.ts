import { DishFeedItem, PageStatus } from '../../data/models';
import { getDishFeed } from '../../services/food-data-service';
import { favoriteService } from '../../services/favorite-service';
import { createDishRecordSnapshot } from '../../data/personal-records';

const categories = [
  {id: '', label: '全部'}, {id: 'rice', label: '饭'},
  {id: 'noodles,rice-noodles', label: '粉面'}, {id: 'snacks', label: '小吃'}, {id: 'drinks', label: '饮品'},
];
const versions = new WeakMap<object, number>();
const mounted = new WeakSet<object>();
Component({
  properties: {canteenId: {type: String, value: ''}},
  data: {categories, category: '', items: [] as Array<DishFeedItem & {favorite: boolean}>, status: 'loading' as PageStatus, cursor: '', hasMore: false, loadingMore: false, moreError: false},
  lifetimes: {
    attached() { mounted.add(this); this.reload(); },
    detached() { mounted.delete(this); versions.set(this, (versions.get(this) || 0) + 1); },
  },
  observers: {canteenId() { if (mounted.has(this)) this.reload(); }},
  methods: {
    async reload() {
      versions.set(this, (versions.get(this) || 0) + 1);
      this.setData({items: [], cursor: '', hasMore: false, status: 'loading', loadingMore: false, moreError: false});
      await this.loadPage(true);
    },
    async loadPage(first = false) {
      if (this.data.loadingMore || (!first && (!this.data.hasMore || !this.data.cursor))) return;
      const version = versions.get(this);
      this.setData({loadingMore: true, moreError: false});
      try {
        const page = await getDishFeed({canteenId: this.data.canteenId || undefined, browseCategory: this.data.category || undefined, limit: 20, cursor: first ? undefined : this.data.cursor});
        if (!mounted.has(this) || version !== versions.get(this)) return;
        if (!first && page.hasMore && page.nextCursor === this.data.cursor) throw Error('NON_ADVANCING_CURSOR');
        const favorites = new Set(favoriteService.getFavorites().map(item => item.dishId));
        const known = new Set(this.data.items.map(item => item.id));
        const additions = page.items.filter(item => !known.has(item.id)).map(item => ({...item, image: item.cover?.mediumUrl || item.image, favorite: favorites.has(item.id)}));
        const items = [...this.data.items, ...additions];
        // Campus feed is a balanced sample, not a paginated full catalogue. Never
        // manufacture a cursor or repeatedly request the same sample.
        this.setData({items, cursor: page.nextCursor || '', hasMore: page.hasMore, status: items.length ? 'normal' : 'empty'});
      } catch {
        if (mounted.has(this) && version === versions.get(this)) this.setData(first ? {status: 'error'} : {moreError: true});
      } finally {
        if (mounted.has(this) && version === versions.get(this)) this.setData({loadingMore: false});
      }
    },
    more() { return this.loadPage(); },
    changeCategory(event: MiniProgramTapEvent) {
      const category = String(event.currentTarget.dataset.id || '');
      if (category === this.data.category || !categories.some(item => item.id === category)) return;
      this.setData({category}); this.reload();
    },
    syncFavorites() {
      const favorites = new Set(favoriteService.getFavorites().map(item => item.dishId));
      this.setData({items: this.data.items.map(item => ({...item, favorite: favorites.has(item.id)}))});
    },
    open(event: {detail: {id: string}}) {
      if (event.detail.id) wx.navigateTo({url: '/pages/dish-detail/dish-detail?dishId=' + encodeURIComponent(event.detail.id)});
    },
    favorite(event: {detail: {id: string; favorite: boolean}}) {
      const dish = this.data.items.find(item => item.id === event.detail.id);
      if (!dish) return;
      const ok = event.detail.favorite ? favoriteService.addFavorite(createDishRecordSnapshot(dish)) : favoriteService.removeFavorite(dish.id);
      if (ok) this.syncFavorites(); else wx.showToast({title: '收藏未保存，请重试', icon: 'none'});
    },
    search() { wx.navigateTo({url: '/pages/search/search' + (this.data.canteenId ? '?canteenId=' + encodeURIComponent(this.data.canteenId) : '')}); },
  },
});
