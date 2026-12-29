export type PageStatus = "loading" | "empty" | "error" | "normal";

export type MealVerdict = 'GOOD' | 'NORMAL' | 'BAD';
export type MealPeriod = 'BREAKFAST' | 'LUNCH' | 'DINNER' | 'SNACK';
export interface MealPhoto { id: string; mealRecordId: string; thumbnailUrl: string; mediumUrl: string; displayUrl: string }
export interface MealRecord {
  id: string; dishId: string | null; sourceKind?: 'DISH' | 'STALL' | 'CUSTOM'; stallId?: string | null; customLocation?: string; dishName: string; canteenName: string; canteenId: string;
  floorName: string; stallName: string; locationText: string; price: number | null; unit: string;
  eatenAt: string; mealPeriod: MealPeriod | null; verdict: MealVerdict | null; note: string;
  linkedCommentId: string | null; commentStatus: 'PENDING_REVIEW' | 'PUBLISHED' | 'REJECTED' | 'DELETED' | null;
  createdAt: string; updatedAt: string; photos: MealPhoto[];
}
export interface MealInput { eatenAt?: string; mealPeriod?: MealPeriod | null; verdict?: MealVerdict | null; note?: string | null; mediaIds?: string[] }
export interface MealPage<T = MealRecord> { items: T[]; nextCursor: string | null }
export interface MealDishChoice { dishId: string; dishName: string; locationText: string }
export interface MealSourceInput { dishId?: string; stallId?: string; foodName?: string; shopName?: string; locationText?: string }
export interface MealFoodChoice extends Omit<MealDishChoice, 'dishId'> { dishId: string | null; recordId?: string; stallId?: string; shopName?: string; customLocation?: string; sourceKind?: string }
export interface CatalogLeadRequest { id: string; type: 'STALL' | 'DISH'; name: string; locationText: string; foodName: string; stallName: string; status: 'PENDING' | 'REVIEWING' | 'INCLUDED' | 'DEFERRED' | 'WITHDRAWN'; reviewNote: string; publishedDishId: string | null; publishedStallId: string | null; createdAt: string }
export interface MealOverview { month: string; total: number }
export interface MealSummary {
  month: string; total: number; good: number; normal: number; bad: number; distinctDishes: number;
  canteens: {name: string; count: number}[]; frequent: {name: string; count: number}[];
  photos: MealPhoto[]; notes: {id: string; note: string}[];
}

export interface Canteen {
  id: string;
  name: string;
  shortName: string;
  location: string;
  description: string;
  floorIds: string[];
}

export interface Floor {
  id: string;
  canteenId: string;
  name: string;
  level: number;
  description: string;
  stallIds: string[];
}

export interface Stall {
  id: string;
  canteenId: string;
  floorId: string;
  name: string;
  initial: string;
  category: string;
  /** 窗口主营类型；导入和迁移时必须明确写入。 */
  primaryCategory: StallPrimaryCategory;
  description: string;
  /** 可选实际地址；存在时位置展示优先于食堂/楼层派生文案。 */
  address?: string;
  openTime: string;
  rating: number | null;
  /** V2 PostgreSQL ratings 的评分人数。 */
  ratingCount?: number;
  /** 窗口口碑聚合，可在数据尚未录入时省略。 */
  reviewCount?: number;
  /** 仅由评分云函数维护的窗口评分总和，客户端不能直接写入。 */
  ratingTotal?: number;
  /** 窗口封面与简短标签均为可选内容字段。 */
  image?: string;
  /** 后端每日生成的评分最高且有合格封面的菜品候选；仅展示层使用。 */
  derivedCover?: DishCover | null;
  tags?: string[];
  dishIds: string[];
}

export type StallPrimaryCategory =
  | "rice"
  | "noodles"
  | "snack"
  | "dessert"
  | "drink"
  | "other";

export const STALL_PRIMARY_CATEGORY_LABELS: Record<StallPrimaryCategory, string> = {
  rice: "饭",
  noodles: "粉面",
  snack: "小吃",
  dessert: "甜点",
  drink: "饮品",
  other: "其他",
};

