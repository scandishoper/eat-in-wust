import { describe, expect, it } from 'vitest'
import { groupRatingBreakdown } from '../../miniprogram/services/rating-breakdown'

describe('半星评分的展示', () => {
  it('九个评分档折叠后仍保留每张票', () => {
    const buckets = Array.from({ length: 9 }, (_, i) => ({
      rating: 1 + i / 2, count: i === 5 || i === 8 ? 1 : 0,
    }))
    const grouped = groupRatingBreakdown(buckets, 2)
    expect(grouped.reduce((sum, item) => sum + item.count, 0)).toBe(2)
    expect(grouped.find(item => item.rating === 3)).toMatchObject({ count: 1, percentage: 50, label: '3～3.5 分' })
    expect(groupRatingBreakdown([], 0).every(item => item.percentage === 0)).toBe(true)
  })
})
