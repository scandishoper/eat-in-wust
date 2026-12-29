import { getCanteens, getFloorsByCanteen } from '../../services/food-data-service';
import type { Canteen, Floor } from '../../data/models';
import {
  clearFilterSection, describeFilter, emptyFilter, FilterRequest, FilterSection,
  normalizeFilter,
} from '../../services/multi-filter';

Component({
  properties: {
    value: Object, summary: { type: String, value: '不限' }, mode: { type: String, value: 'search' },
    fixedCanteenId: { type: String, value: '' }, layout: { type: String, value: 'default' },
  },
  data: {
    canteens: [] as Canteen[], floors: [] as Floor[],
    presentation: describeFilter(emptyFilter(), 'search'),
  },
  observers: {
    'value, mode, fixedCanteenId'() { this.renderSummary(); if (this._attached) this.loadLabels(); },
  },
  lifetimes: {
    attached() { this._attached = true; this.renderSummary(); this.loadLabels(); },
    detached() { this._attached = false; this._labelRequest = (this._labelRequest || 0) + 1; },
  },
  methods: {
    renderSummary() {
      this.setData({ presentation: describeFilter(this.data.value || emptyFilter(), this.data.mode,
        this.data.canteens, this.data.floors, this.data.fixedCanteenId) });
    },
    async loadLabels() {
      if (this.data.layout === 'recovery') return;
      const generation = this._labelRequest = (this._labelRequest || 0) + 1;
      const value = normalizeFilter(this.data.value || emptyFilter(), this.data.mode, this.data.fixedCanteenId);
      try {
        const canteens = await getCanteens();
        const groups = await Promise.all(value.canteenIds.filter(id => value.floorsByCanteen[id]?.length)
          .map(id => getFloorsByCanteen(id).catch(() => [] as Floor[])));
        if (!this._attached || generation !== this._labelRequest) return;
        this.setData({ canteens, floors: groups.reduce((all, group) => all.concat(group), [] as Floor[]) });
        this.renderSummary();
      } catch (_error) { /* Keep selections visible; the sheet offers an explicit retry. */ }
    },
    onOpen(event?: { currentTarget?: { dataset?: { section?: FilterSection } } }) {
      const focus = event?.currentTarget?.dataset?.section || 'scope';
      const pages = getCurrentPages();
      const page = pages[pages.length - 1] as { selectComponent: (id: string) => { open: (request: FilterRequest) => void } } | undefined;
      const sheet = page?.selectComponent('#multi-filter-sheet');
      if (!sheet) return;
      wx.hideKeyboard();
      this.triggerEvent('open');
      sheet.open({
        value: normalizeFilter(this.data.value || emptyFilter(), this.data.mode, this.data.fixedCanteenId),
        mode: this.data.mode, fixedCanteenId: this.data.fixedCanteenId, focus,
        apply: (value, summary) => { if (this._attached) this.triggerEvent('change', { value, summary }); },
      });
    },
    onRemove(event: { currentTarget: { dataset: { section: string } } }) {
      const value = clearFilterSection(this.data.value || emptyFilter(), event.currentTarget.dataset.section, this.data.mode, this.data.fixedCanteenId);
      this.triggerEvent('change', { value, summary: describeFilter(value, this.data.mode, this.data.canteens, this.data.floors, this.data.fixedCanteenId).summary });
    },
    onReset() {
      const value = normalizeFilter(emptyFilter(), this.data.mode, this.data.fixedCanteenId);
      this.triggerEvent('change', { value, summary: '不限' });
    },
  },
});
