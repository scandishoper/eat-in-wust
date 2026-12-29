import { commentShare } from '../../utils/comment-share';
import {
  Dish,
  DishComment,
  DishRating,
  Floor,
  PageStatus,
  Stall,
} from "../../data/models";
import {
  deleteMyComment,
  getDishesByIds,
  getFloorsByIds,
  getMyComments,
  getMyRatings,
  getPersonalEvaluationsRefreshToken,
  getStallsByIds,
} from "../../services/food-data-service";

type EvaluationTab = "all" | "ratings" | "comments";

interface EvaluationCommentView extends DishComment {
  timeLabel: string;
  ratingStars: string;
  statusLabel: string;
}

interface DishEvaluationGroup {
  dishId: string;
  dishName: string;
  locationText: string;
  rating: DishRating | null;
  ratingStars: string;
  comments: EvaluationCommentView[];
  commentCount: number;
  latestComment: EvaluationCommentView | null;
  lastActivityAt: number;
  isExpanded: boolean;
  isDishMissing: boolean;
}

const TAB_ITEMS: Array<{ id: EvaluationTab; label: string }> = [
  { id: "all", label: "全部" },
  { id: "ratings", label: "评分" },
  { id: "comments", label: "评论" },
];

let activeEvaluationRequestId = 0;

function toRatingStars(score: number): string {
  const normalized = Math.max(0, Math.min(5, Math.round(score)));
  return `${"★".repeat(normalized)}${"☆".repeat(5 - normalized)}`;
}

function formatTime(timestamp: number): string {
  const time = Number(timestamp);
  if (!Number.isFinite(time) || time <= 0) return "刚刚";
  const diff = Math.max(0, Date.now() - time);
  if (diff < 60 * 60 * 1000) return "刚刚";
  if (diff < 24 * 60 * 60 * 1000) return `${Math.floor(diff / (60 * 60 * 1000))} 小时前`;
  const date = new Date(time);
  return `${date.getMonth() + 1}月${date.getDate()}日`;
}

function toCommentView(comment: DishComment): EvaluationCommentView {
  const statusLabel = comment.status === "pending"
    ? "审核中"
    : comment.status === "rejected"
      ? "未通过审核"
      : "";
  return {
    ...comment,
    timeLabel: formatTime(comment.createdAt),
    ratingStars: toRatingStars(comment.ratingSnapshot),
    statusLabel,
  };
}

function toLocationText(dish: Dish | undefined, stalls: Map<string, Stall>, floors: Map<string, Floor>): string {
  if (!dish) return "菜品资料待补充";
  const stall = stalls.get(dish.stallId);
  const stallName = stall?.name || "窗口待补充";
  if (stall?.address?.trim()) {
    return `${stall.address.trim()} · ${stallName}`;
  }
  const floor = floors.get(dish.floorId);
  const floorName = floor?.name || (floor?.level ? `${floor.level}F` : "楼层待补充");
  return `${stallName} · ${floorName}`;
}

function buildGroups(
  ratings: DishRating[],
  comments: DishComment[],
  dishes: Dish[],
  stalls: Stall[],
  floors: Floor[],
): DishEvaluationGroup[] {
  const dishMap = new Map(dishes.map((dish) => [dish.id, dish]));
  const stallMap = new Map(stalls.map((stall) => [stall.id, stall]));
  const floorMap = new Map(floors.map((floor) => [floor.id, floor]));
  const ratingByDish = new Map(ratings.map((rating) => [rating.dishId, rating]));
  const commentsByDish = new Map<string, EvaluationCommentView[]>();
  comments.forEach((comment) => {
    const current = commentsByDish.get(comment.dishId) || [];
    current.push(toCommentView(comment));
    commentsByDish.set(comment.dishId, current);
  });

  const dishIds = Array.from(new Set([...ratingByDish.keys(), ...commentsByDish.keys()]));
  return dishIds
    .map((dishId) => {
      const rating = ratingByDish.get(dishId) || null;
      const dishComments = (commentsByDish.get(dishId) || [])
        .sort((left, right) => right.createdAt - left.createdAt);
      const dish = dishMap.get(dishId);
      const latestComment = dishComments[0] || null;
      return {
        dishId,
        dishName: dish?.name || "菜品信息待补充",
        locationText: toLocationText(dish, stallMap, floorMap),
        rating,
        ratingStars: rating ? toRatingStars(rating.score) : "",
        comments: dishComments,
        commentCount: dishComments.length,
        latestComment,
        lastActivityAt: Math.max(rating?.updatedAt || 0, latestComment?.createdAt || 0),
        isExpanded: false,
        isDishMissing: !dish,
      };
    })
    .sort((left, right) => right.lastActivityAt - left.lastActivityAt);
}

function filterGroups(groups: DishEvaluationGroup[], tab: EvaluationTab): DishEvaluationGroup[] {
  if (tab === "comments") return groups.filter((group) => group.commentCount > 0);
  if (tab === "ratings") return groups.filter((group) => Boolean(group.rating));
  return groups;
}