/** 首页等窗口浏览流使用的展示模型，位置由 service 补全而非页面自行关联查询。 */
export interface StallFeedItem extends Omit<Stall, "dishIds"> {
  primaryCategory: StallPrimaryCategory;
  floorName: string;
}

export interface StallFeedOptions {
  canteenId?: string;
  floorId?: string;
  primaryCategory?: StallPrimaryCategory;
}

export interface DishCover {
  mediaId: string;
  thumbnailUrl: string;
  mediumUrl: string;
  displayUrl: string;
}

export interface Dish {
  id: string;
  canteenId: string;
  floorId: string;
  stallId: string;
  name: string;
  initial: string;
  category: string;
  price: number;
  unit: string;
  tags: string[];
  description: string;
  /** 由后端统一媒体系统返回；缺失时继续使用旧静态 image fallback。 */
  cover?: DishCover | null;
  /** 菜品图为可选内容字段；缺失时由展示组件使用统一空媒体状态。 */
  image?: string;
  /** 同评分、同评价数时的人工菜单排序；缺失时按名称稳定排序。 */
  sortOrder?: number;
}

/** 服务端按页拼装的菜品浏览卡片，页面不再自行下载全量位置与口碑数据。 */
export interface DishFeedItem extends Dish {
  canteenName: string;
  stallName: string;
  floorName: string;
  stallAddress?: string;
  locationText: string;
  image?: string;
  rating: number | null;
  /** V2 PostgreSQL ratings 的真实评分人数。 */
  ratingCount?: number;
  reviewCount: number;
}

/** 菜品详情主体的聚合读取结果；评论作为独立的延迟加载数据返回。 */
export interface DishDetailData extends DishFeedItem {}

export interface DishFeedPage {
  items: DishFeedItem[];
  nextCursor?: string;
  hasMore: boolean;
}

export interface DishFeedOptions {
  canteenId?: string;
  browseCategory?: string;
  cursor?: string;
  limit?: number;
}

/**
 * V2 口碑榜卡片：评分与评论各自有明确语义，不能再复用旧 reviewCount。
 * averageRating / ratingCount 来自所选时间范围的 ratings。
 * commentCount 始终是累计公开评论数，仅总榜展示/作为末级同分依据。
 */
export interface ReputationFeedItem extends Omit<DishFeedItem, "rating" | "reviewCount"> {
  averageRating: number;
  ratingCount: number;
  commentCount: number;
  rankScore: number;
  isRanked?: boolean;
}

export type ReputationPeriod = "recent" | "all";

export interface ReputationFeedPage {
  items: ReputationFeedItem[];
  nextCursor?: string;
  hasMore: boolean;
  /** Older servers omit these fields; their response is lifetime-only. */
  period?: ReputationPeriod;
  windowStart?: string | null;
  generatedAt?: string;
  minimumRatings?: number;
}

export interface RandomDishOptions {
  canteenId?: string;
  floorId?: string;
  /** 多个分类按并集筛选；service 会编码为兼容旧接口的 browseCategory CSV。 */
  browseCategories?: string[];
  /** 保留单分类调用兼容。 */
  browseCategory?: string;
  budgetId?: "all" | "under-10" | "10-20" | "over-20";
  excludeDishId?: string;
}

/** 云函数维护的菜品口碑聚合；客户端仅消费，不直接写入。 */
export interface DishReputation {
  id: string;
  dishId: string;
  ratingAverage: number;
  reviewCount: number;
  updatedAt: number;
  /** 服务端维护的读取优化字段；客户端不参与写入。 */
  canteenId?: string;
  category?: string;
  rankScore?: number;
}

/**
 * V2 评分的公开读取模型。
 * 存储层的 userId / ownerOpenId 只由云函数使用，不能返回到客户端。
 */
export interface DishRating {
  dishId: string;
  stallId: string;
  score: number;
  createdAt: number;
  updatedAt: number;
}

export type CommentStatus = "pending" | "approved" | "rejected" | "deleted";

