import { storagePrefix } from "../config/target";
import { DishRecordSnapshot } from "../data/personal-records";

export interface FavoriteDish extends DishRecordSnapshot {
  savedAt: number;
}

const FAVORITES_STORAGE_KEY = storagePrefix + "eat-in-wust:favorites:v1";

function asText(value: unknown): string | undefined {
  return typeof value === "string" && value.trim() ? value.trim() : undefined;
}

function normalizeFavorite(value: unknown): FavoriteDish | undefined {
  if (!value || typeof value !== "object") {
    return undefined;
  }
  const item = value as Partial<FavoriteDish>;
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
    savedAt: typeof item.savedAt === "number" && Number.isFinite(item.savedAt) ? item.savedAt : 0,
  };
}

function readFavorites(): FavoriteDish[] {
  try {
    const stored = wx.getStorageSync(FAVORITES_STORAGE_KEY);
    if (!Array.isArray(stored)) {
      return [];
    }
    return stored
      .map(normalizeFavorite)
      .filter((item): item is FavoriteDish => Boolean(item))
      .sort((first, second) => second.savedAt - first.savedAt);
  } catch (error) {
    console.warn("读取本地收藏失败", error);
    return [];
  }
}

function writeFavorites(favorites: FavoriteDish[]): boolean {
  try {
    wx.setStorageSync(FAVORITES_STORAGE_KEY, favorites);
    return true;
  } catch (error) {
    console.warn("保存本地收藏失败", error);
    return false;
  }
}

export const favoriteService = {
  isFavorite(dishId: string): boolean {
    return readFavorites().some((item) => item.dishId === dishId);
  },

  addFavorite(dish: DishRecordSnapshot): boolean {
    const now = Date.now();
    const favorites = readFavorites().filter((item) => item.dishId !== dish.dishId);
    return writeFavorites([{ ...dish, savedAt: now }, ...favorites]);
  },

  removeFavorite(dishId: string): boolean {
    return writeFavorites(readFavorites().filter((item) => item.dishId !== dishId));
  },

  getFavorites(): FavoriteDish[] {
    return readFavorites();
  },

  getFavoriteCount(): number {
    return readFavorites().length;
  },
};
