import { commentShare } from '../../utils/comment-share';
import { copyText } from "../../services/clipboard";
import { getMealRecord, saveCommentAsMeal, createMealRecord } from '../../services/food-data-service';
import { apiDownloadMealPhoto } from '../../services/api-client';
import { observePrivateMealReset, privateMealEpoch } from '../../services/private-meal-session';
import { verdictLabels, mealRequestKey, mealTimeParts } from '../../utils/meal-view';
import { readMealDraft, saveMealDraft, clearMealDraft } from '../../services/meal-record-state';
import { ApiClientError } from "../../services/api-client";
import {
  COMMENT_REPORT_REASON_LABELS,
  CommentReportReason,
  DishComment,
  DishDetailData,
  DishRating,
  DishRatingSummary,
  PageStatus,
  MealVerdict,
} from "../../data/models";
import {
  createComment,
  deleteMyComment,
  getCommentsByDish,
  getDiscussionRefreshToken,
  getDishDetail,
  getDishRatingState,
  getMyComments,
  reportComment,
  removeRating,
  setRating,
  updateRating,
  FoodDataError,
} from "../../services/food-data-service";
import { compressAndUploadCommentImage, PendingMedia } from '../../services/media-service';
import { createDishRecordSnapshot } from "../../data/personal-records";
import { formatExperienceTitle } from "../../data/experience-config";
import { favoriteService } from "../../services/favorite-service";
import { recentViewService } from "../../services/recent-view-service";
import { formatRating } from "../../utils/rating";

interface DishCommentView extends DishComment {
  avatarLabel: string;
  displayAuthorLabel: string;
  authorTitleLabel: string;
  timeLabel: string;
  ratingStars: string;
  statusLabel: string;
  isOwn: boolean;
  canDelete: boolean;
  canReport: boolean;
  animationStyle: string;
}

interface FeedbackLoadResult {
  /** 小程序 setData 不接受 undefined；未评分使用明确的空值语义。 */
  myRating: DishRating | null;
  ratingSummary: DishRatingSummary;
  ratingAverageLabel: string;
  comments: DishCommentView[];
  feedbackErrorMessage: string;
}

type FeedbackIntent = "" | "rating" | "comment";

const EMPTY_RATING_SUMMARY: DishRatingSummary = {
  dishId: "",
  ratingAverage: null,
  ratingCount: 0,
};

/** 导入菜单时生成的资料说明，不属于用户浏览菜品时需要的信息。 */
const IMPORTED_MENU_DISCLAIMER = /^价格来自.+菜单整理，营业时间待确认。?$/;

let activeDishRequestId = 0;

function showPageShareMenu(): void {
  wx.showShareMenu({
    withShareTicket: false,
    menus: ["shareAppMessage", "shareTimeline"],
  });
}

function hideImportedMenuDisclaimer(dish: DishDetailData): DishDetailData {
  return IMPORTED_MENU_DISCLAIMER.test(dish.description.trim())
    ? { ...dish, description: "" }
    : dish;
}

function formatReviewTime(timestamp: number): string {
  const date = new Date(timestamp);
  if (Number.isNaN(date.getTime())) return "刚刚";

  const diff = Math.max(0, Date.now() - timestamp);
  if (diff < 60 * 60 * 1000) return "刚刚";
  if (diff < 24 * 60 * 60 * 1000) return `${Math.floor(diff / (60 * 60 * 1000))} 小时前`;
  return `${date.getMonth() + 1}月${date.getDate()}日`;
}

function toRatingStars(score: number): string {
  const normalizedScore = Math.max(0, Math.min(5, Math.round(score)));
  return `${"★".repeat(normalizedScore)}${"☆".repeat(5 - normalizedScore)}`;
}

function toCommentView(comment: DishComment, index: number, isOwn: boolean): DishCommentView {
  const isPending = comment.status === "pending";
  const authorLabel = isOwn ? "我" : (comment.authorLabel || "匿名同学");
  return {
    ...comment,
    avatarLabel: isOwn ? "我" : authorLabel.slice(0, 1),
    displayAuthorLabel: authorLabel,
    authorTitleLabel: typeof comment.authorExperience === "number"
      ? formatExperienceTitle(comment.authorExperience)
      : "",
    timeLabel: formatReviewTime(comment.createdAt),
    ratingStars: toRatingStars(comment.ratingSnapshot),
    statusLabel: isPending && isOwn ? "审核中" : "",
    isOwn,
    canDelete: isOwn,
    canReport: !isOwn,
    animationStyle: `animation-delay: ${Math.min(index, 5) * 45}ms;`,
  };
}

