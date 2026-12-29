import {
  STALL_PRIMARY_CATEGORY_LABELS,
  StallPrimaryCategory,
} from "../../data/models";

declare const Component: (options: Record<string, unknown>) => void;

export interface StallCardData {
  id: string;
  name: string;
  image?: string;
  primaryCategory?: StallPrimaryCategory;
  floorName?: string;
  address?: string;
  rating?: number | null;
  ratingCount?: number | null;
  reviewCount?: number | null;
  tags?: string[];
}

interface StallCardViewData {
  hasImage: boolean;
  nameLabel: string;
  categoryLabel: string;
  floorLabel: string;
  ratingLabel: string;
  hasRating: boolean;
  tags: string[];
}

interface StallCardInstance {
  data: StallCardViewData & { stall: Partial<StallCardData> };
  setData(data: StallCardViewData): void;
  triggerEvent(name: string, detail: Record<string, unknown>): void;
}

function normalizeCategory(value: unknown): StallPrimaryCategory {
  return value === "rice"
    || value === "noodles"
    || value === "snack"
    || value === "dessert"
    || value === "drink"
    || value === "other"
    ? value
    : "other";
}

function createViewData(stall: Partial<StallCardData> = {}): StallCardViewData {
  const rating = typeof stall.rating === "number" && stall.rating > 0 ? stall.rating : null;
  const ratingCount = typeof stall.ratingCount === "number" && stall.ratingCount > 0
    ? Math.floor(stall.ratingCount)
    : (typeof stall.reviewCount === "number" && stall.reviewCount > 0
    ? Math.floor(stall.reviewCount)
    : 0);
  const category = normalizeCategory(stall.primaryCategory);

  return {
    hasImage: Boolean(stall.image),
    nameLabel: stall.name || "未命名窗口",
    categoryLabel: STALL_PRIMARY_CATEGORY_LABELS[category],
    floorLabel: stall.address?.trim() || stall.floorName || "楼层待补充",
    ratingLabel: rating
      ? `${rating.toFixed(1)}${ratingCount ? ` · ${ratingCount} 人评分` : ""}`
      : "暂无评价",
    hasRating: Boolean(rating),
    tags: Array.isArray(stall.tags) ? stall.tags.filter(Boolean).slice(0, 2) : [],
  };
}

Component({
  properties: {
    stall: {
      type: Object,
      value: {},
    },
  },

  data: createViewData(),

  observers: {
    stall(this: StallCardInstance, stall: Partial<StallCardData>) {
      this.setData(createViewData(stall));
    },
  },

  methods: {
    onTapCard(this: StallCardInstance) {
      this.triggerEvent("tap", {
        id: this.data.stall.id,
        stall: this.data.stall,
      });
    },
  },
});
