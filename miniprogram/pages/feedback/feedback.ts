import { feedbackHint, versionLabel } from "../../config/target";

const template = [
  versionLabel,
  "页面与操作步骤",
  "1. ",
  "预期结果",
  "实际结果",
  "设备和微信版本",
].join("\n");

Page({
  data: { feedbackHint },

  onCopyTemplate() {
    wx.setClipboardData({
      data: template,
      fail() { wx.showToast({ title: "复制失败，请重试", icon: "none" }); },
    });
  },

  onPullDownRefresh() {
    wx.stopPullDownRefresh();
  },
});
