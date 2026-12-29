import { PageStatus, UserProfile } from "../../data/models";
import {
  getMyUserProfile,
  updateMyUserProfile,
  uploadUserMedia,
  setMyAvatar,
} from "../../services/food-data-service";

const DEFAULT_PROFILE: UserProfile = {
  displayName: "微信用户",
  avatarFileId: "",
  updatedAt: 0,
};

function getFileExtension(filePath: string): string {
  const matched = /\.([a-zA-Z0-9]{1,8})(?:\?.*)?$/.exec(filePath);
  return matched ? matched[1].toLowerCase() : "jpg";
}

Page({
  data: {
    status: "loading" as PageStatus,
    errorMessage: "",
    displayName: DEFAULT_PROFILE.displayName,
    savedDisplayName: DEFAULT_PROFILE.displayName,
    savedAvatarFileId: "",
    avatarPreview: "",
    pendingAvatarPath: "",
    isSaving: false,
  },

  onLoad() {
    this.loadProfile();
  },

  async loadProfile() {
    this.setData({ status: "loading", errorMessage: "" });
    try {
      const profile = await getMyUserProfile();
      this.setData({
        status: "normal",
        displayName: profile.displayName || DEFAULT_PROFILE.displayName,
        savedDisplayName: profile.displayName || DEFAULT_PROFILE.displayName,
        savedAvatarFileId: profile.avatarFileId || "",
        avatarPreview: profile.avatarFileId || "",
        pendingAvatarPath: "",
      });
    } catch (error) {
      console.error("load settings profile failed", error);
      this.setData({
        status: "error",
        errorMessage: "个人资料暂时无法加载，请稍后重试",
      });
    }
  },

  async onPullDownRefresh() {
    try {
      const hasUnsavedChanges = this.data.pendingAvatarPath
        || this.data.displayName !== this.data.savedDisplayName;
      if (this.data.isSaving || hasUnsavedChanges) {
        wx.showToast({ title: "请先保存当前修改", icon: "none" });
        return;
      }
      await this.loadProfile();
    } finally {
      wx.stopPullDownRefresh();
    }
  },

  onInputName(event: { detail?: { value?: string } }) {
    this.setData({ displayName: (event.detail?.value || "").slice(0, 20) });
  },

  onChooseAvatar(event: { detail?: { avatarUrl?: string } }) {
    const avatarUrl = event.detail?.avatarUrl || "";
    if (!avatarUrl) return;
    this.setData({ avatarPreview: avatarUrl, pendingAvatarPath: avatarUrl });
  },

  async onSave() {
    if (this.data.isSaving) return;
    const displayName = this.data.displayName.trim();
    if (!displayName) {
      wx.showToast({ title: "请输入昵称", icon: "none" });
      return;
    }

    this.setData({ isSaving: true });
    try {
      let avatarFileId = this.data.savedAvatarFileId;
      if (this.data.pendingAvatarPath) {
        const uploadResult = await uploadUserMedia(this.data.pendingAvatarPath, "AVATAR");
        await setMyAvatar(uploadResult.id);
        avatarFileId = "";
      }

      const profile = await updateMyUserProfile(displayName, avatarFileId);
      this.setData({
        displayName: profile.displayName,
        savedDisplayName: profile.displayName,
        savedAvatarFileId: profile.avatarFileId,
        avatarPreview: profile.avatarFileId,
        pendingAvatarPath: "",
      });
      wx.showToast({ title: "已保存", icon: "success" });
    } catch (error) {
      console.error("save user profile failed", error);
      wx.showToast({ title: "保存失败，请重试", icon: "none" });
    } finally {
      this.setData({ isSaving: false });
    }
  },
});
