import { Canteen, Dish, Floor, PageStatus, Stall } from "../../data/models";
import {
  getCanteenById,
  getDishesByCanteen,
  getFloorById,
  getFloorsByCanteen,
  getStallsByCanteen,
} from "../../services/food-data-service";

type CanteenDishFilterId = "all" | "value" | "spicy" | "light" | "noodles";

interface CanteenDishFilter {
  id: CanteenDishFilterId;
  label: string;
  isSelected: boolean;
}

interface CanteenDish extends Dish {
  stallName: string;
  locationText: string;
  reasonText: string;
}

const CANTEEN_DISH_FILTERS: Array<Pick<CanteenDishFilter, "id" | "label">> = [
  { id: "all", label: "全部" },
  { id: "value", label: "15 元以内" },
  { id: "spicy", label: "想吃辣" },
  { id: "light", label: "清淡" },
  { id: "noodles", label: "面食" },
];

function buildDishFilters(selectedFilterId: CanteenDishFilterId): CanteenDishFilter[] {
  return CANTEEN_DISH_FILTERS.map((item) => ({
    ...item,
    isSelected: item.id === selectedFilterId,
  }));
}

function buildLocationText(canteen: Canteen, floor?: Floor, stall?: Stall): string {
  if (stall?.address?.trim()) {
    return `${stall.address.trim()} · ${stall.name}`;
  }
  const floorText = floor ? `${floor.level}F` : "楼层待补充";
  const stallText = stall?.name || "窗口待补充";
  return `${canteen.shortName} · ${floorText} · ${stallText}`;
}

function buildReasonText(dish: Dish): string {
  if (dish.tags.includes("招牌")) {
    return "档口招牌";
  }

  if (dish.tags.includes("推荐")) {
    return "推荐菜";
  }

  if (dish.price <= 10) {
    return "10 元以内";
  }

  if (dish.tags.some((tag) => tag.includes("辣"))) {
    return "想吃辣可以选";
  }

  if (dish.tags.some((tag) => ["清爽", "轻盈", "蔬食"].includes(tag))) {
    return "适合吃清淡一点";
  }

  return "";
}

function toCanteenDish(
  dish: Dish,
  canteen: Canteen,
  floorById: Map<string, Floor>,
  stallById: Map<string, Stall>,
): CanteenDish {
  const stall = stallById.get(dish.stallId);

  return {
    ...dish,
    stallName: stall?.name || "窗口菜单",
    locationText: buildLocationText(canteen, floorById.get(dish.floorId), stall),
    reasonText: buildReasonText(dish),
  };
}

function getDishRank(dish: CanteenDish): number {
  if (dish.tags.includes("推荐")) {
    return 0;
  }

  if (dish.tags.includes("招牌")) {
    return 1;
  }

  if (dish.price <= 10) {
    return 2;
  }

  return 3;
}

function orderDishes(dishes: CanteenDish[]): CanteenDish[] {
  return [...dishes].sort((left, right) => getDishRank(left) - getDishRank(right));
}

function matchesDishFilter(dish: CanteenDish, filterId: CanteenDishFilterId): boolean {
  switch (filterId) {
    case "value":
      return dish.price <= 15;
    case "spicy":
      return dish.tags.some((tag) => tag.includes("辣"));
    case "light":
      return dish.tags.some((tag) => ["清爽", "轻盈", "蔬食"].includes(tag));
    case "noodles":
      return dish.category.includes("面") || dish.name.includes("面");
    default:
      return true;
  }
}

function filterDishes(dishes: CanteenDish[], filterId: CanteenDishFilterId): CanteenDish[] {
  return dishes.filter((dish) => matchesDishFilter(dish, filterId));
}

