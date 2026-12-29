import { describe, expect, it, vi } from 'vitest'
import { searchFood, type SearchRead } from '../../miniprogram/services/search-food.js'
import { pickRandomFloorDish } from '../../miniprogram/services/random-floor.js'
import type { DishFeedItem } from '../../miniprogram/data/models.js'

const dish = (id: string, overrides = {}) => ({ id, canteenId: 'south', floorId: 'f2', name: '热干面', tags: [], price: 8, unit: '份', ...overrides }) as unknown as DishFeedItem

describe('floor filtering', () => {
  it('filters complete dish and stall catalogs when server only acknowledges canteen', async () => {
    const records = [...Array.from({ length: 25 }, (_, i) => dish(`wrong-${i}`, { floorId: 'f1' })), dish('wanted')]
    const read = vi.fn(async (path: string) => path === '/search'
      ? { dishes: records.slice(0, 20), stalls: [], scopeCanteenId: 'south' }
      : path === '/canteens/south' ? { name: '南苑' } : records)
    const result = await searchFood('热干面', 'south', read as SearchRead, read as SearchRead, 'f2')
    expect(result.dishes.map(item => item.id)).toEqual(['wanted'])
    expect(result.stalls.map(item => item.id)).toEqual(['wanted'])
  })
  it('trusts the server only when both scopes match', async () => {
    const result = { dishes: [], stalls: [], total: 0, scopeCanteenId: 'south', scopeFloorId: 'f2' }
    const read = vi.fn().mockResolvedValue(result)
    expect(await searchFood('面', 'south', read, read, 'f2')).toEqual(result)
    expect(read).toHaveBeenCalledTimes(1)
    await expect(searchFood('面', undefined, read, read, 'f2')).rejects.toThrow()
  })
  it('intersects location, budget and categories before drawing', () => {
    const records = [dish('other-floor', { floorId: 'f1' }), dish('other-canteen', { canteenId: 'north' }), dish('expensive', { price: 30 }), dish('weighted', { unit: '斤' }), dish('drink', { name: '奶茶' }), dish('wanted')]
    expect(pickRandomFloorDish(records, { canteenId: 'south', floorId: 'f2', budgetId: 'under-10', browseCategories: ['rice', 'noodles'] }, () => 0)?.id).toBe('wanted')
  })
  it('avoids the last dish when possible and never falls back to another floor', () => {
    const options = { canteenId: 'south', floorId: 'f2', excludeDishId: 'first' }
    expect(pickRandomFloorDish([dish('first'), dish('second')], options, () => 0)?.id).toBe('second')
    expect(pickRandomFloorDish([dish('first')], options, () => 0)?.id).toBe('first')
    expect(pickRandomFloorDish([dish('wrong', { floorId: 'f1' })], options)).toBeUndefined()
  })
})
