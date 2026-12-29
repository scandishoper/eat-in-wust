import { commentShare } from '../../utils/comment-share';
import { publicTabDestination, ReputationSection } from '../../utils/main-navigation';
import { Announcement } from "../../data/models";
import {
  dismissAnnouncement,
  getActiveAnnouncement,
  isAnnouncementDismissed,
} from "../../services/announcement-service";

const TAB_COUNT = 4;
const TAB_COMPONENT_IDS = ["#main-tab-home", "#main-tab-reputation", "#main-tab-meal", "#main-tab-profile"];
const MAIN_TAB_SHARE_TITLES = [
  "吃在武科｜发现武科大校园美食",
  "吃在武科｜看看同学们的校园美食口碑",
  "吃在武科｜看看同学们的最新评价",
] as const;

let announcementCheckedThisSession = false;

interface RefreshableTabComponent {
  refreshForPullDown?: () => Promise<void> | void;
}

function normalizeTabIndex(value: unknown): number {
  const index = typeof value === "number" ? value : Number(value);
  if (!Number.isFinite(index)) return 0;
  return Math.max(0, Math.min(TAB_COUNT - 1, Math.floor(index)));
}

/** 饭迹和我的均为私人内容；分享只进入公共首页或口碑。 */
function getShareableTabIndex(value: unknown): 0 | 1 {
  const index = normalizeTabIndex(value);
  return index === 1 ? 1 : 0;
}

function showPageShareMenu(): void {
  wx.showShareMenu({
    withShareTicket: false,
    menus: ["shareAppMessage", "shareTimeline"],
  });
}

Page({
  data: {
    currentTab: 0,
    homeReady: true,
    reputationReady: false,
    reviewsReady: false,
    mealReady: false,
    reputationSection: 'ranking' as ReputationSection,
    profileReady: false,
    activeAnnouncement: null as Announcement | null,
    showAnnouncementPopup: false,
  },

  onLoad(options: { tab?: string; section?: string } = {}) {
    if (options.tab !== undefined) {
      const destination = publicTabDestination(options.tab, options.section);
      const currentTab = destination.tab;
      getApp().globalData.mainTabIndex = currentTab;
      getApp().globalData.reputationSection = destination.section;
      this.setData({
        currentTab,
        reputationSection: destination.section,
        ...(currentTab === 1 ? destination.section === 'reviews' ? { reviewsReady: true } : { reputationReady: true } : { homeReady: true }),
      });
    }
    showPageShareMenu();
  },

  onReady() {
    this.activateCurrentTab();
    this.checkActiveAnnouncement();
  },

  onShow() {
    const requestedTab = normalizeTabIndex(getApp().globalData?.mainTabIndex);
    if (requestedTab !== this.data.currentTab || (requestedTab === 1 && getApp().globalData.reputationSection !== this.data.reputationSection)) {
      this.setActiveTab(requestedTab);
      return;
    }
    this.activateCurrentTab();
  },

  /** Custom TabBar 通过此入口切换同一页内的主内容。 */
  setActiveTab(index: unknown) {
    const currentTab = normalizeTabIndex(index);
    getApp().globalData.mainTabIndex = currentTab;
    const reputationSection: ReputationSection = getApp().globalData.reputationSection === 'reviews' ? 'reviews' : 'ranking';
    const readiness: Record<number, string> = {
      0: "homeReady",
      1: reputationSection === 'reviews' ? "reviewsReady" : "reputationReady",
      2: "mealReady",
      3: "profileReady",
    };
    const updates: Record<string, unknown> = { currentTab, reputationSection };
    if (!this.data[readiness[currentTab]]) updates[readiness[currentTab]] = true;

    this.setData(updates, () => {
      this.syncTabBar(currentTab);
      this.activateCurrentTab();
    });
  },

  onReputationSection(event: {currentTarget: {dataset: {section: ReputationSection}}}) {
    const section = event.currentTarget.dataset.section;
    if (section !== 'ranking' && section !== 'reviews') return;
    getApp().globalData.reputationSection = section;
    this.setActiveTab(1);
  },

  currentComponentId() {
    return this.data.currentTab === 1 && this.data.reputationSection === 'reviews'
      ? '#main-tab-reviews' : TAB_COMPONENT_IDS[this.data.currentTab];
  },

  syncTabBar(index = this.data.currentTab) {
    const tabBar = this.getTabBar && this.getTabBar();
    if (tabBar && typeof tabBar.setSelected === "function") tabBar.setSelected(index);
  },

  activateCurrentTab() {
    this.syncTabBar();
    const component = this.selectComponent(this.currentComponentId());
    if (component && typeof component.onTabActivated === "function") component.onTabActivated();
  },

  async checkActiveAnnouncement() {
    if (announcementCheckedThisSession) return;
    announcementCheckedThisSession = true;

    try {
      const announcement = await getActiveAnnouncement();
      if (!announcement || isAnnouncementDismissed(announcement)) return;
      this.setData({
        activeAnnouncement: announcement,
        showAnnouncementPopup: true,
      });
    } catch (error) {
      // 公告不可用时不阻断首页和用户的核心浏览路径。
      console.warn("加载启动公告失败", error);
    }
  },

  applyAnnouncementPreference(neverRemind: boolean): void {
    const announcement = this.data.activeAnnouncement;
    if (!neverRemind || !announcement) return;
    if (!dismissAnnouncement(announcement)) {
      wx.showToast({ title: "提醒设置保存失败", icon: "none" });
    }
  },

  onCloseAnnouncement(event: { detail: { neverRemind?: boolean } }) {
    this.applyAnnouncementPreference(Boolean(event.detail.neverRemind));
    this.setData({ showAnnouncementPopup: false });
  },

  onViewAnnouncementDetail(event: {
    detail: { announcementId?: string; neverRemind?: boolean };
  }) {
    const announcementId = event.detail.announcementId;
    if (!announcementId) return;
    this.applyAnnouncementPreference(Boolean(event.detail.neverRemind));
    this.setData({ showAnnouncementPopup: false });
    wx.navigateTo({
      url: `/pages/announcement-detail/announcement-detail?id=${encodeURIComponent(announcementId)}`,
    });
  },

  async onPullDownRefresh() {
    try {
      const component = this.selectComponent(
        this.currentComponentId(),
      ) as unknown as RefreshableTabComponent | null;
      await component?.refreshForPullDown?.();
    } catch (error) {
      console.error("刷新主页面失败", error);
      wx.showToast({ title: "刷新失败，请稍后重试", icon: "none" });
    } finally {
      wx.stopPullDownRefresh();
    }
  },

  onShareAppMessage(event:any) {
    const comment=commentShare(event); if(comment) return comment;
    const tab = getShareableTabIndex(this.data.currentTab);
    return {
      title: MAIN_TAB_SHARE_TITLES[tab === 1 && this.data.reputationSection === 'reviews' ? 2 : tab],
      path: `/pages/main-tabs/main-tabs?tab=${tab}${tab === 1 ? '&section=' + this.data.reputationSection : ''}`,
      // The active tab may contain private meals; never share a screen capture.
      imageUrl: '/images/demo-meal.png',
    };
  },

  onShareTimeline() {
    const tab = getShareableTabIndex(this.data.currentTab);
    return {
      title: MAIN_TAB_SHARE_TITLES[tab === 1 && this.data.reputationSection === 'reviews' ? 2 : tab],
      query: `tab=${tab}${tab === 1 ? '&section=' + this.data.reputationSection : ''}`,
      imageUrl: '/images/demo-meal.png',
    };
  },
});