/** V2 评论的公开读取模型；ratingSnapshot 是发布当时的评分历史快照。 */
export interface DishComment {
  id: string;
  dishId: string;
  stallId: string;
  content: string;
  /** 评论列表使用适合当前页面的派生图片；与 images 一一对应的原图仅用于点击预览。 */
  images: string[];
  imageDisplayUrls?: string[];
  ratingSnapshot: number;
  status: CommentStatus;
  authorLabel: string;
  /** 作者主动设置的公开头像媒体 ID；未设置时为空。 */
  authorAvatarFileId?: string;
  /** 作者当前经验；客户端仅用于映射公开等级和称号。旧接口可能缺失。 */
  authorExperience?: number;
  createdAt: number;
  updatedAt: number;
  isMine?: boolean;
  replyCount?: number;
  replyPreview?: CommentReply[];
  likeCount?: number;
  likedByMe?: boolean;
  /** Returned only by the authenticated author's own comments endpoint. */
  readCount?: number;
}

export interface CommentReply {
  id: string;
  commentId: string;
  replyToReplyId?: string;
  branchRootId?: string;
  isRootAuthor?: boolean;
  likeCount?: number;
  likedByMe?: boolean;
  content: string;
  status: CommentStatus;
  authorLabel: string;
  authorAvatarFileId?: string;
  replyToLabel: string;
  targetUnavailable: boolean;
  isMine: boolean;
  createdAt: number;
  updatedAt: number;
}

export interface CommentThreadPage {
  comment: PublicCommentFeedItem;
  items: CommentReply[];
  ownReplies: CommentReply[];
  ownNextCursor?: string;
  focusedReply?: CommentReply;
  nextCursor?: string;
  groups?: CommentReplyGroup[];
}

export interface CommentReplyGroup {
  id: string;
  root: CommentReply | null;
  items: CommentReply[];
  replyCount: number;
  nextCursor?: string;
}

export interface ReplyNotification {
  id: string;
  replyId: string;
  commentId: string;
  authorLabel: string;
  content: string;
  dishName: string;
  stallName: string;
  unread: boolean;
  createdAt: number;
}

/** 当前用户可编辑的公开资料；内部身份字段只保存在服务端。 */
export interface UserProfile {
  displayName: string;
  avatarFileId: string;
  updatedAt: number;
  /** 仅在已有登录态的公开读取中返回，用于隐藏自己的举报入口。 */
  isMine?: boolean;
}

/** “评价”主 Tab 的公开评论卡片，由服务端一次性拼装菜品和位置锚点。 */
export interface PublicCommentFeedItem extends DishComment {
  dishName: string;
  dishPrice: number;
  dishUnit: string;
  dishImage?: string;
  stallName: string;
  canteenId: string;
  canteenName: string;
  floorName: string;
  stallAddress?: string;
  locationText: string;
}

export interface PublicCommentFeedPage {
  items: PublicCommentFeedItem[];
  nextCursor?: string;
  hasMore: boolean;
}

export type CommentReportReason = "spam" | "misleading" | "inappropriate" | "other";

export const COMMENT_REPORT_REASON_LABELS: Record<CommentReportReason, string> = {
  spam: "广告或刷屏",
  misleading: "与实际不符",
  inappropriate: "不友善或不当内容",
  other: "其他问题",
};

/** 单道菜按 ratings 集合计算的统计，不从 comments 推导。 */
export interface DishRatingSummary {
  dishId: string;
  ratingAverage: number | null;
  ratingCount: number;
}

/** 新评分体系的窗口汇总；ratingCount 与评论数量严格分离。 */
export interface StallRatingSummaryV2 {
  stallId: string;
  ratingAverage: number | null;
  ratingCount: number;
  ratingBreakdown: RatingBreakdownItem[];
}

/** 一位微信用户对同一道菜的一条可更新评价。 */
export interface DishReview {
  id: string;
  dishId: string;
  /** 新评价由云函数从可信 Dish 关系写入；旧记录可能暂时缺失。 */
  stallId?: string;
  rating: number;
  content: string;
  authorLabel: string;
  status?: "approved" | "pending" | "rejected";
  images?: string[];
  likeCount?: number;
  /** 服务端从作者 experience 缓存中读取；不暴露 OPENID。 */
  authorExperience?: number;
  createdAt: number;
  updatedAt: number;
}

