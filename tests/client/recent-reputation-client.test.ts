import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createReputationBoardCache, REPUTATION_CACHE_TTL_MS, RECENT_REPUTATION_UNAVAILABLE } from '../../miniprogram/services/reputation-board.js'
import type { ReputationFeedPage, ReputationPeriod } from '../../miniprogram/data/models.js'

const dish = (id: string, n = 3, canteen = 'south', category = '粉面') => ({ id, name: id, tags: [], canteenId: canteen, category, price: 12, averageRating: 4, ratingCount: n, rankScore: 4, commentCount: 0 }) as any
const page = (period: ReputationPeriod = 'recent', items = [dish('a')]): ReputationFeedPage => ({ period, items, hasMore: false, minimumRatings: period === 'recent' ? 3 : 1, windowStart: period === 'recent' ? '2026-09-07T00:00:00Z' : null, generatedAt: '2026-10-07T00:00:00Z' })
function deferred<T>() { let resolve!: (value: T) => void; const promise = new Promise<T>(done => { resolve = done }); return { promise, resolve } }

describe('whole-board cache, not catalog stale cache', () => {
  it('deduplicates requests, isolates periods and namespaces, expires at 5 minutes', async () => {
    let now = 1000
    const load = vi.fn(async ({ period }: { period: ReputationPeriod }) => page(period))
    const cache = createReputationBoardCache(load, () => now)
    await Promise.all([cache.get('recent', 'prod'), cache.get('recent', 'prod')]); expect(load).toHaveBeenCalledOnce()
    now += REPUTATION_CACHE_TTL_MS - 1; await cache.get('recent', 'prod'); expect(load).toHaveBeenCalledOnce()
    await cache.get('all', 'prod'); expect(load).toHaveBeenCalledTimes(2)
    now += 1; await cache.get('recent', 'prod'); expect(load).toHaveBeenCalledTimes(3)
    await cache.get('recent', 'local'); expect(load).toHaveBeenCalledTimes(4)
  })
  it('never falls back to stale boards offline; manual refresh really requests data', async () => {
    const load = vi.fn(async () => page()); const cache = createReputationBoardCache(load)
    await cache.get('recent', 'prod'); load.mockRejectedValueOnce(Error('offline'))
    await expect(cache.get('recent', 'prod', true)).rejects.toThrow('offline')
    expect((await cache.get('recent', 'prod')).items).toHaveLength(1); expect(load).toHaveBeenCalledTimes(3)
  })
  it('rejects old backend lifetime responses rather than relabeling them recent', async () => {
    const load = vi.fn(async () => ({ items: [], hasMore: false })); const cache = createReputationBoardCache(load)
    await expect(cache.get('recent', 'prod')).rejects.toThrow(RECENT_REPUTATION_UNAVAILABLE)
    expect((await cache.get('all', 'prod')).items).toEqual([])
  })
  it('loads all pages once, deduplicates overlapping dishes and rejects a repeating cursor', async () => {
    const load = vi.fn().mockResolvedValueOnce({ ...page(), hasMore: true, nextCursor: '80' }).mockResolvedValueOnce(page('recent', [dish('a'), dish('b')]))
    const cache = createReputationBoardCache(load)
    expect((await cache.get('recent', 'prod')).items.map(d => d.id)).toEqual(['a', 'b'])
    expect(load.mock.calls[1]![0]).toMatchObject({ cursor: '80', period: 'recent', limit: 80 })
    load.mockResolvedValue({ ...page(), hasMore: true, nextCursor: '80' })
    await expect(cache.get('recent', 'prod', true)).rejects.toThrow('游标异常')
  })
  it('does not let a pre-mutation in-flight result repopulate the cache', async () => {
    const old = deferred<ReputationFeedPage>()
    const load = vi.fn().mockReturnValueOnce(old.promise).mockResolvedValue(page('recent', [dish('new')]))
    const cache = createReputationBoardCache(load)
    const request = cache.get('recent', 'prod'); cache.invalidate()
    await cache.get('recent', 'prod'); old.resolve(page('recent', [dish('old')])); await request
    expect((await cache.get('recent', 'prod')).items[0]!.id).toBe('new'); expect(load).toHaveBeenCalledTimes(2)
  })
})

