import { Announcement } from "../../data/models";
import { DEFAULT_ANNOUNCEMENT_HERO_IMAGE } from "../../services/announcement-service";

Component({
  properties: {
    visible: {
      type: Boolean,
      value: false,
    },
    announcement: {
      type: Object,
      value: null,
    },
  },

  data: {
    neverRemind: false,
    imageSrc: "",
    imageHidden: false,
  },

  observers: {
    visible(visible: boolean) {
      if (visible) this.setData({ neverRemind: false });
    },
    announcement(announcement: Announcement | null) {
      this.setData({
        imageSrc: announcement?.heroImageUrl || "",
        imageHidden: false,
      });
    },
  },

  methods: {
    onToggleNeverRemind() {
      this.setData({ neverRemind: !this.data.neverRemind });
    },

    onClose() {
      this.triggerEvent("close", { neverRemind: this.data.neverRemind });
    },

    onViewDetail() {
      const announcement = this.data.announcement as Announcement | null;
      if (!announcement?.id) return;
      this.triggerEvent("viewdetail", {
        announcementId: announcement.id,
        neverRemind: this.data.neverRemind,
      });
    },

    onImageError() {
      if (this.data.imageSrc && this.data.imageSrc !== DEFAULT_ANNOUNCEMENT_HERO_IMAGE) {
        console.warn("公告图片加载失败，使用包内默认图片", this.data.imageSrc);
        this.setData({ imageSrc: DEFAULT_ANNOUNCEMENT_HERO_IMAGE });
        return;
      }
      console.warn("公告默认图片加载失败", this.data.imageSrc);
      this.setData({ imageHidden: true });
    },

    onPreventTouchMove() {},
  },
});
