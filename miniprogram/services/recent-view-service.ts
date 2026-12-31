import { storagePrefix } from "../config/target";
import { DishRecordSnapshot } from "../data/personal-records";

export interface RecentDish extends DishRecordSnapshot {
  viewedAt: number;
}

const RECENT_DISHES_STORAGE_KEY = storagePrefix + "eat-in-wust:recent-dishes:v1";
const RECENT_DISHES_LIMIT = 20;

function asText(value: unknown): string | undefined {
  return typeof value === "string" && value.trim() ? value.trim() : undefined;
}

function normalizeRecentDish(value: unknown): RecentDish | undefined {
  if (!value || typeof value !== "object") {
    return undefined;
  }
  const item = value as Partial<RecentDish>;
  const dishId = asText(item.dishId);
  const name = asText(item.name);
  if (!dishId || !name) {
    return undefined;
  }

  return {
    dishId,
    name,
    image: asText(item.image),
    price: typeof item.price === "number" && Number.isFinite(item.price) ? item.price : undefined,
    priceText: asText(item.priceText),
    stallName: asText(item.stallName),
    floorName: asText(item.floorName),
    locationText: asText(item.locationText),
    viewedAt: typeof item.viewedAt === "number" && Number.isFinite(item.viewedAt) ? item.viewedAt : 0,
  };
}

function readRecentDishes(): RecentDish[] {
  try {
    const stored = wx.getStorageSync(RECENT_DISHES_STORAGE_KEY);
    if (!Array.isArray(stored)) {
      return [];
    }
    return stored
      .map(normalizeRecentDish)
      .filter((item): item is RecentDish => Boolean(item))
      .sort((first, second) => second.viewedAt - first.viewedAt)
      .slice(0, RECENT_DISHES_LIMIT);
  } catch (error) {
    console.warn("读取最近浏览失败", error);
    return [];
  }
}

function writeRecentDishes(dishes: RecentDish[]): boolean {
  try {
    wx.setStorageSync(RECENT_DISHES_STORAGE_KEY, dishes);
    return true;
  } catch (error) {
    console.warn("保存最近浏览失败", error);
    return false;
  }
}

export const recentViewService = {
  recordRecentDish(dish: DishRecordSnapshot): boolean {
    const recentDishes = readRecentDishes().filter((item) => item.dishId !== dish.dishId);
    return writeRecentDishes([
      { ...dish, viewedAt: Date.now() },
      ...recentDishes,
    ].slice(0, RECENT_DISHES_LIMIT));
  },

  getRecentDishes(): RecentDish[] {
    return readRecentDishes();
  },

  clearRecentDishes(): boolean {
    return writeRecentDishes([]);
  },

  getRecentCount(): number {
    return readRecentDishes().length;
  },
};
