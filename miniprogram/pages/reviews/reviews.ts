import { emptyFilter, MultiFilter, normalizeFilter } from '../../services/multi-filter';
import {
  Canteen,
  COMMENT_REPORT_REASON_LABELS,
  CommentReportReason,
  PageStatus,
  PublicCommentFeedItem,
} from "../../data/models";
import {
  getCanteens,
  getPublicCommentFeed,
  getDiscussionRefreshToken,
  reportComment,
} from "../../services/food-data-service";
import { formatExperienceTitle } from "../../data/experience-config";

const ALL_CANTEENS_ID = "";
const COMMENT_PAGE_SIZE = 20;
const BACKGROUND_REFRESH_INTERVAL_MS = 2 * 60 * 1000;
const REVIEW_GESTURE_MAX_OFFSET_PX = 12;
const REVIEW_GESTURE_SCROLL_GAIN = 0.95;
const REVIEW_GESTURE_INERTIA = 0.22;
const REVIEW_GESTURE_DISTANCE_SCALE_PX = 760;
const REVIEW_GESTURE_FALLBACK_CARD_DISTANCE_PX = 220;
const REVIEW_GESTURE_FORWARD_PUSH = 1.55;
const REVIEW_GESTURE_REAR_FOLLOW = 0.82;
const REVIEW_GESTURE_MAX_FOLLOW = 0.94;
const REVIEW_GESTURE_MIN_OFFSET_PX = 0.18;
const REVIEW_GESTURE_INFLUENCE_RADIUS_PX = 1200;
const REVIEW_GESTURE_FRAME_MS = 24;
const REVIEW_GESTURE_MIN_RENDER_DELTA_PX = 0.35;
const REVIEW_GESTURE_TAP_THRESHOLD_PX = 8;
const REVIEW_GESTURE_SETTLE_MS = 90;

interface CanteenFilter {
  id: string;
  label: string;
}

interface PublicCommentView extends PublicCommentFeedItem {
  authorInitial: string;
  authorTitleLabel: string;
  timeLabel: string;
  ratingLabel: string;
  priceLabel: string;
}

interface ReviewTouchPoint {
  clientY?: number;
  pageY?: number;
}

interface ReviewTouchEvent {
  currentTarget: { dataset: { commentId?: string; commentIndex?: number | string } };
  touches?: ReviewTouchPoint[];
  changedTouches?: ReviewTouchPoint[];
}

interface ReviewScrollEvent {
  detail: { scrollTop?: number };
}

interface ReviewCardRect {
  top: number;
  height: number;
}

let activeRequestId = 0;
let reviewGestureCommentId = "";
let reviewGestureCommentIndex = -1;
let reviewGestureStartY = 0;
let reviewGestureTouchY = 0;
let reviewGestureMaxDistance = 0;
let reviewGestureLastScrollTop: number | undefined;
let reviewGestureCardCenters: number[] = [];
let reviewGestureCurrentOffsets: number[] = [];
let reviewGesturePendingScrollDelta = 0;
let reviewGestureLastRenderAt = 0;
let reviewGestureSettleTimer: ReturnType<typeof setTimeout> | undefined;
let suppressReviewTapUntil = 0;

function readReviewTouchY(event: ReviewTouchEvent, changed = false): number | undefined {
  const point = (changed ? event.changedTouches : event.touches)?.[0];
  if (!point) return undefined;
  const value = Number(point.clientY ?? point.pageY);
  return Number.isFinite(value) ? value : undefined;
}

function clampReviewGestureOffset(offset: number): number {
  return Math.max(
    -REVIEW_GESTURE_MAX_OFFSET_PX,
    Math.min(REVIEW_GESTURE_MAX_OFFSET_PX, offset),
  );
}

