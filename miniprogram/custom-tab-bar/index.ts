const TAB_ITEMS = ["吃什么", "口碑", "饭迹", "我的"];
const MAIN_TAB_ROUTE = "pages/main-tabs/main-tabs";

Component({
  data: {
    items: TAB_ITEMS,
    selected: 0,
    discussionOpen: false,
  },

  methods: {
    setDiscussionOpen(discussionOpen: boolean) {
      this.setData({ discussionOpen });
    },
    setSelected(selected: number) {
      this.setData({ selected });
    },

    onSelect(event: { currentTarget: { dataset: { index: string | number } } }) {
      const selected = Number(event.currentTarget.dataset.index);
      if (!Number.isInteger(selected) || selected < 0 || selected >= TAB_ITEMS.length) return;

      getApp().globalData.mainTabIndex = selected;
      const currentPage = getCurrentPages().slice(-1)[0] as any;
      if (currentPage?.route === MAIN_TAB_ROUTE && typeof currentPage.setActiveTab === "function") {
        currentPage.setActiveTab(selected);
        return;
      }

      wx.switchTab({ url: "/pages/main-tabs/main-tabs" });
    },
  },
});
