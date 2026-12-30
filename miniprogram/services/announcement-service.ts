import { storagePrefix } from "../config/target";
import { Announcement } from "../data/models";
import { resolveApiUrl } from "../config/food-data";
import { apiGet } from "./api-client";

const ANNOUNCEMENT_DISMISSALS_STORAGE_KEY = storagePrefix + "eat-in-wust-announcement-dismissals-v1";
const MAX_STORED_DISMISSALS = 50;
export const DEFAULT_ANNOUNCEMENT_HERO_IMAGE =
  "/images/demo-meal.png";

function dismissalId(announcement: Pick<Announcement, "id" | "version">): string {
  return `${announcement.id}:${announcement.version}`;
}

function readDismissals(): string[] {
  try {
    const value = wx.getStorageSync(ANNOUNCEMENT_DISMISSALS_STORAGE_KEY);
    if (!Array.isArray(value)) return [];
    return value.filter((item): item is string => typeof item === "string" && Boolean(item));
  } catch (error) {
    console.warn("读取公告提醒偏好失败", error);
    return [];
  }
}

function resolveAnnouncementImageUrl(value: string): string {
  if (value === DEFAULT_ANNOUNCEMENT_HERO_IMAGE) return value;
  if (!value) return "";
  return resolveApiUrl(value);
}

function resolveAnnouncement(announcement: Announcement): Announcement {
  return {
    ...announcement,
    heroImageUrl: resolveAnnouncementImageUrl(announcement.heroImageUrl),
  };
}

export async function getActiveAnnouncement(): Promise<Announcement | null> {
  const announcement = await apiGet<Announcement | null>("/announcements/active");
  return announcement ? resolveAnnouncement(announcement) : null;
}

export async function getAnnouncements(limit = 20): Promise<Announcement[]> {
  const response = await apiGet<{ items: Announcement[] }>("/announcements", { limit });
  return Array.isArray(response.items) ? response.items.map(resolveAnnouncement) : [];
}

export async function getAnnouncementById(id: string): Promise<Announcement> {
  return resolveAnnouncement(await apiGet<Announcement>(`/announcements/${encodeURIComponent(id)}`));
}

export function isAnnouncementDismissed(
  announcement: Pick<Announcement, "id" | "version">,
): boolean {
  return readDismissals().includes(dismissalId(announcement));
}

export function dismissAnnouncement(
  announcement: Pick<Announcement, "id" | "version">,
): boolean {
  const id = dismissalId(announcement);
  const dismissals = [id, ...readDismissals().filter((item) => item !== id)]
    .slice(0, MAX_STORED_DISMISSALS);
  try {
    wx.setStorageSync(ANNOUNCEMENT_DISMISSALS_STORAGE_KEY, dismissals);
    return true;
  } catch (error) {
    console.warn("保存公告提醒偏好失败", error);
    return false;
  }
}
