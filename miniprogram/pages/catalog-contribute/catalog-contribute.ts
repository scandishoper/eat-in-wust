import {
  Canteen,
  Floor,
  Stall,
  StallPrimaryCategory,
  STALL_PRIMARY_CATEGORY_LABELS,
} from "../../data/models";
import {
  createCatalogSubmission,
  getCanteens,
  getFloorsByCanteen,
  getStallsByFloor,
} from "../../services/food-data-service";
import {
  compressAndUploadCatalogSubmissionImage,
  PendingMedia,
} from "../../services/media-service";

const categoryValues: StallPrimaryCategory[] = ["rice", "noodles", "snack", "dessert", "drink", "other"];
const categoryOptions = categoryValues.map((value) => ({
  value,
  label: STALL_PRIMARY_CATEGORY_LABELS[value],
}));

Page({
  data: {
    pageStatus: "loading" as "loading" | "error" | "normal",
    submissionType: "STALL" as "STALL" | "DISH",
    canteens: [] as Canteen[],
    floors: [] as Floor[],
    stalls: [] as Stall[],
    canteenIndex: 0,
    floorIndex: 0,
    stallIndex: 0,
    locationLoading: false,
    categoryOptions,
    primaryCategoryIndex: 5,
    name: "",
    dishCategory: "",
    priceText: "",
    unit: "份",
    openTime: "",
    description: "",
    submissionMedia: [] as PendingMedia[],
    isSubmitting: false,
  },

  onLoad(options: Record<string, string | undefined>) {
    let name = "";
    try {
      name = decodeURIComponent(options.name || "").trim().slice(0, 60);
    } catch (_error) {
      name = String(options.name || "").trim().slice(0, 60);
    }
    this.setData({
      submissionType: options.type === "DISH" ? "DISH" : "STALL",
      name,
    });
    void this.loadLocations(options);
  },

  async loadLocations(options: Record<string, string | undefined> = {}) {
    this.setData({ pageStatus: "loading" });
    try {
      const canteens = await getCanteens();
      const requestedCanteenIndex = canteens.findIndex((item) => item.id === options.canteenId);
      const canteenIndex = requestedCanteenIndex >= 0 ? requestedCanteenIndex : 0;
      const canteen = canteens[canteenIndex];
      const floors = canteen ? await getFloorsByCanteen(canteen.id) : [];
      const requestedFloorIndex = floors.findIndex((item) => item.id === options.floorId);
      const floorIndex = requestedFloorIndex >= 0 ? requestedFloorIndex : 0;
      const floor = floors[floorIndex];
      const stalls = floor ? await getStallsByFloor(floor.id) : [];
      const requestedStallIndex = stalls.findIndex((item) => item.id === options.stallId);
      this.setData({
        pageStatus: "normal",
        canteens,
        floors,
        stalls,
        canteenIndex,
        floorIndex,
        stallIndex: requestedStallIndex >= 0 ? requestedStallIndex : 0,
      });
    } catch (error) {
      console.error("加载投稿位置失败", error);
      this.setData({ pageStatus: "error" });
    }
  },

  onRetryLoad() {
    void this.loadLocations();
  },

  onSelectType(event: { currentTarget: { dataset: { type?: string } } }) {
    if (this.data.isSubmitting) return;
    const type = event.currentTarget.dataset.type === "DISH" ? "DISH" : "STALL";
    this.setData({ submissionType: type });
  },

  async onCanteenChange(event: { detail: { value: string | number } }) {
    const canteenIndex = Number(event.detail.value);
    const canteen = this.data.canteens[canteenIndex];
    if (!canteen) return;
    this.setData({ locationLoading: true, canteenIndex, floorIndex: 0, stallIndex: 0 });
    try {
      const floors = await getFloorsByCanteen(canteen.id);
      const stalls = floors[0] ? await getStallsByFloor(floors[0].id) : [];
      this.setData({ floors, stalls, locationLoading: false });
    } catch (error) {
      console.error("切换食堂失败", error);
      this.setData({ floors: [], stalls: [], locationLoading: false });
      wx.showToast({ title: "位置加载失败，请重试", icon: "none" });
    }
  },

  async onFloorChange(event: { detail: { value: string | number } }) {
    const floorIndex = Number(event.detail.value);
    const floor = this.data.floors[floorIndex];
    if (!floor) return;
    this.setData({ locationLoading: true, floorIndex, stallIndex: 0 });
    try {
      const stalls = await getStallsByFloor(floor.id);
      this.setData({ stalls, locationLoading: false });
    } catch (error) {
      console.error("切换楼层失败", error);
      this.setData({ stalls: [], locationLoading: false });
      wx.showToast({ title: "窗口加载失败，请重试", icon: "none" });
    }
  },

  onStallChange(event: { detail: { value: string | number } }) {
    this.setData({ stallIndex: Number(event.detail.value) });
  },

  onPrimaryCategoryChange(event: { detail: { value: string | number } }) {
    this.setData({ primaryCategoryIndex: Number(event.detail.value) });
  },

  onNameInput(event: { detail: { value: string } }) {
    this.setData({ name: event.detail.value });
  },

  onDishCategoryInput(event: { detail: { value: string } }) {
    this.setData({ dishCategory: event.detail.value });
  },

  onPriceInput(event: { detail: { value: string } }) {
    this.setData({ priceText: event.detail.value });
  },

  onUnitInput(event: { detail: { value: string } }) {
    this.setData({ unit: event.detail.value });
  },

  onOpenTimeInput(event: { detail: { value: string } }) {
    this.setData({ openTime: event.detail.value });
  },

  onDescriptionInput(event: { detail: { value: string } }) {
    this.setData({ description: event.detail.value });
  },

  async onChooseImages() {
    const remaining = 3 - this.data.submissionMedia.length;
    if (remaining <= 0 || this.data.isSubmitting) return;
    try {
      const result = await wx.chooseMedia({
        count: remaining,
        mediaType: ["image"],
        sourceType: ["album", "camera"],
        sizeType: ["compressed"],
      });
      const added = result.tempFiles.map((file) => ({
        localPath: file.tempFilePath,
        state: "pending" as const,
      }));
      this.setData({ submissionMedia: [...this.data.submissionMedia, ...added] });
      for (const item of added) void this.uploadImage(item.localPath);
    } catch (_error) {
      // User cancelled the media picker.
    }
  },

  async uploadImage(localPath: string) {
    this.setData({
      submissionMedia: this.data.submissionMedia.map((item) =>
        item.localPath === localPath ? { ...item, state: "uploading" as const } : item),
    });
    try {
      const result = await compressAndUploadCatalogSubmissionImage(localPath);
      this.setData({
        submissionMedia: this.data.submissionMedia.map((item) =>
          item.localPath === localPath
            ? { ...item, state: "success" as const, mediaId: result.id }
            : item),
      });
    } catch (error) {
      console.error("投稿图片上传失败", error);
      this.setData({
        submissionMedia: this.data.submissionMedia.map((item) =>
          item.localPath === localPath ? { ...item, state: "failed" as const } : item),
      });
    }
  },

  onRetryImage(event: { currentTarget: { dataset: { path?: string } } }) {
    const path = String(event.currentTarget.dataset.path || "");
    if (path) void this.uploadImage(path);
  },

  onRemoveImage(event: { currentTarget: { dataset: { path?: string } } }) {
    const path = String(event.currentTarget.dataset.path || "");
    this.setData({ submissionMedia: this.data.submissionMedia.filter((item) => item.localPath !== path) });
  },

  onPreviewImage(event: { currentTarget: { dataset: { path?: string } } }) {
    const current = String(event.currentTarget.dataset.path || "");
    const urls = this.data.submissionMedia.map((item) => item.localPath);
    if (current && urls.length) wx.previewImage({ current, urls });
  },

  async onSubmit() {
    if (this.data.isSubmitting) return;
    const floor = this.data.floors[this.data.floorIndex];
    const stall = this.data.stalls[this.data.stallIndex];
    const name = this.data.name.trim();
    const mediaIds = this.data.submissionMedia.map((item) => item.mediaId).filter((id): id is string => Boolean(id));

    if (!floor) {
      wx.showToast({ title: "请选择所在位置", icon: "none" });
      return;
    }
    if (!name) {
      wx.showToast({ title: this.data.submissionType === "STALL" ? "请填写窗口名称" : "请填写菜品名称", icon: "none" });
      return;
    }
    if (this.data.submissionType === "DISH" && !stall) {
      wx.showToast({ title: "请选择所属窗口", icon: "none" });
      return;
    }
    if (this.data.submissionType === "DISH" && !this.data.priceText.trim()) {
      wx.showToast({ title: "请填写价格信息", icon: "none" });
      return;
    }
    if (!this.data.submissionMedia.length) {
      wx.showToast({ title: "请上传至少一张现场照片", icon: "none" });
      return;
    }
    if (this.data.submissionMedia.some((item) => item.state !== "success") || mediaIds.length !== this.data.submissionMedia.length) {
      wx.showToast({ title: "请等待照片上传完成，或移除失败照片", icon: "none" });
      return;
    }

    this.setData({ isSubmitting: true });
    try {
      if (this.data.submissionType === "STALL") {
        const category = this.data.categoryOptions[this.data.primaryCategoryIndex]?.value || "other";
        await createCatalogSubmission({
          type: "STALL",
          floorId: floor.id,
          name,
          primaryCategory: category,
          openTime: this.data.openTime.trim(),
          description: this.data.description.trim(),
          mediaIds,
        });
      } else {
        await createCatalogSubmission({
          type: "DISH",
          stallId: stall!.id,
          name,
          category: this.data.dishCategory.trim(),
          priceText: this.data.priceText.trim(),
          unit: this.data.unit.trim(),
          description: this.data.description.trim(),
          mediaIds,
        });
      }
      wx.showModal({
        title: "投稿已提交",
        content: "感谢补充，我们核对后会加入正式目录。",
        showCancel: false,
        confirmText: "知道了",
        success: () => {
          wx.navigateBack({ fail: () => wx.redirectTo({ url: "/pages/feedback/feedback" }) });
        },
      });
    } catch (error) {
      console.error("提交目录投稿失败", error);
      const message = error instanceof Error ? error.message : "提交失败，请稍后重试";
      wx.showToast({ title: message, icon: "none", duration: 2600 });
    } finally {
      this.setData({ isSubmitting: false });
    }
  },

  onPullDownRefresh() {
    wx.stopPullDownRefresh();
  },
});
