import { describe, expect, it, vi } from 'vitest'
import { searchFood, type SearchRead } from '../../miniprogram/services/search-food.js'

describe('search compatibility with the deployed API', () => {
  it('searches the full canteen catalog when the old API ignores scope, including beyond the global first 20', async () => {
    const globalDishes = Array.from({ length: 20 }, (_, i) => ({ id: `north-${i}`, name: '热干面', canteenId: 'north' }))
    const read = vi.fn(async (path: string) => {
      if (path === '/search') return { dishes: globalDishes, stalls: [{ id: 'north-stall' }], total: 21 }
      if (path === '/dishes') return [...globalDishes, { id: 'south-21', name: '牛肉热干面', canteenId: 'south' }]
      if (path === '/stalls') return [
        { id: 'north-stall', name: '北苑热干面', canteenId: 'north' },
        { id: 'south-stall', name: '南苑热干面', canteenId: 'south', floorName: '二楼', description: '' },
      ]
      return { name: '南苑食堂' }
    })
    const result = await searchFood('热干面', 'south', read as SearchRead)
    expect(result.dishes.map(item => item.id)).toEqual(['south-21'])
    expect(result.stalls.map(item => item.id)).toEqual(['south-stall'])
    expect(result.stalls[0]?.locationText).toBe('南苑食堂 · 二楼')
    expect(result.total).toBe(2)
    expect(read).toHaveBeenCalledWith('/dishes', { canteenId: 'south' })
    expect(read).toHaveBeenCalledWith('/stalls', { canteenId: 'south' })
  })

  it('uses the upgraded scoped endpoint without requesting a full catalog', async () => {
    const result = { dishes: [], stalls: [], total: 0, scopeCanteenId: 'south' }
    const read = vi.fn().mockResolvedValue(result)
    expect(await searchFood('热干面', 'south', read)).toEqual(result)
    expect(read).toHaveBeenCalledTimes(1)
  })

  it('keeps campus-wide reads unchanged', async () => {
    const read = vi.fn().mockResolvedValue({ dishes: [], stalls: [], total: 0 })
    await searchFood('热干面', undefined, read)
    expect(read).toHaveBeenCalledTimes(1)
  })

  it('fails rather than showing unfiltered results when fallback catalog retrieval fails', async () => {
    const read = vi.fn().mockResolvedValue({ dishes: [{ id: 'wrong-canteen' }], stalls: [], total: 1 })
    const readCatalog = vi.fn().mockRejectedValue(new Error('offline'))
    await expect(searchFood('热干面', 'south', read, readCatalog)).rejects.toThrow('offline')
  })
})
