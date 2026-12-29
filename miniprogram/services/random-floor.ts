import { DishFeedItem, RandomDishOptions } from "../data/models";
import { DishBrowseCategoryId, matchesDishBrowseCategory } from "../data/dish-classification";

/** 楼层模式使用完整目录，全部条件先求交集，再随机；不会循环抽取直到碰到目标楼层。 */
export function pickRandomFloorDish(dishes: DishFeedItem[], options: RandomDishOptions, random = Math.random): DishFeedItem | undefined {
  const categories = options.browseCategories?.length ? options.browseCategories : (options.browseCategory || "").split(",").filter(Boolean);
  const eligible = dishes.filter((dish) => {
    if (!options.canteenId || dish.canteenId !== options.canteenId || dish.floorId !== options.floorId) return false;
    if (categories.length && !categories.includes("all") && !categories.some((category) => matchesDishBrowseCategory(dish, category as DishBrowseCategoryId))) return false;
    const budget = options.budgetId;
    if (budget && budget !== "all") {
      if (["50g", "两", "斤"].includes(dish.unit)) return false;
      if (budget === "under-10" && dish.price > 10) return false;
      if (budget === "10-20" && (dish.price <= 10 || dish.price > 20)) return false;
      if (budget === "over-20" && dish.price <= 20) return false;
    }
    return true;
  });
  const alternatives = eligible.filter((dish) => dish.id !== options.excludeDishId);
  const candidates = alternatives.length ? alternatives : eligible;
  return candidates[Math.floor(random() * candidates.length)];
}