Page({
  data: {
    status: "loading" as PageStatus,
    errorMessage: "",
    canteenId: "",
    sourceFloorId: "",
    canteen: null as Canteen | null,
    dishFilters: buildDishFilters("all"),
    selectedDishFilterId: "all" as CanteenDishFilterId,
    allDishes: [] as CanteenDish[],
    dishes: [] as CanteenDish[],
    dishCount: 0,
  },

  onLoad(options: { canteenId?: string; floorId?: string } = {}) {
    this.loadCanteenData(options.canteenId || "", options.floorId || "");
  },

  async onPullDownRefresh() {
    const selectedFilterId = this.data.selectedDishFilterId;
    try {
      await this.loadCanteenData(this.data.canteenId, this.data.sourceFloorId);
      if (selectedFilterId !== "all" && this.data.status !== "error") {
        const dishes = filterDishes(this.data.allDishes, selectedFilterId);
        this.setData({
          selectedDishFilterId: selectedFilterId,
          dishFilters: buildDishFilters(selectedFilterId),
          dishes,
          dishCount: dishes.length,
        });
      }
    } finally {
      wx.stopPullDownRefresh();
    }
  },

  async loadCanteenData(canteenId: string, sourceFloorId = "") {
    this.setData({ status: "loading", errorMessage: "" });

    try {
      const sourceFloor = sourceFloorId ? await getFloorById(sourceFloorId) : undefined;

      if (sourceFloorId && !sourceFloor) {
        this.setData({
          status: "error",
          errorMessage: "不存在的楼层，请返回重新选择。",
          canteenId,
          sourceFloorId,
        });
        return;
      }

      const resolvedCanteenId = canteenId || sourceFloor?.canteenId || "";
      if (!resolvedCanteenId) {
        this.setData({
          status: "error",
          errorMessage: "缺少食堂 ID，无法打开菜单。",
          canteenId: "",
          sourceFloorId,
        });
        return;
      }

      const canteen = await getCanteenById(resolvedCanteenId);
      if (!canteen) {
        this.setData({
          status: "error",
          errorMessage: "不存在的食堂，请返回重新选择。",
          canteenId: resolvedCanteenId,
          sourceFloorId,
        });
        return;
      }

      if (sourceFloor && sourceFloor.canteenId !== canteen.id) {
        this.setData({
          status: "error",
          errorMessage: "这个楼层不属于当前食堂。",
          canteenId: canteen.id,
          sourceFloorId,
        });
        return;
      }

      const [floors, stalls, dishRecords] = await Promise.all([
        getFloorsByCanteen(canteen.id),
        getStallsByCanteen(canteen.id),
        getDishesByCanteen(canteen.id),
      ]);
      const floorById = new Map(floors.map((floor) => [floor.id, floor]));
      const stallById = new Map(stalls.map((stall) => [stall.id, stall]));
      const allDishes = orderDishes(
        dishRecords.map((dish) => toCanteenDish(dish, canteen, floorById, stallById)),
      );
      const selectedDishFilterId: CanteenDishFilterId = "all";
      const dishes = filterDishes(allDishes, selectedDishFilterId);

      this.setData({
        status: dishes.length ? "normal" : "empty",
        errorMessage: dishes.length ? "" : "这个食堂暂时还没有菜品数据。",
        canteenId: canteen.id,
        sourceFloorId,
        canteen,
        dishFilters: buildDishFilters(selectedDishFilterId),
        selectedDishFilterId,
        allDishes,
        dishes,
        dishCount: dishes.length,
      });
    } catch (error) {
      console.error("加载食堂菜单失败", error);
      this.setData({
        status: "error",
        errorMessage: "食堂菜单加载失败，请检查网络后重试。",
      });
    }
  },

  onRetry() {
    this.loadCanteenData(this.data.canteenId, this.data.sourceFloorId);
  },

  onTapDishFilter(event: MiniProgramTapEvent) {
    const filterId = event.currentTarget.dataset.filterId as CanteenDishFilterId;

    if (!CANTEEN_DISH_FILTERS.some((item) => item.id === filterId)) {
      return;
    }

    const dishes = filterDishes(this.data.allDishes, filterId);
    this.setData({
      selectedDishFilterId: filterId,
      dishFilters: buildDishFilters(filterId),
      dishes,
      dishCount: dishes.length,
    });
  },

  onTapDish(event: MiniProgramTapEvent) {
    const dishId = event.currentTarget.dataset.dishId;

    if (!dishId) {
      return;
    }

    wx.navigateTo({
      url: `/pages/dish-detail/dish-detail?dishId=${encodeURIComponent(dishId)}`,
    });
  },
});
