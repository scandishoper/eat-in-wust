import { Announcement, PageStatus } from "../../data/models";
import {
  DEFAULT_ANNOUNCEMENT_HERO_IMAGE,
  getAnnouncementById,
} from "../../services/announcement-service";

function formatDate(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";
  return `${date.getFullYear()}年${date.getMonth() + 1}月${date.getDate()}日`;
}

Page({
  data: {
    status: "loading" as PageStatus,
    announcementId: "",
    announcement: null as Announcement | null,
    publishedDateText: "",
    errorMessage: "",
    heroImageSrc: "",
    heroImageHidden: false,
  },

  onLoad(options: { id?: string } = {}) {
    const announcementId = String(options.id || "").trim();
    this.setData({ announcementId });
    this.loadAnnouncement();
  },

  async onPullDownRefresh() {
    try {
      await this.loadAnnouncement();
    } finally {
      wx.stopPullDownRefresh();
    }
  },

  async loadAnnouncement() {
    const announcementId = this.data.announcementId;
    if (!announcementId) {
      this.setData({
        status: "error",
        errorMessage: "缺少公告信息。",
      });
      return;
    }

    this.setData({ status: "loading", errorMessage: "" });
    try {
      const announcement = await getAnnouncementById(announcementId);
      wx.setNavigationBarTitle({ title: announcement.title || "公告详情" });
      this.setData({
        status: "normal",
        announcement,
        publishedDateText: formatDate(announcement.publishedAt),
        heroImageSrc: announcement.heroImageUrl,
        heroImageHidden: false,
      });
    } catch (error) {
      console.error("加载公告详情失败", error);
      this.setData({
        status: "error",
        errorMessage: "公告可能已下线，或网络暂时不可用。",
      });
    }
  },

  onRetry() {
    this.loadAnnouncement();
  },

  onPreviewHeroImage() {
    const imageUrl = this.data.heroImageHidden ? "" : this.data.heroImageSrc;
    if (!imageUrl) return;
    wx.previewImage({ current: imageUrl, urls: [imageUrl] });
  },

  onHeroImageError() {
    if (
      this.data.heroImageSrc &&
      this.data.heroImageSrc !== DEFAULT_ANNOUNCEMENT_HERO_IMAGE
    ) {
      console.warn("公告详情图片加载失败，使用包内默认图片", this.data.heroImageSrc);
      this.setData({ heroImageSrc: DEFAULT_ANNOUNCEMENT_HERO_IMAGE });
      return;
    }
    console.warn("公告详情默认图片加载失败", this.data.heroImageSrc);
    this.setData({ heroImageHidden: true });
  },
});
