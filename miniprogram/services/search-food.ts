import { Canteen, DishFeedItem, SearchResultGroups, Stall } from "../data/models";

export type SearchRead = <T>(path: string, query?: Record<string, string | undefined>) => Promise<T>;
type ScopedSearchResult = SearchResultGroups & { scopeCanteenId?: string; scopeFloorId?: string };
type CatalogStall = Stall & { floorName?: string };

/** 旧搜索接口会静默忽略 canteenId；只有明确确认范围后才使用它的截断结果。 */
export async function searchFood(
  keyword: string,
  canteenId: string | undefined,
  read: SearchRead,
  readCatalog: SearchRead = read,
  floorId?: string,
): Promise<SearchResultGroups> {
  if (floorId && !canteenId) throw new Error("筛选楼层前请选择食堂");
  const result = await read<ScopedSearchResult>("/search", { q: keyword, canteenId, ...(floorId ? { floorId } : {}) });
  if (!canteenId || (result.scopeCanteenId === canteenId && (!floorId || result.scopeFloorId === floorId))) return result;

  // 从完整的单食堂目录查找，再截取；绝不在全校前 20 条结果上过滤。
  const [dishCatalog, stallCatalog, canteen] = await Promise.all([
    readCatalog<DishFeedItem[]>("/dishes", { canteenId }),
    readCatalog<CatalogStall[]>("/stalls", { canteenId }),
    readCatalog<Canteen>(`/canteens/${encodeURIComponent(canteenId)}`),
  ]);
  const query = keyword.toLocaleLowerCase();
  const matches = (item: { canteenId: string; floorId: string; name: string }) => (
    item.canteenId === canteenId && (!floorId || item.floorId === floorId) && item.name.toLocaleLowerCase().includes(query)
  );
  const byId = (a: { id: string }, b: { id: string }) => a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
  const dishes = dishCatalog.filter(matches).sort(byId).slice(0, 20);
  const stalls = stallCatalog.filter(matches).sort(byId).slice(0, 20).map((stall) => ({
    id: stall.id,
    name: stall.name,
    description: stall.description,
    canteenName: canteen.name,
    floorName: stall.floorName || "未知楼层",
    address: stall.address || "",
    locationText: stall.address?.trim() || `${canteen.name} · ${stall.floorName || "未知楼层"}`,
  }));
  return { dishes, stalls, total: dishes.length + stalls.length };
}
