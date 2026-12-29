/** Copy only on an explicit user action. Preserve original whitespace and newlines. */
export function copyText(text: string): void {
  if (typeof text !== "string" || !text.trim()) return;
  wx.setClipboardData({
    data: text,
    // WeChat supplies the success prompt; do not display a second toast.
    fail() { wx.showToast({ title: "复制失败，请重试", icon: "none" }); },
  });
}