function mergeComments(
  publicComments: DishComment[],
  ownComments: DishComment[],
  dishId: string,
): DishCommentView[] {
  const merged = new Map<string, { comment: DishComment; isOwn: boolean }>();
  publicComments.forEach((comment) => merged.set(comment.id, { comment, isOwn: false }));
  ownComments
    .filter((comment) => comment.dishId === dishId && comment.status !== "deleted" && comment.status !== "rejected")
    .forEach((comment) => merged.set(comment.id, { comment, isOwn: true }));

  return Array.from(merged.values())
    .sort((left, right) => right.comment.createdAt - left.comment.createdAt)
    .map((item, index) => toCommentView(item.comment, index, item.isOwn));
}

async function loadFeedback(dishId: string): Promise<FeedbackLoadResult> {
  const errors: string[] = [];
  const [ratingState, publicComments, ownComments] = await Promise.all([
    getDishRatingState(dishId).catch(() => {
      errors.push("评分");
      return { dishId, averageScore: null, ratingCount: 0, currentUserRating: null };
    }),
    getCommentsByDish(dishId).catch(() => {
      errors.push("评论");
      return [] as DishComment[];
    }),
    getMyComments().catch(() => {
      errors.push("我的评论");
      return [] as DishComment[];
    }),
  ]);

  return {
    myRating: ratingState.currentUserRating,
    ratingSummary: {
      dishId: ratingState.dishId,
      ratingAverage: ratingState.averageScore,
      ratingCount: ratingState.ratingCount,
    },
    ratingAverageLabel: formatRating(ratingState.averageScore),
    comments: mergeComments(publicComments, ownComments, dishId),
    feedbackErrorMessage: errors.length ? "部分评分或评论暂时无法加载" : "",
  };
}

