import { channelLabel, origin, versionLabel } from "./target";

/** 真实请求、重试、上传及私密照片下载在同一处检查，绝不回退到其他环境。 */
export const foodDataConfig = {
  get apiBaseUrl(): string {
    if (!origin) throw new Error(versionLabel);
    return getEffectiveApiBaseUrl();
  },
};

export const DEV_USE_TOP_RATED_DISH_AS_STALL_COVER = true;

export function getEffectiveApiBaseUrl(): string {
  // 禁用网络时缓存也不能命中其他环境。
  return origin ? origin + "/api/v1" : "";
}

export function checkAppEnvironment(): void {
  if (!origin) {
    wx.showModal({ title: "当前环境未启用", content: versionLabel, showCancel: false });
    return;
  }
  console.info("[吃在武科]", channelLabel);
}

/** 只接受当前服务、包内资源和微信临时文件。 */
export function isAllowedImageUrl(value: string): boolean {
  return (!!origin && value.startsWith(origin + "/")) || value.startsWith("/images/") ||
    value.startsWith("wxfile://") || /^http:\/\/(tmp|usr)\//.test(value);
}

/** 外部地址和协议相对地址不可用作媒体路径。 */
export function resolveApiUrl(value: string): string {
  if (!origin || !value) return "";
  if (value.startsWith(origin + "/")) return value;
  if (/^(?:[a-z][\w+.-]*:|[\\/]{2})/i.test(value.trim()) || value.includes("\\")) return "";
  return origin + (value.startsWith("/") ? value : "/" + value);
}