Page({
  onShareAppMessage(event:any) { return commentShare(event) || {title:'吃在武科',path:'/pages/main-tabs/main-tabs?tab=0',imageUrl:'/images/demo-meal.png'}; },
  onTextInteraction() {},
  data: {
    status: "loading" as PageStatus,
    errorMessage: "",
    activeTab: "all" as EvaluationTab,
    tabs: TAB_ITEMS,
    groups: [] as DishEvaluationGroup[],
    visibleGroups: [] as DishEvaluationGroup[],
    ratingCount: 0,
    commentCount: 0,
    deletingCommentId: "",
    hasLoaded: false,
    loadedRefreshToken: 0,
    isRefreshing: false,
  },

  onShow() {
    const latestRefreshToken = getPersonalEvaluationsRefreshToken();
    if (!this.data.hasLoaded) {
      this.loadEvaluations();
      return;
    }
    if (latestRefreshToken !== this.data.loadedRefreshToken) {
      this.loadEvaluations({ preserveContent: true });
    }
  },

  async onPullDownRefresh() {
    try {
      await this.loadEvaluations({ preserveContent: true });
    } finally {
      wx.stopPullDownRefresh();
    }
  },

  async loadEvaluations(options: { preserveContent?: boolean } = {}) {
    const requestId = activeEvaluationRequestId + 1;
    activeEvaluationRequestId = requestId;
    const refreshToken = getPersonalEvaluationsRefreshToken();
    const preserveContent = Boolean(options.preserveContent && this.data.hasLoaded);
    if (preserveContent) {
      this.setData({ isRefreshing: true, errorMessage: "" });
    } else {
      this.setData({
        status: "loading",
        errorMessage: "",
        groups: [],
        visibleGroups: [],
        isRefreshing: false,
      });
    }
    try {
      const [ratings, comments] = await Promise.all([getMyRatings(), getMyComments()]);
      const dishIds = Array.from(new Set([
        ...ratings.map((rating) => rating.dishId),
        ...comments.map((comment) => comment.dishId),
      ])).filter(Boolean);
      const dishes = await getDishesByIds(dishIds);
      const [stalls, floors] = await Promise.all([
        getStallsByIds(dishes.map((dish) => dish.stallId)),
        getFloorsByIds(dishes.map((dish) => dish.floorId)),
      ]);
      const groups = buildGroups(ratings, comments, dishes, stalls, floors);
      if (requestId !== activeEvaluationRequestId) return;
      this.setData({
        status: groups.length ? "normal" : "empty",
        groups,
        ratingCount: ratings.length,
        commentCount: comments.length,
        visibleGroups: filterGroups(groups, this.data.activeTab),
        hasLoaded: true,
        loadedRefreshToken: refreshToken,
        isRefreshing: false,
      });
    } catch (error) {
      console.error("加载我的评价失败", error);
      if (requestId !== activeEvaluationRequestId) return;
      if (preserveContent) {
        // 保留已看到的内容，避免从详情返回时因临时网络异常出现空白页。
        this.setData({ isRefreshing: false });
        return;
      }
      this.setData({ status: "error", errorMessage: "我的评分或评论暂时无法加载", isRefreshing: false });
    }
  },

  onChangeTab(event: { currentTarget: { dataset: { tab?: EvaluationTab } } }) {
    const tab = event.currentTarget.dataset.tab;
    if (!tab || tab === this.data.activeTab) return;
    this.setData({ activeTab: tab, visibleGroups: filterGroups(this.data.groups, tab) });
  },

  onToggleComments(event: { currentTarget: { dataset: { dishId?: string } } }) {
    const dishId = event.currentTarget.dataset.dishId;
    if (!dishId) return;
    const groups = this.data.groups.map((group) => (
      group.dishId === dishId ? { ...group, isExpanded: !group.isExpanded } : group
    ));
    this.setData({ groups, visibleGroups: filterGroups(groups, this.data.activeTab) });
  },

  onOpenDish(event: { currentTarget: { dataset: { dishId?: string; isDishMissing?: boolean } } }) {
    const { dishId, isDishMissing } = event.currentTarget.dataset;
    if (!dishId || isDishMissing) {
      wx.showToast({ title: "这道菜的资料暂未补齐", icon: "none" });
      return;
    }
    wx.navigateTo({ url: `/pages/dish-detail/dish-detail?dishId=${encodeURIComponent(dishId)}` });
  },

  onOpenRating(event: { currentTarget: { dataset: { dishId?: string; isDishMissing?: boolean } } }) {
    const { dishId, isDishMissing } = event.currentTarget.dataset;
    if (!dishId || isDishMissing) return;
    wx.navigateTo({ url: `/pages/dish-detail/dish-detail?dishId=${encodeURIComponent(dishId)}&intent=rating` });
  },

  onOpenComment(event: { currentTarget: { dataset: { dishId?: string; isDishMissing?: boolean } } }) {
    const { dishId, isDishMissing } = event.currentTarget.dataset;
    if (!dishId || isDishMissing) return;
    wx.navigateTo({ url: `/pages/dish-detail/dish-detail?dishId=${encodeURIComponent(dishId)}&intent=comment` });
  },

  onDeleteComment(event: { currentTarget: { dataset: { commentId?: string } } }) {
    const commentId = event.currentTarget.dataset.commentId;
    if (!commentId || this.data.deletingCommentId) return;
    wx.showModal({
      title: "删除这条评论？",
      content: "删除评论不会影响你对这道菜的评分。",
      confirmText: "删除",
      confirmColor: "#176345",
      success: async (response) => {
        if (!response.confirm) return;
        this.setData({ deletingCommentId: commentId });
        try {
          const deleted = await deleteMyComment(commentId);
          if (!deleted) {
            wx.showToast({ title: "评论已删除或不可操作", icon: "none" });
            return;
          }
          wx.showToast({ title: "评论已删除", icon: "success" });
          this.loadEvaluations({ preserveContent: true });
        } catch (error) {
          console.error("删除我的评论失败", error);
          wx.showToast({ title: "删除评论失败，请重试", icon: "none" });
        } finally {
          this.setData({ deletingCommentId: "" });
        }
      },
    });
  },

  onRetry() {
    this.loadEvaluations();
  },
});