function buildReviewGestureOffsets(
  count: number,
  activeIndex: number,
  touchY: number,
  scrollDelta: number,
  cardCenters: number[],
  previousOffsets: number[],
): number[] {
  return Array.from({ length: count }, (_, index) => {
    if (index === activeIndex) return 0;
    const center = cardCenters[index];
    const distance = Number.isFinite(center)
      ? Math.abs(center - touchY)
      : Math.abs(index - activeIndex) * REVIEW_GESTURE_FALLBACK_CARD_DISTANCE_PX;
    if (distance > REVIEW_GESTURE_INFLUENCE_RADIUS_PX) return 0;
    const distanceFollow = Math.exp(-distance / REVIEW_GESTURE_DISTANCE_SCALE_PX);
    const contentDirection = -Math.sign(scrollDelta);
    const cardDirection = Math.sign(index - activeIndex);
    const isInScrollDirection = cardDirection === contentDirection;
    const follow = Math.min(
      REVIEW_GESTURE_MAX_FOLLOW,
      distanceFollow * (
        isInScrollDirection ? REVIEW_GESTURE_FORWARD_PUSH : REVIEW_GESTURE_REAR_FOLLOW
      ),
    );
    const resistance = 1 - follow;
    const offset = clampReviewGestureOffset(
      (previousOffsets[index] || 0) * REVIEW_GESTURE_INERTIA +
      scrollDelta * resistance * REVIEW_GESTURE_SCROLL_GAIN,
    );
    return Math.abs(offset) < REVIEW_GESTURE_MIN_OFFSET_PX ? 0 : Number(offset.toFixed(2));
  });
}

function emptyReviewGestureOffsets(count: number): number[] {
  return Array.from({ length: count }, () => 0);
}

function formatCommentTime(timestamp: number): string {
  const time = Number(timestamp);
  if (!Number.isFinite(time) || time <= 0) return "刚刚";
  const diff = Math.max(0, Date.now() - time);
  if (diff < 60 * 60 * 1000) return "刚刚";
  if (diff < 24 * 60 * 60 * 1000) return `${Math.floor(diff / (60 * 60 * 1000))} 小时前`;
  if (diff < 7 * 24 * 60 * 60 * 1000) return `${Math.floor(diff / (24 * 60 * 60 * 1000))} 天前`;
  const date = new Date(time);
  const now = new Date();
  return date.getFullYear() === now.getFullYear()
    ? `${date.getMonth() + 1}月${date.getDate()}日`
    : `${date.getFullYear()}年${date.getMonth() + 1}月${date.getDate()}日`;
}

function formatPrice(price: number, unit: string): string {
  const numericPrice = Number(price);
  if (!Number.isFinite(numericPrice) || numericPrice <= 0) return "价格待补充";
  const priceText = Number.isInteger(numericPrice) ? String(numericPrice) : String(numericPrice).replace(/0+$/, "");
  return `¥${priceText}/${unit || "份"}`;
}

function toCommentView(item: PublicCommentFeedItem): PublicCommentView {
  return {
    ...item,
    authorInitial: Array.from(item.authorLabel || "用户")[0] || "用",
    authorTitleLabel: typeof item.authorExperience === "number"
      ? formatExperienceTitle(item.authorExperience)
      : "",
    timeLabel: formatCommentTime(item.createdAt),
    ratingLabel: Number(item.ratingSnapshot || 0).toFixed(1),
    priceLabel: formatPrice(item.dishPrice, item.dishUnit),
  };
}

function buildCanteenFilters(canteens: Canteen[]): CanteenFilter[] {
  return [
    { id: ALL_CANTEENS_ID, label: "全部" },
    ...canteens.map((canteen) => ({ id: canteen.id, label: canteen.shortName || canteen.name })),
  ];
}

