import { commentShare } from '../../utils/comment-share';
import { copyText } from "../../services/clipboard";
import { groupRatingBreakdown } from "../../services/rating-breakdown";
import {
  COMMENT_REPORT_REASON_LABELS,
  CommentReportReason,
  Canteen,
  Dish,
  DishComment,
  DishRatingSummary,
  Floor,
  PageStatus,
  STALL_PRIMARY_CATEGORY_LABELS,
  Stall,
  StallRatingSummaryV2,
} from "../../data/models";
import { DishCardData } from "../../components/dish-card/index";
import {
  getCanteenById,
  getCommentsByStall,
  getDiscussionRefreshToken,
  getDishRatingSummariesByStall,
  getDishesByStall,
  getFloorById,
  getMyComments,
  reportComment,
  getStallById,
  getStallRatingSummary,
} from "../../services/food-data-service";
import { formatRating } from "../../utils/rating";
import { formatExperienceTitle } from "../../data/experience-config";

type StallDetailTab = "dishes" | "reviews";

interface StallDishCard extends DishCardData {
  sortOrder?: number;
}

interface StallReviewViewItem extends DishComment {
  dishName: string;
  avatarLabel: string;
  authorTitleLabel: string;
  starsLabel: string;
  timeLabel: string;
  isOwn: boolean;
  canReport: boolean;
}

const EMPTY_RATING_SUMMARY: StallRatingSummaryV2 = {
  stallId: "",
  ratingAverage: null,
  ratingCount: 0,
  ratingBreakdown: [5, 4, 3, 2, 1].map((rating) => ({ rating, count: 0, percentage: 0 })),
};

function showPageShareMenu(): void {
  wx.showShareMenu({
    withShareTicket: false,
    menus: ["shareAppMessage", "shareTimeline"],
  });
}

function getPriceRangeLabel(dishes: Dish[]): string {
  const prices = dishes
    .map((dish) => dish.price)
    .filter((price): price is number => typeof price === "number" && Number.isFinite(price));
  if (!prices.length) return "人均待补充";
  const minPrice = Math.min(...prices);
  const maxPrice = Math.max(...prices);
  return minPrice === maxPrice ? `人均 ¥${minPrice}` : `人均 ¥${minPrice}-${maxPrice}`;
}

function getRatingDescription(rating: number | null): string {
  if (!rating) return "等待第一份评分";
  if (rating >= 4.5) return "非常棒";
  if (rating >= 4) return "值得一试";
  if (rating >= 3) return "评价不错";
  return "评分持续收集中";
}

function getRatingStars(rating: number | null): string {
  const score = rating ? Math.max(0, Math.min(5, Math.round(rating))) : 0;
  return `${"★".repeat(score)}${"☆".repeat(5 - score)}`;
}

function getReviewTimeLabel(timestamp: number): string {
  if (!timestamp) return "刚刚";
  const delta = Date.now() - timestamp;
  const hour = 60 * 60 * 1000;
  const day = 24 * hour;
  if (delta >= 0 && delta < hour) return `${Math.max(1, Math.floor(delta / (60 * 1000)))} 分钟前`;
  if (delta >= 0 && delta < day) return `${Math.floor(delta / hour)} 小时前`;
  if (delta >= 0 && delta < 7 * day) return `${Math.floor(delta / day)} 天前`;
  const date = new Date(timestamp);
  return `${date.getMonth() + 1}月${date.getDate()}日`;
}

function buildDishCards(dishes: Dish[], summaries: DishRatingSummary[]): StallDishCard[] {
  const summaryMap = new Map(summaries.map((item) => [item.dishId, item]));
  return dishes
    .map((dish) => {
      const summary = summaryMap.get(dish.id);
      return {
        id: dish.id,
        name: dish.name,
        image: dish.image,
        price: dish.price,
        priceText: dish.price ? undefined : "价格待定",
        rating: summary?.ratingAverage ?? null,
        ratingCount: summary?.ratingCount ?? 0,
        favorite: false,
        sortOrder: dish.sortOrder,
      };
    })
    .sort((left, right) => (
      (right.rating || 0) - (left.rating || 0)
      || (right.ratingCount || 0) - (left.ratingCount || 0)
      || (left.sortOrder ?? Number.MAX_SAFE_INTEGER) - (right.sortOrder ?? Number.MAX_SAFE_INTEGER)
      || left.name.localeCompare(right.name, "zh-CN")
    ));
}

