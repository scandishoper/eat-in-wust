import { getCanteens, getFloorsByCanteen } from '../../services/food-data-service';
import { Canteen, Floor } from '../../data/models';
import {
  allowsFloors, describeFilter, emptyFilter, filterCategories, FILTER_BUDGETS,
  FilterRequest, hasRealFloors, MultiFilter, normalizeFilter, budgetLabel,
} from '../../services/multi-filter';

const requests = new WeakMap<object, FilterRequest>();
interface ToggleEvent { currentTarget: { dataset: { kind: string; id: string; canteenId: string } }; }
Component({
  data: {
    visible: false, status: 'loading', mode: 'search', fixedCanteenId: '', draft: emptyFilter(),
    canteens: [] as Canteen[], floors: [] as Floor[], places: [] as any[], categories: [] as any[],
    budgets: FILTER_BUDGETS, expandedCanteenId: '', floorStates: {} as Record<string, string>,
    scrollTarget: '', contentHeight: 0, canApply: false,
  },
  pageLifetimes: { hide() { this.close(); } },
  lifetimes: { detached() { requests.delete(this); } },
  methods: {
    async open(request: FilterRequest) {
      requests.set(this, request);
      const draft = normalizeFilter(request.value || emptyFilter(), request.mode, request.fixedCanteenId);
      this.setData({
        visible: true, status: 'loading', mode: request.mode, fixedCanteenId: request.fixedCanteenId,
        draft, canteens: [], floors: [], floorStates: {}, expandedCanteenId: '', scrollTarget: '', canApply: false,
      });
      try {
        const canteens = await getCanteens();
        if (requests.get(this) !== request) return;
        draft.canteenIds = draft.canteenIds.filter(id => canteens.some(c => c.id === id));
        if (request.fixedCanteenId && !draft.canteenIds.length) throw new Error('食堂已不可用');
        const normalized = normalizeFilter(draft, request.mode);
        canteens.filter(c => !hasRealFloors(c)).forEach(c => { delete normalized.floorsByCanteen[c.id]; });
        this.setData({ canteens, draft: normalized, status: 'normal' });
        this.renderOptions();
        // Only existing floor selections need validation. Other floor lists are lazy.
        await Promise.all(normalized.canteenIds.filter(id => normalized.floorsByCanteen[id]?.length).map(id => this.loadFloors(id)));
        if (requests.get(this) !== request) return;
        this.renderOptions();
        this.setData({ scrollTarget: 'filter-' + (request.focus || 'scope') });
      } catch (_error) {
        if (requests.get(this) === request) this.setData({ status: 'error', canApply: false });
      }
    },
    retry() {
      const request = requests.get(this);
      if (request) this.open({ ...request, value: this.data.draft });
    },
    close() {
      requests.delete(this);
      this.setData({ visible: false, canApply: false });
    },
    renderOptions() {
      const d = this.data.draft;
      const places = this.data.canteens.filter(c => !this.data.fixedCanteenId || c.id === this.data.fixedCanteenId).map(c => {
        const selected = d.canteenIds.includes(c.id);
        const selectedFloors = d.floorsByCanteen[c.id] || [];
        const floors = this.data.floors.filter(f => f.canteenId === c.id);
        const floorState = this.data.floorStates[c.id] || 'idle';
        const showFloors = allowsFloors(this.data.mode) && hasRealFloors(c) && selected
          && (floorState !== 'normal' || floors.length > 1);
        return {
          id: c.id, label: c.shortName || c.name, selected, showFloors, floorState,
          expanded: this.data.expandedCanteenId === c.id,
          allFloors: !selectedFloors.length,
          floorLabel: selectedFloors.length
            ? floors.filter(f => selectedFloors.includes(f.id)).map(f => f.name).join('、') || '已选楼层'
            : '不限楼层',
          options: floors.map(f => ({ id: f.id, label: f.name, selected: selectedFloors.includes(f.id) })),
        };
      });
      const canApply = this.data.status === 'normal' && !d.canteenIds.some(id =>
        (d.floorsByCanteen[id] || []).length && this.data.floorStates[id] !== 'normal');
      const categories = filterCategories(this.data.mode).map(c => ({ ...c, selected: d.categoryIds.includes(c.id) }));
      const budgets = FILTER_BUDGETS.some(b => b.id === d.budgetId) ? FILTER_BUDGETS
        : [...FILTER_BUDGETS, { id: d.budgetId, label: budgetLabel(d.budgetId) }];
      this.setData({ places, categories, budgets, canApply }, () => this.measureContent());
    },
    measureContent() {
      // Natural panel height for small forms, bounded scrolling for long forms.
      if (!this.createSelectorQuery) return;
      this.createSelectorQuery().select('.filter-content').boundingClientRect((rect: { height: number } | null) => {
        if (rect && this.data.visible) this.setData({ contentHeight: Math.ceil(rect.height) });
      }).exec();
    },
    async loadFloors(canteenId: string) {
      const request = requests.get(this);
      if (!request || this.data.floorStates[canteenId] === 'loading' || this.data.floorStates[canteenId] === 'normal') return;
      this.setData({ floorStates: { ...this.data.floorStates, [canteenId]: 'loading' } });
      this.renderOptions();
      try {
        const records = await getFloorsByCanteen(canteenId);
        if (requests.get(this) !== request) return;
        const floors = records.filter(f => f.canteenId === canteenId).sort((a, b) => a.level - b.level);
        const draft = normalizeFilter(this.data.draft, this.data.mode, this.data.fixedCanteenId);
        const selected = (draft.floorsByCanteen[canteenId] || []).filter(id => floors.some(f => f.id === id));
        if (selected.length && floors.length > 1) draft.floorsByCanteen[canteenId] = selected;
        else delete draft.floorsByCanteen[canteenId];
        this.setData({
          draft, floors: [...this.data.floors.filter(f => f.canteenId !== canteenId), ...floors],
          floorStates: { ...this.data.floorStates, [canteenId]: 'normal' },
        });
      } catch (_error) {
        if (requests.get(this) !== request) return;
        this.setData({ floorStates: { ...this.data.floorStates, [canteenId]: 'error' } });
      }
      this.renderOptions();
    },
    onExpandFloors(event: ToggleEvent) {
      const id = event.currentTarget.dataset.id;
      const place = this.data.places.find(p => p.id === id);
      if (!place?.showFloors) return;
      this.setData({ expandedCanteenId: this.data.expandedCanteenId === id ? '' : id });
      this.renderOptions();
      if (this.data.expandedCanteenId) this.loadFloors(id);
    },
    onRetryFloors(event: ToggleEvent) { this.loadFloors(event.currentTarget.dataset.id); },
    toggle(event: ToggleEvent) {
      if (this.data.status !== 'normal' || !requests.has(this)) return;
      const { kind, id, canteenId } = event.currentTarget.dataset;
      const d = normalizeFilter(this.data.draft, this.data.mode, this.data.fixedCanteenId);
      const toggle = (items: string[]) => items.includes(id) ? items.filter(x => x !== id) : [...items, id];
      if (kind === 'canteen') {
        if (this.data.fixedCanteenId || (id && !this.data.canteens.some(c => c.id === id))) return;
        d.canteenIds = id ? toggle(d.canteenIds) : [];
        Object.keys(d.floorsByCanteen).forEach(cid => { if (!d.canteenIds.includes(cid)) delete d.floorsByCanteen[cid]; });
      }
      if (kind === 'floor') {
        if (!allowsFloors(this.data.mode) || !d.canteenIds.includes(canteenId)) return;
        if (id && !this.data.floors.some(f => f.id === id && f.canteenId === canteenId)) return;
        d.floorsByCanteen[canteenId] = id ? toggle(d.floorsByCanteen[canteenId] || []) : [];
      }
      if (kind === 'category') {
        if (id && !filterCategories(this.data.mode).some(c => c.id === id)) return;
        d.categoryIds = id ? toggle(d.categoryIds) : [];
      }
      if (kind === 'budget' && this.data.mode === 'random' && this.data.budgets.some(b => b.id === id)) d.budgetId = id;
      this.setData({ draft: normalizeFilter(d, this.data.mode, this.data.fixedCanteenId) });
      this.renderOptions();
    },
    reset() {
      this.setData({ draft: normalizeFilter(emptyFilter(), this.data.mode, this.data.fixedCanteenId), expandedCanteenId: '' });
      this.renderOptions();
    },
    apply() {
      const request = requests.get(this);
      if (!request || !this.data.canApply) return;
      const value = normalizeFilter(this.data.draft, this.data.mode, this.data.fixedCanteenId);
      const summary = describeFilter(value, this.data.mode, this.data.canteens, this.data.floors, this.data.fixedCanteenId).summary;
      this.close();
      request.apply(value, summary);
    },
    onStop() {},
  },
});
