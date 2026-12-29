Page({
  onShow() {
    getApp().globalData.mainTabIndex = 1;
    getApp().globalData.reputationSection = 'reviews';
    wx.switchTab({ url: "/pages/main-tabs/main-tabs" });
  },

  onPullDownRefresh() {
    wx.stopPullDownRefresh();
  },
});
