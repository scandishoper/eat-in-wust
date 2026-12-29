/**
 * 个人记录仅保存展示个人菜品记录所需的轻量快照。
 * 不缓存完整 Dish，避免服务端菜品字段变更后遗留旧业务数据。
 */
export interface DishRecordSnapshot {
  dishId: string;
  name: string;
  image?: string;
  price?: number | null;
  priceText?: string;
  stallName?: string;
  floorName?: string;
  locationText?: string;
}

export interface DishRecordSource {
  id: string;
  name: string;
  image?: string;
  price?: number | null;
  priceText?: string;
  stallName?: string;
  floorName?: string;
  locationText?: string;
}

function cleanText(value: unknown): string | undefined {
  return typeof value === "string" && value.trim() ? value.trim() : undefined;
}

export function createDishRecordSnapshot(source: DishRecordSource): DishRecordSnapshot {
  const price = typeof source.price === "number" && Number.isFinite(source.price)
    ? source.price
    : undefined;

  return {
    dishId: source.id,
    name: source.name,
    image: cleanText(source.image),
    price,
    priceText: cleanText(source.priceText) || (price === undefined ? undefined : `¥${price}`),
    stallName: cleanText(source.stallName),
    floorName: cleanText(source.floorName),
    locationText: cleanText(source.locationText),
  };
}