function buildReviewItems(
  comments: DishComment[],
  dishes: Dish[],
  ownCommentIds: Set<string>,
): StallReviewViewItem[] {
  const dishNameMap = new Map(dishes.map((dish) => [dish.id, dish.name]));
  return comments
    .slice()
    .sort((left, right) => right.createdAt - left.createdAt)
    .map((comment) => ({
      ...comment,
      dishName: dishNameMap.get(comment.dishId) || "菜品信息待补充",
      avatarLabel: ownCommentIds.has(comment.id) ? "我" : (comment.authorLabel || "匿").slice(0, 1),
      authorTitleLabel: typeof comment.authorExperience === "number"
        ? formatExperienceTitle(comment.authorExperience)
        : "",
      starsLabel: "★".repeat(Math.max(0, Math.min(5, comment.ratingSnapshot))),
      timeLabel: getReviewTimeLabel(comment.createdAt),
      isOwn: ownCommentIds.has(comment.id),
      canReport: !ownCommentIds.has(comment.id),
    }));
}

Page({
  onTextInteraction() {},
  onCopyLocation() { copyText([this.data.locationText, this.data.stall?.name].filter(Boolean).join(" · ")); },
  data: {
    status: "loading" as PageStatus,
    errorMessage: "",
    isStallMissing: false,
    stallId: "",
    stall: null as Stall | null,
    floor: null as Floor | null,
    canteen: null as Canteen | null,
    locationText: "位置待补充",
    categoryLabel: "其他",
    priceRangeLabel: "人均待补充",
    openStatusLabel: "营业时间待补充",
    stallInitial: "食",
    activeTab: "dishes" as StallDetailTab,
    dishCards: [] as StallDishCard[],
    reviewsStatus: "loading" as PageStatus,
    reviewsErrorMessage: "",
    ratingSummary: { ...EMPTY_RATING_SUMMARY } as StallRatingSummaryV2,
    displayRatingBreakdown: groupRatingBreakdown([], 0),
    ratingAverageLabel: "",
    ratingDescription: getRatingDescription(null),
    ratingStarsLabel: getRatingStars(null),
    commentCount: 0,
    reviewItems: [] as StallReviewViewItem[],
    reportingCommentId: "",
    discussionRefreshToken: getDiscussionRefreshToken(),
  },

  onLoad(options: { stallId?: string } = {}) {
    showPageShareMenu();
    this.loadStallData(options.stallId || "");
  },
  onShow() {
    const token = getDiscussionRefreshToken();
    if (this.data.status === 'normal' && token !== this.data.discussionRefreshToken) {
      this.setData({ discussionRefreshToken: token });
      this.loadStallReviews(this.data.stallId);
    }
  },

  async onPullDownRefresh() {
    const activeTab = this.data.activeTab;
    try {
      await this.loadStallData(this.data.stallId);
      if (this.data.status === "normal") {
        this.setData({ activeTab });
      }
    } finally {
      wx.stopPullDownRefresh();
    }
  },

  onShareAppMessage(event:any) {
    const comment=commentShare(event); if(comment) return comment;
    const stallId = this.data.stall?.id || this.data.stallId;
    return {
      title: this.data.stall?.name
        ? `来看看「${this.data.stall.name}」窗口｜吃在武科`
        : "吃在武科｜发现武科大校园美食",
      path: stallId
        ? `/pages/stall-detail/stall-detail?stallId=${encodeURIComponent(stallId)}`
        : "/pages/main-tabs/main-tabs?tab=0",
    };
  },

  onShareTimeline() {
    const stallId = this.data.stall?.id || this.data.stallId;
    return {
      title: this.data.stall?.name
        ? `来看看「${this.data.stall.name}」窗口｜吃在武科`
        : "吃在武科｜发现武科大校园美食",
      query: stallId ? `stallId=${encodeURIComponent(stallId)}` : "",
    };
  },

  async loadStallData(stallId: string) {
    this.setData({
      status: "loading",
      errorMessage: "",
      isStallMissing: false,
      stallId,
      activeTab: "dishes",
      dishCards: [],
      reviewItems: [],
      commentCount: 0,
      ratingSummary: { ...EMPTY_RATING_SUMMARY, stallId },
      ratingAverageLabel: "",
      ratingDescription: getRatingDescription(null),
      ratingStarsLabel: getRatingStars(null),
      reviewsStatus: "loading",
      reviewsErrorMessage: "",
    });

    try {
      const stall = stallId ? await getStallById(stallId) : undefined;
      if (!stall) {
        this.setData({
          status: "error",
          isStallMissing: true,
          errorMessage: "没有找到这个窗口，可能已经下线或链接已失效",
        });
        return;
      }

      const [floor, canteen, dishes, dishRatingSummaries] = await Promise.all([
        getFloorById(stall.floorId),
        getCanteenById(stall.canteenId),
        getDishesByStall(stall.id),
        getDishRatingSummariesByStall(stall.id),
      ]);
      if (!floor || !canteen || floor.canteenId !== canteen.id || stall.floorId !== floor.id) {
        this.setData({ status: "error", errorMessage: "窗口关联的食堂或楼层信息不完整" });
        return;
      }

      this.setData({
        status: "normal",
        stall,
        floor,
        canteen,
        locationText: stall.address?.trim() || `黄家湖校区 · ${canteen.name} · ${floor.name}`,
        categoryLabel: STALL_PRIMARY_CATEGORY_LABELS[stall.primaryCategory] || "其他",
        priceRangeLabel: getPriceRangeLabel(dishes),
        openStatusLabel: stall.openTime ? `营业时间 ${stall.openTime}` : "营业时间待补充",
        stallInitial: stall.initial || stall.name.slice(0, 1) || "食",
        dishCards: buildDishCards(dishes, dishRatingSummaries),
      });

      await this.loadStallReviews(stall.id, dishes);
    } catch (error) {
      console.error("load stall detail failed", error);
      this.setData({ status: "error", errorMessage: "窗口数据加载失败，请稍后重试" });
    }
  },

  async loadStallReviews(stallId: string, dishes: Dish[] = []) {
    this.setData({ reviewsStatus: "loading", reviewsErrorMessage: "" });
    try {
      const [ratingSummary, comments, ownComments] = await Promise.all([
        getStallRatingSummary(stallId),
        getCommentsByStall(stallId),
        getMyComments().catch(() => [] as DishComment[]),
      ]);
      const resolvedDishes = dishes.length
        ? dishes
        : this.data.dishCards.map((dish) => ({ id: dish.id, name: dish.name } as Dish));
      const reviewItems = buildReviewItems(
        comments,
        resolvedDishes,
        new Set(ownComments.map((comment) => comment.id)),
      );
      this.setData({
        reviewsStatus: reviewItems.length ? "normal" : "empty",
        ratingSummary,
        displayRatingBreakdown: groupRatingBreakdown(ratingSummary.ratingBreakdown, ratingSummary.ratingCount),
        ratingAverageLabel: formatRating(ratingSummary.ratingAverage),
        ratingDescription: getRatingDescription(ratingSummary.ratingAverage),
        ratingStarsLabel: getRatingStars(ratingSummary.ratingAverage),
        commentCount: reviewItems.length,
        reviewItems,
      });
    } catch (error) {
      console.error("load stall reviews failed", error);
      this.setData({ reviewsStatus: "error", reviewsErrorMessage: "评分评论加载失败，请稍后重试" });
    }
  },

  onRetry() {
    this.loadStallData(this.data.stallId);
  },

  onRetryReviews() {
    this.loadStallReviews(this.data.stallId);
  },

  onChangeTab(event: MiniProgramTapEvent) {
    const tab = event.currentTarget.dataset.tab as StallDetailTab;
    if (tab === "dishes" || tab === "reviews") this.setData({ activeTab: tab });
  },

  onTapDish(event: { detail?: { id?: string } }) {
    const dishId = event.detail?.id;
    if (dishId) wx.navigateTo({ url: `/pages/dish-detail/dish-detail?dishId=${encodeURIComponent(dishId)}` });
  },

  onTapReviewDish(event: MiniProgramTapEvent) {
    const dishId = event.currentTarget.dataset.dishId;
    if (typeof dishId === "string" && dishId) {
      wx.navigateTo({ url: `/pages/dish-detail/dish-detail?dishId=${encodeURIComponent(dishId)}` });
    }
  },

  onTapDishFavorite() {
    wx.showToast({ title: "请在菜品详情页管理收藏", icon: "none" });
  },

  onTapStallFavorite() {
    wx.showToast({ title: "窗口收藏将与个人收藏同步", icon: "none" });
  },

  onWriteReview() {
    wx.showToast({ title: "请先选择一道菜后评分", icon: "none" });
  },

  onReportComment(event: { currentTarget: { dataset: { commentId?: string } } }) {
    const commentId = event.currentTarget.dataset.commentId;
    if (!commentId || this.data.reportingCommentId) return;
    const reasons: CommentReportReason[] = ["spam", "misleading", "inappropriate", "other"];
    wx.showActionSheet({
      itemList: reasons.map((reason) => COMMENT_REPORT_REASON_LABELS[reason]),
      success: (choice) => {
        const reason = reasons[choice.tapIndex];
        if (!reason) return;
        wx.showModal({
          title: "举报这条评论？",
          content: "举报会提交给管理员审核，不会立即隐藏评论。",
          confirmText: "提交举报",
          confirmColor: "#176345",
          success: async (response) => {
            if (!response.confirm) return;
            this.setData({ reportingCommentId: commentId });
            try {
              const result = await reportComment(commentId, reason);
              wx.showToast({
                title: result.alreadyReported ? "你已举报过这条评论" : "举报已提交",
                icon: "none",
              });
            } catch (error) {
              console.error("举报窗口评论失败", error);
              wx.showToast({ title: "举报提交失败，请重试", icon: "none" });
            } finally {
              this.setData({ reportingCommentId: "" });
            }
          },
        });
      },
    });
  },
});
