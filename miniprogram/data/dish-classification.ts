import { Dish } from "./models";

/**
 * 用户浏览时使用的菜品分类。
 *
 * 这不是窗口类别：窗口可同时出售主食、加料、饮品等不同菜品。
 * 因此只读取菜品自身名称和菜单分区 tags，不使用继承自窗口的 Dish.category。
 */
export type DishBrowseCategoryId =
  | "rice"
  | "noodles"
  | "rice-noodles"
  | "snacks"
  | "drinks";

export interface DishBrowseCategoryOption {
  id: DishBrowseCategoryId;
  label: string;
}

export const DISH_BROWSE_CATEGORY_OPTIONS: DishBrowseCategoryOption[] = [
  { id: "rice", label: "米饭" },
  { id: "noodles", label: "面食" },
  { id: "rice-noodles", label: "粉面" },
  { id: "snacks", label: "小吃" },
  { id: "drinks", label: "饮品" },
];

/**
 * 口碑页使用的展示分类。
 *
 * 口碑只需要稳定、易懂的菜品大类；“面食”和“粉面”在这里统一为“粉面”。
 * 与通用浏览分类分开，避免改变“今天吃什么”等页面现有的筛选协议。
 */
export type DishReputationCategoryId = "rice" | "noodles" | "snacks" | "drinks";

export interface DishReputationCategoryOption {
  id: DishReputationCategoryId;
  label: string;
}

export const DISH_REPUTATION_CATEGORY_OPTIONS: DishReputationCategoryOption[] = [
  { id: "rice", label: "饭" },
  { id: "noodles", label: "粉面" },
  { id: "snacks", label: "小吃" },
  { id: "drinks", label: "饮品" },
];

function includesAny(text: string, keywords: string[]): boolean {
  return keywords.some((keyword) => text.includes(keyword));
}

function getDishText(dish: Pick<Dish, "name" | "tags">): string {
  return `${dish.name} ${dish.tags.join(" ")}`;
}

function matchesRice(dish: Pick<Dish, "name" | "tags">, text: string): boolean {
  return includesAny(text, ["盖饭", "拌饭", "炒饭", "饭/面", "饭/粉", "饭（", "饭套餐"])
    || dish.name.endsWith("饭")
    || dish.tags.some((tag) => /(?:自选套餐|选菜套餐|套餐饭)/.test(tag));
}

function matchesNoodles(dish: Pick<Dish, "name" | "tags">, text: string): boolean {
  const isBakery = /(?:面包|米面包|欧包)/.test(dish.name);
  return !isBakery && includesAny(text, ["面", "意面"]);
}

function matchesRiceNoodles(dish: Pick<Dish, "name" | "tags">, text: string): boolean {
  const isIngredientOnly = /粉条/.test(dish.name);
  return !isIngredientOnly && includesAny(text, [
    "米线",
    "米粉",
    "肠粉",
    "苕粉",
    "土豆粉",
    "炒粉",
    "粉丝",
    "粉/面",
    "粉（",
    "粉",
  ]);
}

function matchesSnacks(dish: Pick<Dish, "name" | "tags">, text: string): boolean {
  return includesAny(text, [
    "小吃",
    "包",
    "饺",
    "馄饨",
    "烧麦",
    "馒头",
    "蛋挞",
    "面包",
    "贝果",
    "欧包",
    "蛋糕",
    "串",
    "卤",
    "豆腐脑",
    "豆花",
    "冰粉",
    "豆皮",
    "饼",
  ]);
}

function matchesDrinks(dish: Pick<Dish, "name" | "tags">, text: string): boolean {
  return includesAny(text, [
    "饮品",
    "果茶",
    "纯茶",
    "奶茶",
    "奶绿",
    "轻乳茶",
    "水果茶",
    "手摇酸奶",
    "豆浆",
    "牛奶",
    "酸梅汤",
    "果汁",
    "咖啡",
    "米酒",
    "绿豆汤",
    "绿豆沙",
    "椰汁",
    "可乐",
    "奶昔",
  ]);
}

/**
 * 一道菜单可同时属于多个浏览分类，例如“鸡蛋炒饭/面/粉”。
 */
export function matchesDishBrowseCategory(
  dish: Pick<Dish, "name" | "tags">,
  categoryId: DishBrowseCategoryId,
): boolean {
  const text = getDishText(dish);

  switch (categoryId) {
    case "rice":
      return matchesRice(dish, text);
    case "noodles":
      return matchesNoodles(dish, text);
    case "rice-noodles":
      return matchesRiceNoodles(dish, text);
    case "snacks":
      return matchesSnacks(dish, text);
    case "drinks":
      return matchesDrinks(dish, text);
    default:
      return false;
  }
}

type ReputationClassificationDish = Pick<Dish, "name" | "tags"> & Partial<Pick<Dish, "category">>;

/**
 * 将菜单原始分区和菜品名称统一为口碑页的大类。
 * 原始 category 可能是“清真 · 面食”“串串 · 小吃”“汤饭”等复合文本，
 * 不能直接拿来生成筛选项；名称和 tags 仍作为缺失/不明确 category 时的兜底。
 */
export function getDishReputationCategory(
  dish: ReputationClassificationDish,
): DishReputationCategoryId | undefined {
  const categoryText = String(dish.category || "").replace(/\s+/g, "");

  if (matchesDrinks(dish, getDishText(dish)) || /饮品|果茶|奶茶|咖啡/.test(categoryText)) {
    return "drinks";
  }

  if (matchesNoodles(dish, getDishText(dish)) || matchesRiceNoodles(dish, getDishText(dish))) {
    return "noodles";
  }

  if (matchesRice(dish, getDishText(dish))) {
    return "rice";
  }

  if (matchesSnacks(dish, getDishText(dish))) {
    return "snacks";
  }

  if (/粉面|面食|米线|米粉|粉丝/.test(categoryText)) {
    return "noodles";
  }

  if (/米饭|盖饭|拌饭|铁板饭|卤味饭|汤饭|套餐|小碗菜|小炒|川味|家常菜/.test(categoryText)) {
    return "rice";
  }

  if (/小吃|串|面点|水饺|馄饨|烘焙|粥|饼|汉堡/.test(categoryText)) {
    return "snacks";
  }

  return undefined;
}
