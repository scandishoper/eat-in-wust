Page({
  onShow() {
    getApp().globalData.mainTabIndex = 1;
    wx.switchTab({ url: "/pages/main-tabs/main-tabs" });
  },

  onPullDownRefresh() {
    wx.stopPullDownRefresh();
  },
});