Page({
  onTextInteraction() {},
  onCopyLocation() { copyText(this.data.detail?.locationText || ""); },
  data: {
    status: "loading" as PageStatus,
    errorMessage: "",
    dishId: "",
    detail: null as DishDetailData | null,
    ratingSummary: { ...EMPTY_RATING_SUMMARY } as DishRatingSummary,
    ratingAverageLabel: "",
    comments: [] as DishCommentView[],
    myRating: null as DishRating | null,
    isFeedbackLoading: false,
    feedbackErrorMessage: "",
    selectedRating: 0,
    isRatingPanelOpen: false,
    isCommentComposerOpen: false,
    continueCommentAfterRating: false,
    commentContent: "",
    commentMedia: [] as PendingMedia[],
    mealRecordId:'',mealVerdictLabel:'',
    saveToMeal:false,mealDate:'',mealTime:'',mealToday:'',mealVerdict:null as MealVerdict|null,pendingMealCommentId:'',pendingMealRating:false,mealImportBusy:false,
    isSavingRating: false,
    isSavingComment: false,
    deletingCommentId: "",
    reportingCommentId: "",
    discussionRefreshToken: getDiscussionRefreshToken(),
    isFavorite: false,
    feedbackIntent: "" as FeedbackIntent,
  },

  onLoad(options: { dishId?: string; intent?: FeedbackIntent; mealRecordId?:string } = {}) {
    this._mealOff=observePrivateMealReset(()=>{this._commentRequestKey='';this._mealImportKey='';this.setData({mealRecordId:'',mealVerdictLabel:'',commentContent:'',commentMedia:[],isCommentComposerOpen:false,saveToMeal:false,pendingMealCommentId:'',pendingMealRating:false,mealVerdict:null});});
    const parts=mealTimeParts(new Date().toISOString());this.setData({mealDate:parts.date,mealTime:parts.time,mealToday:parts.date});
    showPageShareMenu();
    const intent: FeedbackIntent = options.intent === "rating" || options.intent === "comment"
      ? options.intent
      : "";
    this.loadDishData(options.dishId || "", intent).then(async()=>{
      const draft=readMealDraft<any>(`comment-meal:${options.dishId}`);if(draft){this._mealImportKey=draft.key;this.setData(draft.data);}
      if(!options.mealRecordId || this.data.status!=='normal')return;
      try{const meal=await getMealRecord(options.mealRecordId);if(meal.dishId!==this.data.dishId||meal.linkedCommentId)throw Error();const epoch=privateMealEpoch();
        const photos=await Promise.all(meal.photos.map(async photo=>({localPath:await apiDownloadMealPhoto(photo.mediumUrl),state:'success' as const,mealMediaId:photo.id})));
        if(this._closed||epoch!==privateMealEpoch())return;
        this.setData({mealRecordId:meal.id,mealVerdictLabel:meal.verdict?verdictLabels[meal.verdict]:'',commentContent:meal.note,commentMedia:photos,isCommentComposerOpen:true,isRatingPanelOpen:!this.data.myRating});
      }catch{if(!this._closed)wx.showToast({title:'饭迹预填失败，请返回重试',icon:'none'});}
    });
  },
  onUnload(){this._closed=true;this._mealOff?.();},
  onRecordMeal(){if(this.data.detail)wx.navigateTo({url:`/pages/meal-record-edit/meal-record-edit?dishId=${encodeURIComponent(this.data.detail.id)}`});},
  onSaveToMeal(e:{detail:{value:boolean}}){this.setData({saveToMeal:e.detail.value});},
  onMealDate(e:{detail:{value:string}}){this.setData({mealDate:e.detail.value});},
  onMealTime(e:{detail:{value:string}}){this.setData({mealTime:e.detail.value});},
  onMealVerdict(e:{currentTarget:{dataset:{value:MealVerdict}}}){if(this.data.isSavingComment||this.data.isSavingRating)return;const value=e.currentTarget.dataset.value;this.setData({mealVerdict:this.data.mealVerdict===value?null:value});},
  rememberMealImport(){this._mealImportKey=this._mealImportKey||mealRequestKey();const {pendingMealCommentId,pendingMealRating,mealDate,mealTime,mealVerdict}=this.data;saveMealDraft(`comment-meal:${this.data.dishId}`,{key:this._mealImportKey,data:{pendingMealCommentId,pendingMealRating,mealDate,mealTime,mealVerdict}});},
  async dismissMealImport(){if(this.data.mealImportBusy)return;const epoch=privateMealEpoch();const result=await wx.showModal({title:'暂不存入饭迹？',content:'已保存的评价会保留。',confirmText:'暂不保存'});if(!result.confirm||this._closed||epoch!==privateMealEpoch())return;clearMealDraft(`comment-meal:${this.data.dishId}`);this._mealImportKey='';this.setData({pendingMealCommentId:'',pendingMealRating:false,saveToMeal:false});},
  async retryMealImport(){
    if(this.data.mealImportBusy||(!this.data.pendingMealCommentId&&!this.data.pendingMealRating))return;
    this.rememberMealImport();const epoch=privateMealEpoch();this.setData({mealImportBusy:true});
    try{const input={eatenAt:new Date(`${this.data.mealDate}T${this.data.mealTime}:00+08:00`).toISOString(),verdict:this.data.mealVerdict};
      if(this.data.pendingMealCommentId)await saveCommentAsMeal(this.data.pendingMealCommentId,this._mealImportKey,input);else await createMealRecord(this.data.dishId,this._mealImportKey,input);
      if(this._closed||epoch!==privateMealEpoch())return;clearMealDraft(`comment-meal:${this.data.dishId}`);this._mealImportKey='';this.setData({pendingMealCommentId:'',pendingMealRating:false,saveToMeal:false});wx.showToast({title:'已存入私人饭迹',icon:'success'});
    }catch{if(!this._closed&&epoch===privateMealEpoch())wx.showToast({title:'评价已保存，饭迹可重试',icon:'none'});}
    finally{if(!this._closed&&epoch===privateMealEpoch())this.setData({mealImportBusy:false});}
  },
  onShow() {
    const token = getDiscussionRefreshToken();
    if (this.data.detail && token !== this.data.discussionRefreshToken) {
      this.setData({ discussionRefreshToken: token });
      this.refreshFeedback(this.data.detail.id);
    }
  },

  onShareAppMessage(event:any) {
    const comment=commentShare(event); if(comment) return comment;
    const dishId = this.data.detail?.id || this.data.dishId;
    return {
      title: this.data.detail?.name
        ? `推荐「${this.data.detail.name}」｜吃在武科`
        : "吃在武科｜发现武科大校园美食",
      path: dishId
        ? `/pages/dish-detail/dish-detail?dishId=${encodeURIComponent(dishId)}`
        : "/pages/main-tabs/main-tabs?tab=0",
    };
  },

  onShareTimeline() {
    const dishId = this.data.detail?.id || this.data.dishId;
    return {
      title: this.data.detail?.name
        ? `推荐「${this.data.detail.name}」｜吃在武科`
        : "吃在武科｜发现武科大校园美食",
      query: dishId ? `dishId=${encodeURIComponent(dishId)}` : "",
    };
  },

  async onPullDownRefresh() {
    const dishId = this.data.dishId;
    const draftSelectedRating = this.data.selectedRating;
    const preserveDraftRating = this.data.isRatingPanelOpen || this.data.isCommentComposerOpen;
    const requestId = activeDishRequestId + 1;
    activeDishRequestId = requestId;

    try {
      const result = dishId ? await getDishDetail(dishId) : undefined;
      if (requestId !== activeDishRequestId) return;
      if (!result) {
        wx.showToast({ title: "菜品信息暂时无法刷新", icon: "none" });
        return;
      }

      const dish = hideImportedMenuDisclaimer(result);
      this.setData({
        detail: dish,
        isFavorite: favoriteService.isFavorite(dish.id),
        status: "normal",
        errorMessage: "",
        isFeedbackLoading: true,
      });
      recentViewService.recordRecentDish(createDishRecordSnapshot(dish));
      await this.refreshFeedback(dish.id, requestId);
      if (preserveDraftRating && requestId === activeDishRequestId) {
        this.setData({ selectedRating: draftSelectedRating });
      }
    } catch (error) {
      console.error("刷新菜品详情失败", error);
      if (requestId === activeDishRequestId) {
        this.setData({ isFeedbackLoading: false });
        wx.showToast({ title: "刷新失败，已保留当前内容", icon: "none" });
      }
    } finally {
      wx.stopPullDownRefresh();
    }
  },

  async loadDishData(dishId: string, feedbackIntent: FeedbackIntent = "") {
    const requestId = activeDishRequestId + 1;
    activeDishRequestId = requestId;
    this.setData({
      status: "loading",
      errorMessage: "",
      dishId,
      detail: null,
      comments: [],
      myRating: null,
      ratingSummary: { ...EMPTY_RATING_SUMMARY, dishId },
      ratingAverageLabel: "",
      isFeedbackLoading: false,
      feedbackErrorMessage: "",
      isRatingPanelOpen: false,
      isCommentComposerOpen: false,
      continueCommentAfterRating: false,
      selectedRating: 0,
      commentContent: "",
      commentMedia: [],
      feedbackIntent,
    });

    try {
      const result = dishId ? await getDishDetail(dishId) : undefined;
      if (requestId !== activeDishRequestId) return;
      if (!result) {
        this.setData({ status: "error", errorMessage: "没有找到这道菜，请返回重试" });
        return;
      }
      const dish = hideImportedMenuDisclaimer(result);

      this.setData({
        detail: dish,
        isFavorite: favoriteService.isFavorite(dish.id),
        isFeedbackLoading: true,
        status: "normal",
      });
      recentViewService.recordRecentDish(createDishRecordSnapshot(dish));
      await this.refreshFeedback(dish.id, requestId);
    } catch (error) {
      console.error("加载菜品详情失败", error);
      this.setData({ status: "error", errorMessage: "菜品数据加载失败，请稍后重试" });
    }
  },

  async refreshFeedback(dishId: string, requestId = activeDishRequestId) {
    try {
      const feedback = await loadFeedback(dishId);
      if (requestId !== activeDishRequestId || this.data.dishId !== dishId) return;
      this.setData({
        ...feedback,
        isFeedbackLoading: false,
        selectedRating: feedback.myRating?.score || 0,
      });
      this.applyFeedbackIntent(feedback.myRating);
    } catch (error) {
      console.warn("加载评分评论失败", error);
      if (requestId === activeDishRequestId && this.data.dishId === dishId) {
        this.setData({
          isFeedbackLoading: false,
          feedbackErrorMessage: "评分和评论暂时无法加载，请稍后刷新",
        });
      }
    }
  },

  applyFeedbackIntent(myRating: DishRating | null) {
    const intent = this.data.feedbackIntent as FeedbackIntent;
    if (!intent) return;
    if (intent === "rating") {
      this.setData({
        feedbackIntent: "",
        isRatingPanelOpen: true,
        selectedRating: myRating?.score || 0,
      });
      return;
    }
    this.setData({
      feedbackIntent: "",
      isRatingPanelOpen: !myRating,
      isCommentComposerOpen: true,
      continueCommentAfterRating: false,
      selectedRating: myRating?.score || 0,
    });
  },

  onRetry() {
    this.loadDishData(this.data.dishId);
  },

  onTapStall() {
    const detail = this.data.detail;
    if (!detail?.stallId) return;

    const pages = getCurrentPages() as Array<{
      route?: string;
      options?: { stallId?: string };
    }>;
    const previousPage = pages[pages.length - 2];
    const isReturningToSourceStall = previousPage?.route === "pages/stall-detail/stall-detail"
      && previousPage.options?.stallId === detail.stallId;
    if (isReturningToSourceStall) {
      wx.navigateBack({ delta: 1 });
      return;
    }

    wx.navigateTo({
      url: `/pages/stall-detail/stall-detail?stallId=${encodeURIComponent(detail.stallId)}`,
    });
  },

  onToggleFavorite() {
    const detail = this.data.detail;
    if (!detail) return;
    const isFavorite = this.data.isFavorite;
    const success = isFavorite
      ? favoriteService.removeFavorite(detail.id)
      : favoriteService.addFavorite(createDishRecordSnapshot(detail));
    if (!success) {
      wx.showToast({ title: "保存收藏失败，请重试", icon: "none" });
      return;
    }
    this.setData({ isFavorite: !isFavorite });
  },

  onOpenRatingPanel() {
    this.setData({
      isRatingPanelOpen: true,
      selectedRating: this.data.myRating?.score || this.data.selectedRating || 0,
    });
  },

  onCloseRatingPanel() {
    if (this.data.isSavingRating) return;
    this.setData({
      isRatingPanelOpen: false,
      continueCommentAfterRating: false,
      selectedRating: this.data.myRating?.score || 0,
    });
  },

  onSelectRating(event: { detail: { value: number } }) {
    const rating = Number(event.detail.value);
    if (!Number.isInteger(rating * 2) || rating < 1 || rating > 5) return;
    this.setData({ selectedRating: rating });
  },

  async onSubmitRating() {
    const detail = this.data.detail;
    const score = this.data.selectedRating;
    if (!detail || this.data.isSavingRating) return;
    if (!score) {
      wx.showToast({ title: "请选择 1 到 5 星", icon: "none" });
      return;
    }

    const hasExistingRating = Boolean(this.data.myRating);
    this.setData({ isSavingRating: true });
    try {
      const rating = hasExistingRating
        ? await updateRating(detail.id, score)
        : await setRating(detail.id, score);
      const continueComment = this.data.continueCommentAfterRating;
      this.setData({
        myRating: rating,
        selectedRating: rating.score,
        isRatingPanelOpen: false,
        continueCommentAfterRating: false,
        isCommentComposerOpen: continueComment,
      });
      this.refreshFeedback(detail.id);
      wx.showToast({ title: hasExistingRating ? "评分已更新" : "评分已提交", icon: "success" });
    } catch (error) {
      console.error("提交评分失败", error);
      const cause = error instanceof FoodDataError ? error.originalError : error;
      const title = cause instanceof ApiClientError && cause.code === "INVALID_SCORE"
        ? cause.message
        : "评分没有提交成功，请重试";
      wx.showToast({ title, icon: "none" });
    } finally {
      this.setData({ isSavingRating: false });
    }
  },

  onOpenCommentComposer() {
    const hasRating = Boolean(this.data.myRating);
    this.setData({
      isCommentComposerOpen: true,
      isRatingPanelOpen: !hasRating,
      continueCommentAfterRating: !hasRating,
      selectedRating: this.data.myRating?.score || this.data.selectedRating || 0,
    }, () => wx.pageScrollTo({selector: '#dish-feedback', duration: 220}));
  },

  onCloseCommentComposer() {
    if (this.data.isSavingComment) return;
    this._commentRequestKey='';
    this.setData({
      isCommentComposerOpen: false,
      commentContent: "",
      commentMedia: [],
      mealRecordId:'',mealVerdictLabel:'',
      isRatingPanelOpen: false,
      continueCommentAfterRating: false,
      selectedRating: this.data.myRating?.score || 0,
    });
  },

  onCommentContentInput(event: { detail: { value: string } }) {
    this.setData({ commentContent: event.detail.value });
  },

  async onChooseCommentImages() {
    const remaining = 3 - this.data.commentMedia.length; if (remaining <= 0) return;
    try { const result = await wx.chooseMedia({ count: remaining, mediaType: ['image'], sourceType: ['album', 'camera'], sizeType: ['compressed'] });
      const added = result.tempFiles.map((file) => ({ localPath: file.tempFilePath, state: 'pending' as const })); this.setData({ commentMedia: [...this.data.commentMedia, ...added] });
      for (const item of added) this.uploadCommentImage(item.localPath)
    } catch (_error) { /* user cancelled */ }
  },
  async uploadCommentImage(localPath: string) {
    this.setData({ commentMedia: this.data.commentMedia.map((item) => item.localPath === localPath ? { ...item, state: 'uploading' } : item) });
    try { const result = await compressAndUploadCommentImage(localPath); this.setData({ commentMedia: this.data.commentMedia.map((item) => item.localPath === localPath ? { ...item, state: 'success', mediaId: result.id } : item) }); }
    catch (_error) { this.setData({ commentMedia: this.data.commentMedia.map((item) => item.localPath === localPath ? { ...item, state: 'failed' } : item) }); }
  },
  onRetryCommentImage(event: { currentTarget: { dataset: { path: string } } }) { this.uploadCommentImage(event.currentTarget.dataset.path); },
  onRemoveCommentImage(event: { currentTarget: { dataset: { path: string } } }) { this.setData({ commentMedia: this.data.commentMedia.filter((item) => item.localPath !== event.currentTarget.dataset.path) }); },
  onPreviewCommentImage(event: { currentTarget: { dataset: { url: string } } }) { const urls = this.data.comments.flatMap((comment) => comment.imageDisplayUrls?.length ? comment.imageDisplayUrls : comment.images); wx.previewImage({ current: event.currentTarget.dataset.url, urls }); },

  async onSubmitComment() {
    const detail = this.data.detail;
    const content = this.data.commentContent.trim();
    const mediaIds = this.data.commentMedia.map((item) => item.mediaId!).filter(Boolean);
    const mealMediaIds=this.data.commentMedia.map(item=>item.mealMediaId!).filter(Boolean);
    const score = this.data.selectedRating;
    if (!detail || this.data.isSavingComment || this.data.isSavingRating) return;
    if(this.data.saveToMeal&&(this.data.pendingMealCommentId||this.data.pendingMealRating)){await this.retryMealImport();return;}
    const submitEpoch=privateMealEpoch();
    if (this.data.commentMedia.some((item) => item.state !== 'success')) { wx.showToast({ title: '请先完成图片上传或移除失败图片', icon: 'none' }); return; }
    if (!score) {
      wx.showToast({ title: "请先给这道菜评分", icon: "none" });
      this.setData({ isRatingPanelOpen: true, continueCommentAfterRating: true });
      return;
    }

    const hasExistingRating = Boolean(this.data.myRating);
    const shouldSaveRating = !hasExistingRating || this.data.myRating?.score !== score;
    const hasCommentDraft = Boolean(content || mediaIds.length || mealMediaIds.length);
    if (!hasCommentDraft) {
      if (!shouldSaveRating && !this.data.saveToMeal) {
        wx.showToast({ title: "写一点感受或上传一张图片吧", icon: "none" });
        return;
      }

      this.setData({ isSavingRating: true });
      try {
        const rating = hasExistingRating
          ? await updateRating(detail.id, score)
          : await setRating(detail.id, score);
        this.setData({
          myRating: rating,
          selectedRating: rating.score,
          isRatingPanelOpen: false,
          continueCommentAfterRating: false,
        });
        this.refreshFeedback(detail.id);
        wx.showToast({ title: hasExistingRating ? "评分已更新" : "评分已提交", icon: "success" });
        if(this.data.saveToMeal&&!this._closed&&submitEpoch===privateMealEpoch()){this.setData({pendingMealRating:true,isCommentComposerOpen:false});this.rememberMealImport();await this.retryMealImport();}
      } catch (error) {
        console.error("提交评分失败", error);
        wx.showToast({ title: "评分没有提交成功，请重试", icon: "none" });
      } finally {
        this.setData({ isSavingRating: false });
      }
      return;
    }

    let ratingSaved = false;
    this.setData({ isSavingRating: shouldSaveRating, isSavingComment: true });
    try {
      if (shouldSaveRating) {
        const rating = hasExistingRating
          ? await updateRating(detail.id, score)
          : await setRating(detail.id, score);
        ratingSaved = true;
        this.setData({ myRating: rating, selectedRating: rating.score });
      }

      if(this._closed||submitEpoch!==privateMealEpoch())return;
      this._commentRequestKey=this._commentRequestKey||mealRequestKey();
      const comment = await createComment(detail.id, content, mediaIds,{requestKey:this._commentRequestKey,...(this.data.mealRecordId?{mealRecordId:this.data.mealRecordId,mealMediaIds}:{})});
      if(this._closed||submitEpoch!==privateMealEpoch())return;
      this._commentRequestKey='';
      const importMeal=this.data.saveToMeal&&!this.data.mealRecordId;
      const comments = [
        toCommentView(comment, 0, true),
        ...this.data.comments.filter((item) => item.id !== comment.id),
      ].map((item, index) => ({ ...item, animationStyle: `animation-delay: ${Math.min(index, 5) * 45}ms;` }));
      this.setData({
        comments,
        commentContent: "",
        commentMedia: [],
        mealRecordId:'',mealVerdictLabel:'',
        isCommentComposerOpen: false,
        isRatingPanelOpen: false,
        continueCommentAfterRating: false,
      });
      this.refreshFeedback(detail.id);
      wx.showToast({ title: comment.status === "pending" ? "评论已提交，等待审核" : "评论已发布", icon: "success" });
      if(importMeal){this.setData({pendingMealCommentId:comment.id});this.rememberMealImport();await this.retryMealImport();}
    } catch (error) {
      console.error("发布评论失败", error);
      wx.showToast({ title: ratingSaved ? "评分已保存，评论未发布" : "评论没有发布成功，请重试", icon: "none" });
    } finally {
      this.setData({ isSavingRating: false, isSavingComment: false });
    }
  },

  onRemoveRating() {
    const detail = this.data.detail;
    if (!detail || !this.data.myRating || this.data.isSavingRating) return;
    wx.showModal({
      title: "取消我的评分？",
      content: "取消评分不会删除你以前发表的评论。",
      confirmText: "取消评分",
      confirmColor: "#176345",
      success: async (response) => {
        if (!response.confirm) return;
        this.setData({ isSavingRating: true });
        try {
          await removeRating(detail.id);
          this.setData({
            myRating: null,
            selectedRating: 0,
            isRatingPanelOpen: false,
            continueCommentAfterRating: false,
          });
          this.refreshFeedback(detail.id);
          wx.showToast({ title: "已取消评分", icon: "success" });
        } catch (error) {
          console.error("取消评分失败", error);
          wx.showToast({ title: "取消评分失败，请重试", icon: "none" });
        } finally {
          this.setData({ isSavingRating: false });
        }
      },
    });
  },

  onDeleteComment(event: { currentTarget: { dataset: { commentId: string } } }) {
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
          this.setData({ comments: this.data.comments.filter((item) => item.id !== commentId) });
          wx.showToast({ title: "评论已删除", icon: "success" });
        } catch (error) {
          console.error("删除评论失败", error);
          wx.showToast({ title: "删除评论失败，请重试", icon: "none" });
        } finally {
          this.setData({ deletingCommentId: "" });
        }
      },
    });
  },

  onReportComment(event: { currentTarget: { dataset: { commentId: string } } }) {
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
});
