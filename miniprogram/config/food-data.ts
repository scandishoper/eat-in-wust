/** 本地演示只访问同一台机器。断网、重试和切换食堂都不会改变服务地址。 */
const origin = "http://127.0.0.1:8080";
export const foodDataConfig = { apiBaseUrl: origin + "/api/v1" } as const;

export const DEV_USE_TOP_RATED_DISH_AS_STALL_COVER = true;

export function getEffectiveApiBaseUrl(): string {
  return foodDataConfig.apiBaseUrl;
}

export function logDevtoolsApiBaseUrl(): void {
  console.info("[吃在武科] 本地演示", foodDataConfig.apiBaseUrl);
}

/** 允许本机服务、本地包和微信临时文件。禁止缓存或显示外站图片。 */
export function isLocalImageUrl(value: string): boolean {
  return value.startsWith(origin + "/") || value.startsWith("/images/") ||
    value.startsWith("wxfile://") || /^http:\/\/(tmp|usr)\//.test(value);
}

/** 只接受本机绝对地址和服务端返回的相对媒体路径。 */
export function resolveApiUrl(value: string): string {
  if (!value || value.startsWith(origin + "/")) return value;
  if (/^(?:[a-z][\w+.-]*:|[\\/]{2})/i.test(value.trim())) return "";
  return origin + (value.startsWith("/") ? value : "/" + value);
}