function loadModule(path: string, globals: Record<string, unknown> = {}) {
  const exports: Record<string, any> = {}
  const source = readFileSync(new URL('../../miniprogram/' + path, import.meta.url), 'utf8')
  runInNewContext(ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2017 } }).outputText,
    { exports, require: () => ({}), Date, Error, console: { error: vi.fn() }, ...globals })
  return exports
}
function component() {
  let def: any; let revision = 0
  const wx = { showModal: vi.fn(), navigateTo: vi.fn() }
  const getReputationBoard = vi.fn(async (period: ReputationPeriod, _refresh?: boolean): Promise<any> => ({ period, items: [dish('a'), dish('b', 1)], fetchedAt: Date.now() }))
  const service = { getCanteens: vi.fn(async () => [{ id: 'south', name: '南苑' }, { id: 'north', name: '北苑' }]), getReputationBoard,
    getReputationRevision: () => revision, REPUTATION_CACHE_TTL_MS, RECENT_REPUTATION_UNAVAILABLE }
  const classification = loadModule('data/dish-classification.ts')
  const filters = loadModule('services/multi-filter.ts')
  loadModule('pages/reputation/reputation.ts', { wx, Behavior: (value: any) => { def = value; return value }, require: (path: string) => path.includes('food-data-service') ? service : path.includes('multi-filter') ? filters : classification })
  const instance: any = { data: structuredClone(def.data), setData(patch: object) { Object.assign(this.data, patch) } }
  for (const [key, value] of Object.entries(def.methods)) instance[key] = (value as Function).bind(instance)
  return { instance, def, wx, service, mutate: () => { revision += 1 } }
}
describe('recent ranking component', () => {
  afterEach(() => vi.useRealTimers())
  it('starts recent; low samples are unnumbered and scoped ranks are recalculated', async () => {
    const { instance: c, service } = component()
    service.getReputationBoard.mockResolvedValueOnce({ items: [dish('a'), dish('n', 5, 'north'), dish('b', 1)], fetchedAt: Date.now() })
    await c.loadReputation(); expect(c.data.selectedPeriod).toBe('recent')
    expect(c.data.visibleDishes.map((d: any) => d.rank)).toEqual([1, 2, 0])
    c.onApplyMultiFilter({ detail: { value: { ...c.data.multiFilter, canteenIds: ['south'] }, summary: '南苑' } })
    expect(c.data.visibleDishes.map((d: any) => d.rank)).toEqual([1, 0]); expect(c.data.visibleDishes[1].provisionalStart).toBe(true)
    c.onTapDish({ currentTarget: { dataset: { id: 'a' } } })
  })
  it('ignores late recent responses after switching to total; preserves scope', async () => {
    const { instance: c, service } = component(); await c.loadReputation()
    c.onApplyMultiFilter({ detail: { value: { ...c.data.multiFilter, canteenIds: ['south'] }, summary: '南苑' } })
    const late = deferred<any>(); service.getReputationBoard.mockReturnValueOnce(late.promise)
    const request = c.loadReputation(); c.onViewAll()
    await vi.waitFor(() => expect(c.data.status).toBe('normal'))
    late.resolve({ items: [dish('late')], fetchedAt: Date.now() }); await request
    expect(c.data.selectedPeriod).toBe('all'); expect(c.data.multiFilter.canteenIds).toEqual(['south'])
    expect(c.data.visibleDishes.map((d: any) => d.id)).toEqual(['a', 'b'])
    expect(c.data.visibleDishes.map((d: any) => d.rank)).toEqual([1, 2])
  })
  it('shows genuine empty/unavailable states and offers total instead of fallback', async () => {
    const { instance: c, service } = component()
    service.getReputationBoard.mockResolvedValueOnce({ items: [], fetchedAt: Date.now() }); await c.loadReputation()
    expect(c.data.status).toBe('empty'); expect(c.data.selectedPeriod).toBe('recent')
    service.getReputationBoard.mockRejectedValueOnce(Error(RECENT_REPUTATION_UNAVAILABLE)); await c.loadReputation()
    expect(c.data.status).toBe('error'); expect(c.data.errorMessage).toContain('查看总榜')
    c.onViewAll(); await vi.waitFor(() => expect(c.data.status).toBe('normal'))
    expect(c.data.selectedPeriod).toBe('all')
  })
  it('refreshes on rating mutation/TTL and bypasses cache on pull; ignores detached responses', async () => {
    vi.useFakeTimers({ toFake: ['Date'] }); vi.setSystemTime(new Date('2026-10-07'))
    const { instance: c, def, service, mutate } = component(); await c.loadReputation()
    c.onTabActivated(); expect(service.getReputationBoard).toHaveBeenCalledOnce()
    mutate(); c.onTabActivated(); await vi.waitFor(() => { expect(service.getReputationBoard).toHaveBeenCalledTimes(2); expect(c.data.status).toBe('normal') })
    vi.setSystemTime(Date.now() + REPUTATION_CACHE_TTL_MS); c.onTabActivated()
    await vi.waitFor(() => expect(service.getReputationBoard).toHaveBeenCalledTimes(3))
    await c.refreshForPullDown(); expect(service.getReputationBoard).toHaveBeenLastCalledWith('recent', true)
    const late = deferred<any>(); service.getReputationBoard.mockReturnValueOnce(late.promise)
    const request = c.loadReputation(); def.lifetimes.detached.call(c)
    late.resolve({ items: [dish('late')], fetchedAt: Date.now() }); await request
    expect(c.data.visibleDishes).toEqual([])
  })
  it('reloads rather than displaying a response invalidated during a mutation', async () => {
    const { instance: c, service, mutate } = component()
    const late = deferred<any>(); service.getReputationBoard.mockReturnValueOnce(late.promise)
    const request = c.loadReputation(); mutate()
    late.resolve({ items: [dish('old')], fetchedAt: Date.now() }); await request
    expect(service.getReputationBoard).toHaveBeenCalledTimes(2)
    expect(c.data.visibleDishes[0].id).toBe('a')
  })
  it('keeps merged noodles classification and renders a scoped empty result without losing controls', async () => {
    const { instance: c, service } = component()
    service.getReputationBoard.mockResolvedValueOnce({ items: [dish('a', 3, 'south', '面食'), dish('b', 1, 'south', '粉面')], fetchedAt: Date.now() })
    await c.loadReputation()
    c.onApplyMultiFilter({ detail: { value: { ...c.data.multiFilter, categoryIds: ['noodles'] }, summary: '粉面' } })
    expect(c.data.visibleDishes).toHaveLength(2)
    c.onApplyMultiFilter({ detail: { value: { ...c.data.multiFilter, canteenIds: ['north'] }, summary: '北苑·粉面' } })
    expect(c.data.visibleDishes).toEqual([]); expect(c.data.status).toBe('normal')
  })
  it('unions selected halls/categories, keeps board order and does not request another board', async () => {
    const { instance: c, service } = component()
    service.getReputationBoard.mockResolvedValueOnce({ items: [dish('a', 4), dish('b', 5, 'north', '盖饭'), dish('c', 4, 'east'), dish('d', 4, 'south', '奶茶')], fetchedAt: Date.now() })
    await c.loadReputation()
    c.onApplyMultiFilter({ detail: { value: { ...c.data.multiFilter, canteenIds: ['south', 'north'], categoryIds: ['noodles', 'rice'], floorsByCanteen: {south: ['s1']} }, summary: '' } })
    expect(c.data.visibleDishes.map((d: any) => d.id)).toEqual(['a', 'b'])
    expect(c.data.multiFilter.floorsByCanteen).toEqual({})
    expect(service.getReputationBoard).toHaveBeenCalledOnce()
  })
  it('does not extend cached board age merely because the component remounts', async () => {
    vi.useFakeTimers({ toFake: ['Date'] }); vi.setSystemTime(new Date('2026-10-07'))
    const { instance: c, service } = component()
    service.getReputationBoard.mockResolvedValueOnce({ items: [dish('a')], fetchedAt: Date.now() - REPUTATION_CACHE_TTL_MS + 1 })
    await c.loadReputation(); vi.setSystemTime(Date.now() + 1); c.onTabActivated()
    expect(service.getReputationBoard).toHaveBeenCalledTimes(2)
  })
})
