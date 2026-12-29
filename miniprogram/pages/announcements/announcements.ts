import { Announcement, PageStatus } from "../../data/models";
import {
  DEFAULT_ANNOUNCEMENT_HERO_IMAGE,
  getAnnouncements,
} from "../../services/announcement-service";

interface AnnouncementListItem extends Announcement {
  publishedDateText: string;
  heroImageSrc: string;
}

function formatDate(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";
  return `${date.getFullYear()}年${date.getMonth() + 1}月${date.getDate()}日`;
}

Page({
  data: {
    status: "loading" as PageStatus,
    items: [] as AnnouncementListItem[],
    errorMessage: "",
  },

  onLoad() {
    this.loadAnnouncements();
  },

  async onPullDownRefresh() {
    try {
      await this.loadAnnouncements();
    } finally {
      wx.stopPullDownRefresh();
    }
  },

  async loadAnnouncements() {
    this.setData({ status: "loading", errorMessage: "" });
    try {
      const announcements = await getAnnouncements(50);
      const items = announcements.map((announcement) => ({
        ...announcement,
        publishedDateText: formatDate(announcement.publishedAt),
        heroImageSrc: announcement.heroImageUrl,
      }));
      this.setData({
        status: items.length ? "normal" : "empty",
        items,
      });
    } catch (error) {
      console.error("加载公告列表失败", error);
      this.setData({
        status: "error",
        errorMessage: "公告暂时没有加载出来，请稍后重试。",
      });
    }
  },

  onRetry() {
    this.loadAnnouncements();
  },

  onOpenAnnouncement(event: MiniProgramTapEvent) {
    const announcementId = String(event.currentTarget.dataset.announcementId || "");
    if (!announcementId) return;
    wx.navigateTo({
      url: `/pages/announcement-detail/announcement-detail?id=${encodeURIComponent(announcementId)}`,
    });
  },

  onHeroImageError(event: MiniProgramTapEvent) {
    const announcementId = String(event.currentTarget.dataset.announcementId || "");
    if (!announcementId) return;
    const items = this.data.items.map((item) => {
      if (item.id !== announcementId) return item;
      if (item.heroImageSrc && item.heroImageSrc !== DEFAULT_ANNOUNCEMENT_HERO_IMAGE) {
        console.warn("公告列表图片加载失败，使用包内默认图片", item.heroImageSrc);
        return { ...item, heroImageSrc: DEFAULT_ANNOUNCEMENT_HERO_IMAGE };
      }
      console.warn("公告列表默认图片加载失败", item.heroImageSrc);
      return { ...item, heroImageSrc: "" };
    });
    this.setData({ items });
  },
});
