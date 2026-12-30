import { versionLabel } from "../../config/target";

Page({
  data: { versionLabel },

  onPullDownRefresh() {
    wx.stopPullDownRefresh();
  },
});
