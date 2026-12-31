import { isAllowedImageUrl } from "../../config/food-data";
import { cacheImage, clearCachedImage, getCachedImagePath } from "../../services/media-cache";

declare const Component: (options: Record<string, unknown>) => void;

interface CachedImageInstance {
  data: {
    src: string;
    displaySrc: string;
    mode: string;
    lazyLoad: boolean;
    imageClass: string;
    imageStyle: string;
  };
  setData(data: Record<string, unknown>): void;
  createIntersectionObserver(): any;
  _sourceToken?: number;
  _hasIntersected?: boolean;
  _observer?: { disconnect?: () => void };
  prepareImage(): void;
}

function isRemoteImageUrl(value: string): boolean {
  return /^https?:\/\//i.test(value);
}

Component({
  properties: {
    src: { type: String, value: "" },
    mode: { type: String, value: "aspectFill" },
    lazyLoad: { type: Boolean, value: true },
    imageClass: { type: String, value: "" },
    imageStyle: { type: String, value: "" },
  },

  data: { displaySrc: "" },

  observers: {
    src(this: CachedImageInstance, source: string) {
      this._sourceToken = (this._sourceToken || 0) + 1;
      // 列表复用组件时，先清掉上一张图，避免新图下载期间短暂显示旧图。
      this.setData({ displaySrc: "" });
      if (this._hasIntersected || !this.data.lazyLoad) {
        this.prepareImage();
      }
    },
  },

  lifetimes: {
    ready(this: CachedImageInstance) {
      if (!this.data.lazyLoad) {
        this._hasIntersected = true;
        this.prepareImage();
        return;
      }

      this._observer = this.createIntersectionObserver()
        .relativeToViewport()
        .observe("#cached-image", (result: { intersectionRatio?: number }) => {
          if ((result.intersectionRatio || 0) <= 0 || this._hasIntersected) return;
          this._hasIntersected = true;
          this.prepareImage();
        });
    },
    detached(this: CachedImageInstance) {
      this._observer?.disconnect?.();
    },
  },

  methods: {
    prepareImage(this: CachedImageInstance) {
      const source = this.data.src;
      const token = this._sourceToken || 0;
      if (!source || !isAllowedImageUrl(source)) {
        this.setData({ displaySrc: "" });
        return;
      }
      if (!isRemoteImageUrl(source) || /^http:\/\/(tmp|usr)\//.test(source)) {
        this.setData({ displaySrc: source });
        return;
      }

      const cachedPath = getCachedImagePath(source);
      if (cachedPath) {
        this.setData({ displaySrc: cachedPath });
        return;
      }

      void cacheImage(source, (tempFilePath) => {
        if (this._sourceToken !== token || this.data.src !== source) return;
        this.setData({ displaySrc: tempFilePath });
      }).then((displaySrc) => {
        if (this._sourceToken !== token || this.data.src !== source) return;
        // saveFile 失败时保留已可显示的临时文件，不再重复发起远端图片请求。
        if (displaySrc !== source || !this.data.displaySrc) {
          this.setData({ displaySrc });
        }
      });
    },

    onImageError(this: CachedImageInstance) {
      const source = this.data.src;
      if (!source || !isAllowedImageUrl(source) || this.data.displaySrc === source) return;
      clearCachedImage(source);
      this.setData({ displaySrc: source });
    },
  },
});
