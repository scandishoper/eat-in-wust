import { randomUUID } from 'node:crypto'
import { afterAll, beforeAll, expect, it, vi } from 'vitest'
import * as food from '../../miniprogram/services/food-data-service'
import { getAnnouncements } from '../../miniprogram/services/announcement-service'
import { favoriteService } from '../../miniprogram/services/favorite-service'
import { getMealRecord, createMealRecord, deleteMealRecord } from '../../miniprogram/services/meal-record-service'
import { apiGet, logoutApiSession } from '../../miniprogram/services/api-client'

vi.hoisted(() => vi.stubGlobal('wx', { getDeviceInfo: () => ({ platform: 'devtools' }) }))

const port = Number(process.env.DEMO_API_PORT)
if (!Number.isInteger(port) || port < 1024 || port > 65535) throw Error('请使用 npm run check:full')
const storage = new Map()
const calls: string[] = []
const local = 'http://127.0.0.1:' + port

// Substitute only the WeChat transport. All DTOs, session logic, SQL and
// request handlers are the app implementations. No arbitrary base URL.
beforeAll(async () => {
  vi.stubGlobal('wx', {
    getStorageSync: (key: string) => storage.get(key),
    setStorageSync: (key: string, value: unknown) => storage.set(key, value),
    removeStorageSync: (key: string) => storage.delete(key),
    request({ url, method, header, data, success, fail }) {
      const target = new URL(url)
      if (target.origin !== 'http://127.0.0.1:8080' || !target.pathname.startsWith('/api/v1/')) {
        throw Error('仅允许本机 API')
      }
      calls.push(method + ' ' + target.pathname)
      target.port = String(port)
      fetch(target, {
        method, headers: header, body: data && JSON.stringify(data),
        signal: AbortSignal.timeout(5000), redirect: 'error',
      }).then(async response => success({ statusCode: response.status, data: await response.json() }))
        .catch(error => fail({ errMsg: error.message }))
    },
  })
  expect(await getAnnouncements()).toMatchObject([{ id: 'local-demo', showCommunityGroup: false }])
})
afterAll(() => vi.unstubAllGlobals())

it('无需登录就能从食堂进入首页推荐和窗口列表', async () => {
  expect((await food.getCanteens()).map(item => item.id)).toEqual(['demo-garden', 'demo-lake'])
  const { feed, stale } = await food.getHomeFeed()
  expect(stale).toBe(false)
  expect(feed.recommendations[0].id).toBe('sesame-noodles')
  expect(feed.stalls).toHaveLength(4)
  expect(calls).toContain('GET /api/v1/home/feed')
  expect(calls).not.toContain('POST /api/v1/auth/wechat')
})

it('同名菜品按食堂隔离，无结果时不扩大范围', async () => {
  const matches = async (id: string) => (await food.searchDishes('番茄鸡蛋面', id)).map(item => item.id)
  expect(await matches('demo-garden')).toEqual(['tomato-noodles'])
  expect(await matches('demo-lake')).toEqual(['lake-tomato'])
  expect(await food.searchDishes('芝麻热干面', 'demo-lake')).toEqual([])
  expect(await food.getDishDetail('nonexistent-dish')).toBeUndefined()
})

it('菜品详情带有窗口、楼层、公开评价，并可加入本机收藏', async () => {
  const dish = await food.getDishDetail('sesame-noodles')
  expect(dish).toMatchObject({ name: '芝麻热干面', stallName: '一碗面', floorName: '一楼', price: 5.5 })
  expect(dish.locationText).toContain('03')
  const comments = await food.getCommentsByDish(dish.id)
  expect(comments).toMatchObject([{ ratingSnapshot: 4.5, content: '芝麻酱很香，趁热拌开更好吃。' }])
  expect(favoriteService.addFavorite({ dishId: dish.id, name: dish.name })).toBe(true)
  expect(favoriteService.isFavorite(dish.id)).toBe(true)
  expect(favoriteService.removeFavorite(dish.id)).toBe(true)
})

it('演示会话能修改和撤销半星评分', async () => {
  expect(await food.setRating('tomato-rice', 3.5)).toMatchObject({ score: 3.5 })
  expect((await food.getMyRating('tomato-rice'))?.score).toBe(3.5)
  expect(await food.removeRating('tomato-rice')).toBe(true)
  expect(await food.getMyRating('tomato-rice')).toBeUndefined()
})

it('私人饭迹重试只写一次，匿名不可读，也不会进入公开评论', async () => {
  const note = '仅供本次本机验证的私人笔记'
  const key = randomUUID()
  const record = await createMealRecord('sesame-noodles', key, { note, verdict: 'GOOD' })
  expect((await createMealRecord('sesame-noodles', key, { note, verdict: 'GOOD' })).id).toBe(record.id)
  expect(await getMealRecord(record.id)).toMatchObject({ note, dishId: 'sesame-noodles', linkedCommentId: null })
  await expect(apiGet('/me/meal-records/' + record.id)).rejects.toMatchObject({ statusCode: 401 })
  expect(JSON.stringify(await food.getCommentsByDish('sesame-noodles'))).not.toContain(note)
  expect(JSON.stringify([...storage.values()])).not.toContain(note)
  expect(await deleteMealRecord(record.id)).toMatchObject({ deleted: true })
  await logoutApiSession()
  expect(storage.has('eat-in-wust-local-demo-session-v1')).toBe(false)
})

it('拒绝非演示登录码，不开放密码或点餐入口', async () => {
  const result = await fetch(local + '/api/v1/auth/wechat', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ code: 'invalid-demo-code' }), redirect: 'error',
  })
  expect(result.ok).toBe(false)
  for (const [method, path] of [['POST', '/auth/password/login'], ['GET', '/preorders/current']]) {
    const response = await fetch(local + '/api/v1' + path, { method, redirect: 'error' })
    expect(response.status).toBe(404)
  }
})
