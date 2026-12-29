import { describe, expect, it } from 'vitest'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
describe('homepage old-client compatible configuration', () => {
  it('retains the existing <=5 client pass-through membership', () => {
    const home=readFileSync(resolve('miniprogram/pages/home/home.ts'),'utf8')
    expect(home).toContain('const RECOMMENDATION_BATCH_SIZE = 5')
    expect(home).toMatch(/if \(ranked.length <= RECOMMENDATION_BATCH_SIZE\)\s*\{\s*return ranked.map\(resolveRecommendationMedia\)/)
    expect(home).toContain("feed.recommendationMode === 'LEGACY'")
  })
})
