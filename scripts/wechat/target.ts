// 仅复制到独立的微信工程。连接参数由离线准备工具生成，不从缓存或页面参数读取。
import { appId, releaseOrigin, testOrigin } from "./hosts";

function selectChannel() {
  try {
    const account = wx.getAccountInfoSync().miniProgram;
    if (account.appId !== appId) return;
    const device = wx.getDeviceInfo ? wx.getDeviceInfo() : wx.getSystemInfoSync();
    if (account.envVersion === "release") {
      if (!["ios", "android", "ohos", "ohos_pc", "windows", "mac"].includes(device.platform)) return;
      const version = typeof account.version === "string" ? account.version.trim() : "";
      return {
        origin: releaseOrigin,
        label: "正式版",
        description: version ? "正式版 · " + version : "正式版",
        // 保留已安装正式版用户的收藏和浏览历史。测试通道始终使用独立前缀。
        prefix: "",
      };
    }
    if (testOrigin && testOrigin !== releaseOrigin &&
        (account.envVersion === "develop" || account.envVersion === "trial")) {
      const label = account.envVersion === "trial" ? "体验版" : "开发版";
      return {
        origin: testOrigin,
        label,
        description: label + " · 独立测试环境",
        prefix: account.envVersion + "-" + testOrigin.slice(8) + "-",
      };
    }
  } catch {
    // 账号信息或设备信息不可用时不启用任何服务。
  }
}

const channel = selectChannel();
export const origin = channel ? channel.origin : "";
export const storagePrefix = channel ? channel.prefix : "disabled-";
export const sessionKey = storagePrefix + "eat-in-wust-session-v2-" + appId + "-" + origin;
export const channelLabel = channel ? channel.label : "未连接";
export const versionLabel = channel ? channel.description : "请核对微信账号、版本通道及独立测试服务配置";
export const feedbackHint = "请说明出现问题时所在的页面和操作步骤。请勿提供登录信息或私人照片。";

export async function getLoginCode(): Promise<string> {
  if (!origin) throw new Error(versionLabel);
  const result = await wx.login();
  if (!result || !result.code) throw new Error("微信登录凭证获取失败");
  return result.code;
}
