Page({
  onShow() {
    getApp().globalData.mainTabIndex = 3;
    wx.switchTab({ url: "/pages/main-tabs/main-tabs" });
  },

  onPullDownRefresh() {
    wx.stopPullDownRefresh();
  },
});
