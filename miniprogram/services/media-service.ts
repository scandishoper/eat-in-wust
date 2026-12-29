import { apiUploadAuthenticated } from "./api-client";
import { privateMealEpoch, retainPrivateFile } from './private-meal-session';

export type MediaUploadState = "pending" | "uploading" | "success" | "failed";

export interface PendingMedia {
  /** 仅用于本地预览、重试与移除；实际上传路径由压缩流程决定。 */
  localPath: string;
  state: MediaUploadState;
  mediaId?: string;
  mealMediaId?: string;
}

const DIRECT_UPLOAD_MAX_BYTES = 500 * 1024;
const MEDIUM_IMAGE_MAX_BYTES = 2 * 1024 * 1024;
const MEDIUM_IMAGE_QUALITY = 75;
const LARGE_IMAGE_QUALITY = 60;

async function getLocalFileSize(filePath: string): Promise<number> {
  const fileInfo = await wx.getFileInfo({ filePath });
  return fileInfo.size;
}

function getCompressionQuality(size: number): number | undefined {
  if (size <= DIRECT_UPLOAD_MAX_BYTES) return undefined;
  return size <= MEDIUM_IMAGE_MAX_BYTES ? MEDIUM_IMAGE_QUALITY : LARGE_IMAGE_QUALITY;
}

function shouldLogMediaCompression(): boolean {
  try {
    return wx.getAccountInfoSync().miniProgram.envVersion !== "release";
  } catch (_error) {
    return false;
  }
}

/**
 * 评论媒体仅在客户端进行至多一次有损压缩。原始本地路径继续服务预览和重试，
 * 但上传始终使用本次得到的最终文件；头像不走此函数。
 */
async function compressAndUploadImage(
  localPath: string,
  purpose: "COMMENT" | "CATALOG_SUBMISSION" | "MEAL_RECORD",
): Promise<{ id: string }> {
  const epoch = privateMealEpoch();
  const originalSize = await getLocalFileSize(localPath);
  const quality = getCompressionQuality(originalSize);
  let uploadPath = localPath;
  let compressedSize: number | undefined;

  if (quality !== undefined) {
    try {
      const result = await wx.compressImage({ src: localPath, quality });
      if (!result.tempFilePath) throw new Error("压缩后未返回图片");
      uploadPath = result.tempFilePath;
      if (purpose === 'MEAL_RECORD' && !retainPrivateFile(uploadPath, epoch)) throw new Error('PRIVATE_SESSION_CHANGED');
      compressedSize = await getLocalFileSize(uploadPath).catch(() => undefined);
    } catch (error) {
      // 不回退上传原图，避免超大文件绕过本次客户端优化。
      if (shouldLogMediaCompression()) {
        console.warn("[media] comment image compression failed", {
          originalSize,
          quality,
        });
      }
      throw new Error("图片压缩失败，请重试或重新选择图片");
    }
  }

  // 仅供开发排查体积优化，不记录身份、token 或本地路径。
  if (shouldLogMediaCompression()) {
    console.info("[media] comment image upload preparation", {
      originalSize,
      compressedSize,
      compressionPerformed: quality !== undefined,
    });
  }

  if (purpose === 'MEAL_RECORD' && epoch !== privateMealEpoch()) throw new Error('PRIVATE_SESSION_CHANGED');
  return apiUploadAuthenticated<{ id: string }>("/media/uploads", uploadPath, { purpose });
}

export async function compressAndUploadCommentImage(localPath: string): Promise<{ id: string }> {
  return compressAndUploadImage(localPath, "COMMENT");
}

export function compressAndUploadMealImage(localPath: string): Promise<{ id: string }> {
  return compressAndUploadImage(localPath, 'MEAL_RECORD');
}

/** 投稿照片沿用评论图片的压缩策略，但使用独立 purpose 保持审核与公开访问隔离。 */
export async function compressAndUploadCatalogSubmissionImage(localPath: string): Promise<{ id: string }> {
  return compressAndUploadImage(localPath, "CATALOG_SUBMISSION");
}
