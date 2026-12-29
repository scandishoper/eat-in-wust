/**
 * 客户端只负责把服务端返回的 experience 映射为展示等级与头衔。
 * 经验累计与每日上限由服务端账本执行；客户端仅做等级和头衔展示。
 */
export interface ExperienceLevel {
  level: number;
  title: string;
  minExperience: number;
  nextLevelExperience?: number;
  hidden?: boolean;
}

export interface ExperienceProgress {
  experience: number;
  level: ExperienceLevel;
  nextLevel: ExperienceLevel | null;
  progressPercent: number;
  remainingExperience: number;
  isMaxLevel: boolean;
}

export const EXPERIENCE_LEVELS: ExperienceLevel[] = [
  { level: 1, title: "饱腹工具人", minExperience: 0, nextLevelExperience: 20 },
  { level: 2, title: "干饭积极分子", minExperience: 20, nextLevelExperience: 60 },
  { level: 3, title: "觅食情报员", minExperience: 60, nextLevelExperience: 150 },
  { level: 4, title: "碳水研究员", minExperience: 150, nextLevelExperience: 300 },
  { level: 5, title: "味觉鉴定科科长", minExperience: 300, nextLevelExperience: 600 },
  { level: 6, title: "武科干饭祖师", minExperience: 600, hidden: true },
];

/** 仅用于经验说明弹窗；服务端奖励规则仍为唯一可信来源。 */
export const EXPERIENCE_RULE_COPY = {
  rating: "评分菜品 +2",
  review: "评价审核通过 +8",
  quality: "完整评价审核通过额外 +2",
  dailyCap: "每日普通贡献经验最高 30",
} as const;

function normalizeExperience(experience: number | null | undefined): number {
  if (typeof experience !== "number" || !Number.isFinite(experience)) {
    return 0;
  }
  return Math.max(0, Math.floor(experience));
}

export function getLevelByExperience(experience: number | null | undefined): ExperienceLevel {
  const safeExperience = normalizeExperience(experience);
  return EXPERIENCE_LEVELS
    .slice()
    .reverse()
    .find((level) => safeExperience >= level.minExperience) || EXPERIENCE_LEVELS[0];
}

export function getCurrentTitle(experience: number | null | undefined): string {
  return getLevelByExperience(experience).title;
}

/** 统一生成公开展示用的等级与称号文案。 */
export function formatExperienceTitle(experience: number | null | undefined): string {
  const level = getLevelByExperience(experience);
  return `T${level.level} · ${level.title}`;
}

export function getNextLevel(experience: number | null | undefined): ExperienceLevel | null {
  const currentLevel = getLevelByExperience(experience);
  return EXPERIENCE_LEVELS.find((level) => level.level === currentLevel.level + 1) || null;
}

export function getProgressToNextLevel(experience: number | null | undefined): ExperienceProgress {
  const safeExperience = normalizeExperience(experience);
  const level = getLevelByExperience(safeExperience);
  const nextLevel = getNextLevel(safeExperience);
  if (!nextLevel) {
    return {
      experience: safeExperience,
      level,
      nextLevel: null,
      progressPercent: 100,
      remainingExperience: 0,
      isMaxLevel: true,
    };
  }

  const range = Math.max(1, nextLevel.minExperience - level.minExperience);
  const progressPercent = Math.min(
    100,
    Math.max(0, ((safeExperience - level.minExperience) / range) * 100),
  );
  return {
    experience: safeExperience,
    level,
    nextLevel,
    progressPercent,
    remainingExperience: Math.max(0, nextLevel.minExperience - safeExperience),
    isMaxLevel: false,
  };
}