/** 最新公开评价流逻辑，由 Main Tab Shell 中的 reviews-tab 组件复用。 */
export const reviewsTabBehavior = Behavior({
  data: {
    multiFilter: emptyFilter(),
    filterSummary: '不限',
    status: "loading" as PageStatus,
    errorMessage: "",
    filtersReady: false,
    canteenFilters: [{ id: ALL_CANTEENS_ID, label: "全部" }] as CanteenFilter[],
    selectedCanteenId: ALL_CANTEENS_ID,
    comments: [] as PublicCommentView[],
    nextCursor: "",
    hasMore: false,
    isLoadingMore: false,
    isPullRefreshing: false,
    reportingCommentId: "",
    lastLoadedAt: 0,
    discussionRefreshToken: getDiscussionRefreshToken(),
    activeReviewId: "",
    activeReviewIndex: -1,
    reviewGestureOffsets: [] as number[],
    isReviewGestureSettling: false,
  },

  lifetimes: {
    attached() {
      this.loadInitialFeed();
    },
    detached() {
      if (reviewGestureSettleTimer) clearTimeout(reviewGestureSettleTimer);
      reviewGestureSettleTimer = undefined;
      reviewGestureCommentId = "";
      reviewGestureCommentIndex = -1;
      reviewGestureCardCenters = [];
      reviewGestureCurrentOffsets = [];
      reviewGesturePendingScrollDelta = 0;
      reviewGestureLastRenderAt = 0;
    },
  },

  pageLifetimes: { show() { this.onTabActivated(); } },
  methods: {
    onApplyMultiFilter(event:{detail:{value:MultiFilter;summary:string}}) {
      this.setData({multiFilter:normalizeFilter(event.detail.value, 'reviews'),filterSummary:event.detail.summary,nextCursor:'',hasMore:false,isLoadingMore:false});
      this.loadFeed();
    },
    onTextInteraction() {},
    onTabActivated() {
      if (!this.data.active) return;
      if (this.data.status === "loading" || this.data.isPullRefreshing) return;
      const token = getDiscussionRefreshToken();
      if (token !== this.data.discussionRefreshToken || !this.data.lastLoadedAt || Date.now() - this.data.lastLoadedAt > BACKGROUND_REFRESH_INTERVAL_MS) {
        this.setData({ discussionRefreshToken: token });
        this.loadFeed({ preserveContent: this.data.comments.length > 0 });
      }
    },

    async loadInitialFeed() {
      const requestId = ++activeRequestId;
      this.setData({ status: "loading", errorMessage: "" });
      try {
        const [canteens, page] = await Promise.all([
          getCanteens(),
          getPublicCommentFeed({ canteenIds: this.data.multiFilter.canteenIds.join(',') || undefined, limit: COMMENT_PAGE_SIZE }),
        ]);
        if (requestId !== activeRequestId) return;
        const comments = page.items.map(toCommentView);
        this.setData({
          status: comments.length ? "normal" : "empty",
          filtersReady: true,
          canteenFilters: buildCanteenFilters(canteens),
          comments,
          reviewGestureOffsets: emptyReviewGestureOffsets(comments.length),
          nextCursor: page.nextCursor || "",
          hasMore: page.hasMore,
          lastLoadedAt: Date.now(),
        });
      } catch (error) {
        if (requestId !== activeRequestId) return;
        console.error("加载公开评价失败", error);
        this.setData({ status: "error", errorMessage: "评价暂时没有加载出来，请稍后重试。" });
      }
    },

    async loadFeed(options: { preserveContent?: boolean } = {}) {
      const requestId = ++activeRequestId;
      const preserveContent = Boolean(options.preserveContent && this.data.comments.length);
      if (!preserveContent) this.setData({ status: "loading", comments: [], errorMessage: "" });
      try {
        const page = await getPublicCommentFeed({
          canteenIds: this.data.multiFilter.canteenIds.join(',') || undefined,
          limit: COMMENT_PAGE_SIZE,
        });
        if (requestId !== activeRequestId) return;
        const comments = page.items.map(toCommentView);
        this.setData({
          status: comments.length ? "normal" : "empty",
          comments,
          reviewGestureOffsets: emptyReviewGestureOffsets(comments.length),
          nextCursor: page.nextCursor || "",
          hasMore: page.hasMore,
          lastLoadedAt: Date.now(),
          errorMessage: "",
        });
      } catch (error) {
        if (requestId !== activeRequestId) return;
        console.error("刷新公开评价失败", error);
        if (preserveContent) {
          wx.showToast({ title: "刷新失败，请稍后重试", icon: "none" });
        } else {
          this.setData({ status: "error", errorMessage: "评价暂时没有加载出来，请稍后重试。" });
        }
      }
    },

    async refreshForPullDown() {
      await this.loadFeed({ preserveContent: this.data.comments.length > 0 });
    },

    async onPullDownRefresh() {
      if (this.data.isPullRefreshing) return;
      this.setData({ isPullRefreshing: true });
      try {
        await this.refreshForPullDown();
      } finally {
        this.setData({ isPullRefreshing: false });
      }
    },

    async onLoadMore() {
      if (!this.data.hasMore || !this.data.nextCursor || this.data.isLoadingMore) return;
      const requestId = activeRequestId;
      this.setData({ isLoadingMore: true });
      try {
        const page = await getPublicCommentFeed({
          canteenIds: this.data.multiFilter.canteenIds.join(',') || undefined,
          cursor: this.data.nextCursor,
          limit: COMMENT_PAGE_SIZE,
        });
        if (requestId !== activeRequestId) return;
        const knownIds = new Set(this.data.comments.map((item: PublicCommentView) => item.id));
        const additions = page.items.filter((item) => !knownIds.has(item.id)).map(toCommentView);
        this.setData({
          comments: [...this.data.comments, ...additions],
          reviewGestureOffsets: emptyReviewGestureOffsets(this.data.comments.length + additions.length),
          nextCursor: page.nextCursor || "",
          hasMore: page.hasMore,
        });
      } catch (error) {
        console.error("加载更多评价失败", error);
        wx.showToast({ title: "加载失败，请稍后重试", icon: "none" });
      } finally {
        if(requestId===activeRequestId)this.setData({ isLoadingMore: false });
      }
    },

    onChangeCanteen(event: { currentTarget: { dataset: { id?: string } } }) {
      const selectedCanteenId = event.currentTarget.dataset.id || ALL_CANTEENS_ID;
      if (selectedCanteenId === this.data.selectedCanteenId) return;
      if (!this.data.canteenFilters.some((item: CanteenFilter) => item.id === selectedCanteenId)) return;
      this.setData({ selectedCanteenId }, () => this.loadFeed());
    },

    onRetry() {
      if (this.data.filtersReady) this.loadFeed();
      else this.loadInitialFeed();
    },

    onTapComment(event: { currentTarget: { dataset: { dishId?: string } } }) {
      if (Date.now() < suppressReviewTapUntil) return;
      const dishId = event.currentTarget.dataset.dishId;
      if (!dishId) return;
      wx.navigateTo({ url: `/pages/dish-detail/dish-detail?dishId=${encodeURIComponent(dishId)}` });
    },

    onReviewTouchStart(event: ReviewTouchEvent & { target?: { dataset?: { copySelectable?: boolean } } }) {
      if (event.target?.dataset?.copySelectable) return;
      const commentId = event.currentTarget.dataset.commentId;
      const commentIndex = Number(event.currentTarget.dataset.commentIndex);
      const startY = readReviewTouchY(event);
      if (
        !commentId ||
        startY === undefined ||
        !Number.isInteger(commentIndex) ||
        commentIndex < 0 ||
        commentIndex >= this.data.comments.length
      ) return;
      if (reviewGestureSettleTimer) clearTimeout(reviewGestureSettleTimer);
      reviewGestureSettleTimer = undefined;
      reviewGestureCommentId = commentId;
      reviewGestureCommentIndex = commentIndex;
      reviewGestureStartY = startY;
      reviewGestureTouchY = startY;
      reviewGestureMaxDistance = 0;
      reviewGestureCurrentOffsets = emptyReviewGestureOffsets(this.data.comments.length);
      reviewGesturePendingScrollDelta = 0;
      reviewGestureLastRenderAt = 0;
      this.createSelectorQuery()
        .selectAll(".review-card")
        .boundingClientRect((rects: ReviewCardRect[]) => {
          reviewGestureCardCenters = (rects || []).map((rect) => rect.top + rect.height / 2);
        })
        .exec();
      this.setData({
        activeReviewId: commentId,
        activeReviewIndex: commentIndex,
        reviewGestureOffsets: emptyReviewGestureOffsets(this.data.comments.length),
        isReviewGestureSettling: false,
      });
    },

    onReviewTouchMove(event: ReviewTouchEvent) {
      const commentId = event.currentTarget.dataset.commentId;
      const currentY = readReviewTouchY(event);
      if (!commentId || commentId !== reviewGestureCommentId || currentY === undefined) return;
      const distance = currentY - reviewGestureStartY;
      reviewGestureTouchY = currentY;
      reviewGestureMaxDistance = Math.max(reviewGestureMaxDistance, Math.abs(distance));
    },

    onReviewsScroll(event: ReviewScrollEvent) {
      const scrollTop = Number(event.detail.scrollTop);
      if (!Number.isFinite(scrollTop)) return;
      const previousScrollTop = reviewGestureLastScrollTop;
      reviewGestureLastScrollTop = scrollTop;
      if (
        previousScrollTop === undefined ||
        !reviewGestureCommentId ||
        reviewGestureCommentIndex < 0
      ) return;

      const scrollDelta = scrollTop - previousScrollTop;
      if (Math.abs(scrollDelta) < 0.1) return;
      reviewGestureCardCenters = reviewGestureCardCenters.map((center) => center - scrollDelta);
      reviewGesturePendingScrollDelta += scrollDelta;
      const now = Date.now();
      if (now - reviewGestureLastRenderAt < REVIEW_GESTURE_FRAME_MS) return;
      const elapsedMs = reviewGestureLastRenderAt
        ? Math.max(REVIEW_GESTURE_FRAME_MS, now - reviewGestureLastRenderAt)
        : REVIEW_GESTURE_FRAME_MS;
      const frameScrollDelta = reviewGesturePendingScrollDelta * REVIEW_GESTURE_FRAME_MS / elapsedMs;
      const offsets = buildReviewGestureOffsets(
        this.data.comments.length,
        reviewGestureCommentIndex,
        reviewGestureTouchY,
        frameScrollDelta,
        reviewGestureCardCenters,
        reviewGestureCurrentOffsets,
      );
      reviewGestureCurrentOffsets = offsets;
      reviewGesturePendingScrollDelta = 0;
      reviewGestureLastRenderAt = now;
      const updates: Record<string, number> = {};
      offsets.forEach((offset, index) => {
        if (Math.abs(offset - (this.data.reviewGestureOffsets[index] || 0)) >= REVIEW_GESTURE_MIN_RENDER_DELTA_PX) {
          updates[`reviewGestureOffsets[${index}]`] = offset;
        }
      });
      if (Object.keys(updates).length) this.setData(updates);
    },

    settleReviewGesture(event: ReviewTouchEvent) {
      const commentId = event.currentTarget.dataset.commentId;
      if (!commentId || commentId !== reviewGestureCommentId) return;
      if (reviewGestureMaxDistance >= REVIEW_GESTURE_TAP_THRESHOLD_PX) {
        suppressReviewTapUntil = Date.now() + REVIEW_GESTURE_SETTLE_MS + 80;
      }
      this.setData({
        reviewGestureOffsets: emptyReviewGestureOffsets(this.data.comments.length),
        isReviewGestureSettling: true,
      });
      reviewGestureCommentId = "";
      reviewGestureCommentIndex = -1;
      reviewGestureCardCenters = [];
      reviewGestureCurrentOffsets = [];
      reviewGesturePendingScrollDelta = 0;
      reviewGestureLastRenderAt = 0;
      reviewGestureSettleTimer = setTimeout(() => {
        this.setData({
          activeReviewId: "",
          activeReviewIndex: -1,
          isReviewGestureSettling: false,
        });
        reviewGestureSettleTimer = undefined;
      }, REVIEW_GESTURE_SETTLE_MS);
    },

    onReviewTouchEnd(event: ReviewTouchEvent) {
      this.settleReviewGesture(event);
    },

    onReviewTouchCancel(event: ReviewTouchEvent) {
      this.settleReviewGesture(event);
    },

    onPreviewImage(event: { currentTarget: { dataset: { commentId?: string; src?: string } } }) {
      if (Date.now() < suppressReviewTapUntil) return;
      const { commentId, src } = event.currentTarget.dataset;
      const comment = this.data.comments.find((item: PublicCommentView) => item.id === commentId);
      if (!comment || !src) return;
      const urls = comment.imageDisplayUrls?.length ? comment.imageDisplayUrls : comment.images;
      wx.previewImage({ current: src, urls });
    },

    onReportComment(event: { currentTarget: { dataset: { commentId?: string } } }) {
      if (Date.now() < suppressReviewTapUntil) return;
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
                console.error("举报评论失败", error);
                wx.showToast({ title: "举报提交失败，请重试", icon: "none" });
              } finally {
                this.setData({ reportingCommentId: "" });
              }
            },
          });
        },
      });
    },

    // 横向筛选条消费自己的 touchmove，避免外层 Tab 容器抢走该手势。
    onLockTabSwipeMove() {},
  },
});