/** 窗口评论流在 service 层批量关联菜品名称后的展示数据。 */
export interface StallReviewItem extends DishReview {
  dishName: string;
}

export interface RatingBreakdownItem {
  rating: number;
  count: number;
  percentage: number;
}

/** 基于窗口下全部 approved 评论计算，绝不平均各菜品的平均分。 */
export interface StallRatingSummary {
  ratingAverage: number | null;
  reviewCount: number;
  ratingBreakdown: RatingBreakdownItem[];
}

export interface StallReviewFeed {
  reviews: StallReviewItem[];
  summary: StallRatingSummary;
}

export interface UserExperienceProfile {
  experience: number;
  reviewCount: number;
}

export interface SubmitDishReviewInput {
  dishId: string;
  rating: number;
  content?: string;
}

export interface SubmitDishReviewResult {
  review: DishReview;
  reputation: DishReputation;
  profile: UserExperienceProfile;
  experienceAwarded: number;
}

export interface CreateDishCommentInput {
  dishId: string;
  content: string;
  images?: string[];
}

export interface StallSearchResult {
  id: string;
  name: string;
  description: string;
  canteenName: string;
  floorName: string;
  address?: string;
  /** 新接口提供；旧后端缺失时客户端退回食堂与楼层。 */
  locationText?: string;
}

export interface DishSearchResult {
  id: string;
  name: string;
  initial: string;
  price: number;
  unit: string;
  stallName: string;
  floorName?: string;
  stallAddress?: string;
  /** 新接口提供；旧后端缺失时卡片仍显示窗口名。 */
  locationText?: string;
  cover?: DishCover | null;
  image?: string;
  /** 后端渐进增强字段；旧接口缺少时，搜索页按暂无评分展示。 */
  rating?: number | null;
  ratingCount?: number;
}

export interface SearchResultGroups {
  stalls: StallSearchResult[];
  dishes: DishSearchResult[];
  total: number;
  /** Absent on older servers: do not claim exact totals or offer pagination. */
  searchVersion?: number;
  dishPage?: SearchPageInfo;
  stallPage?: SearchPageInfo;
}

export interface SearchPageInfo { total: number; nextOffset: number | null; }
export interface SearchPageOptions { type?: 'dishes' | 'stalls'; offset?: number; limit?: number; }

export type CatalogSubmissionType = "STALL" | "DISH";
export type CatalogSubmissionStatus = "PENDING_REVIEW" | "APPROVED" | "REJECTED" | "DUPLICATE";

export type CreateCatalogSubmissionInput =
  | {
      type: "STALL";
      floorId: string;
      name: string;
      primaryCategory: StallPrimaryCategory;
      openTime?: string;
      description?: string;
      mediaIds: string[];
    }
  | {
      type: "DISH";
      stallId: string;
      name: string;
      category?: string;
      priceText: string;
      unit?: string;
      description?: string;
      mediaIds: string[];
    };

export interface CatalogSubmissionReceipt {
  id: string;
  type: CatalogSubmissionType;
  status: CatalogSubmissionStatus;
  createdAt: string;
}

export interface MyCatalogSubmission {
  id: string;
  type: CatalogSubmissionType;
  status: CatalogSubmissionStatus;
  name: string;
  priceText?: string | null;
  reviewNote?: string | null;
  canteenId: string;
  canteenName: string;
  floorId: string;
  floorName: string;
  stallId?: string | null;
  stallName?: string | null;
  mediaCount: number;
  createdAt: string;
  reviewedAt?: string | null;
}

/** Public product notice. Dismissal is scoped to `id + version`, never global. */
export interface Announcement {
  id: string;
  version: number;
  title: string;
  summary: string;
  content: string;
  heroImageUrl: string;
  popupEnabled: boolean;
  showCommunityGroup: boolean;
  publishedAt: string;
}
/** Public homepage snapshot; never contains private journal/session data. */
export interface HomeFeed {
  schemaVersion: 1;
  version: string;
  scope: string;
  recommendationMode: 'AUTO' | 'MANUAL' | 'MIXED' | 'LEGACY';
  recommendations: DishFeedItem[];
  stalls: StallFeedItem[];
}
