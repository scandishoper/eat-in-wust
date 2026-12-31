import { channelLabel } from "../../config/target";
import { favoriteService } from "../../services/favorite-service";
import { openMainTab } from '../../utils/main-navigation';
import { getMealOverview } from '../../services/food-data-service';
import { currentMealMonth } from '../../utils/meal-view';
import { observePrivateMealReset } from '../../services/private-meal-session';
import { recentViewService } from "../../services/recent-view-service";
import {
  getCurrentUserExperience,
  getMyComments,
  getMyRatings,
  getMyUserProfile,
  getReplyUnreadCount,
  getPersonalEvaluationsRefreshToken,
  getUserProfileRefreshToken,
} from "../../services/food-data-service";
import {
  EXPERIENCE_RULE_COPY,
  getProgressToNextLevel,
} from "../../data/experience-config";

function toExperienceView(experience: number) {
  const progress = getProgressToNextLevel(experience);
  return {
    experience: progress.experience,
    titleLabel: `T${progress.level.level} · ${progress.level.title}`,
    experienceLabel: `EXP ${progress.experience}`,
    progressStyle: `width: ${progress.progressPercent.toFixed(2)}%;`,
    progressHint: progress.isMaxLevel
      ? "已解锁最高食客头衔"
      : `距离「${progress.nextLevel!.hidden ? "？？？" : progress.nextLevel!.title}」还差 ${progress.remainingExperience} 经验`,
  };
}

/** 我的页面逻辑由 Main Tab Shell 中的 profile-tab 组件承载。 */
export const profileTabBehavior = Behavior({
  data: {
    channelLabel,
    avatarText: "我",
    avatarFileId: "",
    displayName: "微信用户",
    profileRefreshToken: -1,
    personalEvaluationsRefreshToken: -1,
    favoriteCount: 0,
    recentCount: 0,
    ratingCount: 0,
    commentCount: 0,
    replyUnreadCount: 0,
    mealCount: null as number | null,
    isPullRefreshing: false,
    ...toExperienceView(0),
  },

  lifetimes: {
    attached() {
      this._mealOff=observePrivateMealReset(()=>this.setData({mealCount:null}));
      this.refreshPersonalRecords();
      this.refreshExperience();
      this.refreshEvaluationSummary();
      this.refreshUserProfile(true);
      this.refreshReplyUnread();
      this.refreshMealCount();
    },
    detached() {this._mealOff?.();},
  },

  pageLifetimes: {
    show() {
      this.refreshUserProfile();
      this.refreshReplyUnread();
      this.refreshMealCount();
    },
  },

  methods: {
  onOpenMealJournal() { openMainTab(2); },

  onTabActivated() {
    this.refreshMealCount();
    this.refreshPersonalRecords();
    this.refreshExperience();
    this.refreshEvaluationSummary();
    this.refreshUserProfile();
    this.refreshReplyUnread();
  },

  async refreshForPullDown() {
    this.refreshPersonalRecords();
    await Promise.all([
      this.refreshUserProfile(true),
      this.refreshExperience(true),
      this.refreshEvaluationSummary(true),
      this.refreshReplyUnread(),
      this.refreshMealCount(),
    ]);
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

  async refreshUserProfile(force = false) {
    const refreshToken = getUserProfileRefreshToken();
    if (!force && this.data.profileRefreshToken === refreshToken) return;
    try {
      const profile = await getMyUserProfile();
      const displayName = profile.displayName || "微信用户";
      this.setData({
        displayName,
        avatarFileId: profile.avatarFileId || "",
        avatarText: displayName.slice(0, 1) || "我",
        profileRefreshToken: refreshToken,
      });
    } catch (error) {
      // 资料暂不可用时保留默认头像和昵称，不阻断“我的”页其他记录。
      console.warn("读取用户资料失败", error);
    }
  },

  refreshPersonalRecords() {
    this.setData({
      favoriteCount: favoriteService.getFavoriteCount(),
      recentCount: recentViewService.getRecentCount(),
    });
  },

  async refreshExperience(force = false) {
    const refreshToken = getPersonalEvaluationsRefreshToken();
    if (!force && this.data.personalEvaluationsRefreshToken === refreshToken) return;
    try {
      const profile = await getCurrentUserExperience();
      this.setData({
        ...toExperienceView(profile.experience),
        personalEvaluationsRefreshToken: refreshToken,
      });
    } catch (error) {
      // 个人经验暂不可用时保留上一次成功结果，不影响收藏和最近浏览。
      console.warn("读取个人经验失败", error);
    }
  },

  async refreshEvaluationSummary(force = false) {
    const refreshToken = getPersonalEvaluationsRefreshToken();
    if (!force && this.data.personalEvaluationsRefreshToken === refreshToken) return;
    try {
      const [ratings, comments] = await Promise.all([getMyRatings(), getMyComments()]);
      this.setData({
        ratingCount: ratings.length,
        commentCount: comments.length,
        personalEvaluationsRefreshToken: refreshToken,
      });
    } catch (error) {
      // 个人评价读取失败时不影响收藏、浏览等本地记录。
      console.warn("读取我的评价摘要失败", error);
    }
  },

  async refreshReplyUnread() {
    try { this.setData({ replyUnreadCount: await getReplyUnreadCount() }); }
    catch { /* A failed badge read must not block the profile page. */ }
  },

  async refreshMealCount() {
    try {const summary=await getMealOverview(currentMealMonth());this.setData({mealCount:summary.total});}
    catch {this.setData({mealCount:null});}
  },

  onOpenMyEvaluations() {
    wx.navigateTo({ url: "/pages/my-evaluations/my-evaluations" });
  },

  onOpenSettings() {
    wx.navigateTo({ url: "/pages/settings/settings" });
  },

  onShowExperienceInfo() {
    wx.showModal({
      title: "食客经验",
      content: `${this.data.titleLabel} · ${this.data.experienceLabel}\n${this.data.progressHint}\n\n${EXPERIENCE_RULE_COPY.rating}\n${EXPERIENCE_RULE_COPY.review}\n${EXPERIENCE_RULE_COPY.quality}\n${EXPERIENCE_RULE_COPY.dailyCap}`,
      showCancel: false,
      confirmText: "知道了",
      confirmColor: "#176345",
    });
  },
  },
});
