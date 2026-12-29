const template = [
  "页面与操作步骤",
  "1. ",
  "预期结果",
  "实际结果",
  "开发者工具和基础库版本",
].join("\n");

Page({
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
