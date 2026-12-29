/** 将评分格式化为统一的一位小数展示；空值和无效值返回空字符串。 */
export function formatRating(value: number | null | undefined): string {
  return typeof value === "number" && Number.isFinite(value)
    ? value.toFixed(1)
    : "";
}
