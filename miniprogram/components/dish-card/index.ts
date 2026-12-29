declare const Component: (options: Record<string, unknown>) => void;

export interface DishCardData {
  id: string;
  name: string;
  image?: string;
  price?: number | null;
  priceText?: string;
  stallName?: string;
  floorName?: string;
  locationText?: string;
  rating?: number | null;
  /** V2 ratings 的评分人数；存在时优先于旧 reviewCount 展示。 */
  ratingCount?: number | null;
  /** 可选的公开评论数量，作为评分信息的次级补充。 */
  commentCount?: number | null;
  reviewCount?: number | null;
  favorite?: boolean;
}

interface DishCardViewData {
  hasImage: boolean;
  nameLabel: string;
  priceLabel: string;
  locationLabel: string;
  ratingLabel: string;
  hasRating: boolean;
  isFavorite: boolean;
  isCompact: boolean;
}

interface DishCardComponentInstance {
  data: DishCardViewData & {
    dish: Partial<DishCardData>;
    variant: string;
  };
  setData(data: DishCardViewData): void;
  triggerEvent(name: string, detail: Record<string, unknown>): void;
}

function createViewData(dish: Partial<DishCardData> = {}, variant = "default"): DishCardViewData {
  const priceText = dish.priceText?.trim();
  const hasRating = typeof dish.rating === "number" && dish.rating > 0;
  const ratingCount = typeof dish.ratingCount === "number" && dish.ratingCount > 0
    ? dish.ratingCount
    : 0;
  const commentCount = typeof dish.commentCount === "number" && dish.commentCount > 0
    ? dish.commentCount
    : 0;
  const reviewCount = typeof dish.reviewCount === "number" && dish.reviewCount > 0
    ? dish.reviewCount
    : 0;
  const locationText = dish.locationText?.trim();
  const locationParts = [dish.stallName, dish.floorName].filter(Boolean);

  return {
    hasImage: Boolean(dish.image),
    nameLabel: dish.name || "未命名菜品",
    priceLabel: priceText || (typeof dish.price === "number" ? `¥${dish.price}` : "价格待定"),
    locationLabel: locationText || (locationParts.length ? locationParts.join(" · ") : "窗口与位置待补充"),
    ratingLabel: hasRating
      ? `${dish.rating!.toFixed(1)}${ratingCount
        ? ` · ${ratingCount} 人评分`
        : (reviewCount ? ` · ${reviewCount} 条评价` : "")}${commentCount ? ` · ${commentCount} 条评论` : ""}`
      : "暂无评价",
    hasRating,
    isFavorite: Boolean(dish.favorite),
    isCompact: variant === "stall",
  };
}

Component({
  properties: {
    dish: {
      type: Object,
      value: {},
    },
    variant: {
      type: String,
      value: "default",
    },
  },

  data: createViewData(),

  observers: {
    "dish, variant"(this: DishCardComponentInstance, dish: Partial<DishCardData>, variant: string) {
      this.setData(createViewData(dish, variant));
    },
  },

  methods: {
    onTapCard(this: DishCardComponentInstance) {
      this.triggerEvent("tap", {
        id: this.data.dish.id,
        dish: this.data.dish,
      });
    },

    onTapFavorite(this: DishCardComponentInstance) {
      this.triggerEvent("favorite", {
        id: this.data.dish.id,
        favorite: !this.data.isFavorite,
      });
    },
  },
});
