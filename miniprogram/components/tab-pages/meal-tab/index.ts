import { createMealRecordsController } from '../../../pages/meal-records/meal-records-controller';

const {data, onLoad, onShow, onUnload, ...methods} = createMealRecordsController();
Component({
  data: {...data, isPullRefreshing: false},
  lifetimes: {
    attached() { onLoad.call(this, {}); },
    detached() { onUnload.call(this); },
  },
  methods: {
    ...methods,
    async onTabActivated() {
      if (this._activating) return;
      this._activating = true;
      try { await onShow.call(this); } finally { this._activating = false; }
    },
    async refreshForPullDown() { await this.load(); },
    async onPullDownRefresh() {
      if (this.data.isPullRefreshing) return;
      this.setData({isPullRefreshing: true});
      try { await this.refreshForPullDown(); } finally { this.setData({isPullRefreshing: false}); }
    },
  },
});
