import type { Canteen, Floor } from '../data/models';

export interface MultiFilter {
  canteenIds: string[];
  floorsByCanteen: Record<string, string[]>;
  categoryIds: string[];
  budgetId: string;
}
export type FilterSection = 'scope' | 'category' | 'budget';
export interface FilterOption { id: string; label: string; }
export const WINDOW_FILTER_CATEGORIES: FilterOption[] = [
  { id: 'rice', label: '饭' }, { id: 'noodles', label: '粉面' },
  { id: 'snack', label: '小吃' }, { id: 'dessert', label: '甜品' },
  { id: 'drink', label: '饮品' }, { id: 'other', label: '其他' },
];
export const DISH_FILTER_CATEGORIES: FilterOption[] = [
  { id: 'rice', label: '饭' }, { id: 'noodles', label: '粉面' },
  { id: 'snacks', label: '小吃' }, { id: 'drinks', label: '饮品' },
];
export const FILTER_BUDGETS: FilterOption[] = [
  { id: 'all', label: '不限' }, { id: 'under-10', label: '10元内' },
  { id: 'under-15', label: '15元内' }, { id: 'under-20', label: '20元内' },
  { id: 'under-30', label: '30元内' },
];
const LEGACY_BUDGETS: FilterOption[] = [{ id: '10-20', label: '10–20元' }, { id: 'over-20', label: '20元以上' }];
export const emptyFilter = (): MultiFilter => ({ canteenIds: [], floorsByCanteen: {}, categoryIds: [], budgetId: 'all' });
const unique = (values: string[] = []) => Array.from(new Set(values.filter(Boolean)));
export const allowsFloors = (mode: string) => ['home', 'search', 'random'].includes(mode);
export const filterCategories = (mode: string): FilterOption[] => mode === 'home' ? WINDOW_FILTER_CATEGORIES
  : mode === 'random' || mode === 'reputation' ? DISH_FILTER_CATEGORIES : [];
export const budgetLabel = (id: string) => [...FILTER_BUDGETS, ...LEGACY_BUDGETS].find(item => item.id === id)?.label || '不限';
export const hasFloorFilter = (value: MultiFilter) => value.canteenIds.some(id => (value.floorsByCanteen[id] || []).length > 0);

/** Page-local state. An empty selection always means unrestricted, not zero results. */
export function normalizeFilter(value: MultiFilter = emptyFilter(), mode: string, fixedCanteenId = ''): MultiFilter {
  const canteenIds = fixedCanteenId ? [fixedCanteenId] : unique(value.canteenIds);
  const floorsByCanteen: Record<string, string[]> = {};
  if (allowsFloors(mode)) canteenIds.forEach(id => {
    const floors = unique(value.floorsByCanteen?.[id]);
    if (floors.length) floorsByCanteen[id] = floors;
  });
  const categories = filterCategories(mode);
  const categoryIds = unique((value.categoryIds || []).map(id => mode === 'random' && id === 'rice-noodles' ? 'noodles' : id))
    .filter(id => categories.some(item => item.id === id));
  const budgetId = mode === 'random' && [...FILTER_BUDGETS, ...LEGACY_BUDGETS].some(item => item.id === value.budgetId) ? value.budgetId : 'all';
  return { canteenIds, floorsByCanteen, categoryIds, budgetId };
}
export function clearFilterSection(value: MultiFilter, section: string, mode: string, fixedCanteenId = ''): MultiFilter {
  const result = normalizeFilter(value, mode, fixedCanteenId);
  if (section === 'scope') { result.canteenIds = fixedCanteenId ? [fixedCanteenId] : []; result.floorsByCanteen = {}; }
  if (section === 'floors') result.floorsByCanteen = {};
  if (section === 'category') result.categoryIds = [];
  if (section === 'budget') result.budgetId = 'all';
  return result;
}
export function filterQuery(value: MultiFilter) {
  return { scopes: JSON.stringify(unique(value.canteenIds).sort().map(canteenId => ({
    canteenId, floorIds: unique(value.floorsByCanteen[canteenId]).sort(),
  }))) };
}
/** Keep the existing server category contract, but show just one noodles option. */
export function randomCategoryQuery(value: MultiFilter): string {
  return unique(value.categoryIds.reduce((ids, id) => ids.concat(id === 'noodles' ? ['noodles', 'rice-noodles'] : [id]), [] as string[])).sort().join(',');
}
export function matchesWindowFilter(item: { canteenId: string; floorId: string; primaryCategory?: string }, value: MultiFilter) {
  const floors = value.floorsByCanteen[item.canteenId] || [];
  return (!value.canteenIds.length || value.canteenIds.includes(item.canteenId))
    && (!floors.length || floors.includes(item.floorId))
    && (!value.categoryIds.length || value.categoryIds.includes(item.primaryCategory || 'other'));
}
export function hasRealFloors(canteen: Canteen): boolean {
  return !/东澜岸/.test(`${canteen.name} ${canteen.shortName || ''}`) && (!canteen.floorIds || canteen.floorIds.length > 1);
}
export interface FilterChip { id: FilterSection; label: string; }
export function describeFilter(value: MultiFilter, mode: string, canteens: Canteen[] = [], floors: Floor[] = [], fixedCanteenId = '') {
  const d = normalizeFilter(value, mode, fixedCanteenId);
  const names = d.canteenIds.map(id => {
    const canteen = canteens.find(item => item.id === id);
    const name = canteen?.shortName || canteen?.name || '已选食堂';
    const selected = d.floorsByCanteen[id] || [];
    const floorNames = selected.map(fid => floors.find(floor => floor.id === fid && floor.canteenId === id)?.name).filter(Boolean);
    return name + (selected.length ? '·' + (floorNames.length === selected.length ? floorNames.join('、') : `${selected.length}个楼层`) : '');
  });
  const scopeLabel = names.join('、') || '全部食堂';
  const categoryLabel = filterCategories(mode).filter(item => d.categoryIds.includes(item.id)).map(item => item.label).join('、');
  const chips: FilterChip[] = [];
  if ((d.canteenIds.length && !fixedCanteenId) || hasFloorFilter(d)) chips.push({ id: 'scope', label: scopeLabel });
  if (categoryLabel) chips.push({ id: 'category', label: categoryLabel });
  if (d.budgetId !== 'all') chips.push({ id: 'budget', label: budgetLabel(d.budgetId) });
  return { scopeLabel, categoryLabel: categoryLabel || '全部分类', budgetLabel: budgetLabel(d.budgetId), chips,
    summary: chips.map(item => item.label).join(' · ') || '不限', hasFloors: hasFloorFilter(d) };
}
export interface FilterRequest {
  value: MultiFilter;
  mode: string;
  fixedCanteenId: string;
  focus?: FilterSection;
  apply: (value: MultiFilter, summary: string) => void;
}
