// 开发工程只含回环地址。独立生成的微信工程会整体替换这个模块。
function allowDemo(): boolean {
  try {
    const device = wx.getDeviceInfo ? wx.getDeviceInfo() : wx.getSystemInfoSync();
    if (device.platform !== "devtools") return false;
    const account = wx.getAccountInfoSync && wx.getAccountInfoSync().miniProgram;
    return !account || ((!account.appId || account.appId === "touristappid") &&
      (!account.envVersion || account.envVersion === "develop"));
  } catch {
    return false;
  }
}

export const origin = allowDemo() ? "http://127.0.0.1:8080" : "";
export const storagePrefix = origin ? "demo-" : "disabled-";
export const sessionKey = origin ? "eat-in-wust-local-demo-session-v1" : "disabled-session";
export const channelLabel = origin ? "本地演示" : "未连接";
export const versionLabel = origin ? "本地演示版 · 仅含虚构数据" : "请用游客模式打开开发工程";
export const feedbackHint = "这里使用虚构的食堂和菜品。请用示例数据重现问题，再把操作步骤发给项目维护者。";

export async function getLoginCode(): Promise<string> {
  if (!origin) throw new Error(versionLabel);
  return "local-demo";
}
