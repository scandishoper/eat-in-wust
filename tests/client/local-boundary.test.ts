import { afterEach, expect, it, vi } from 'vitest'
import { readFileSync } from 'node:fs'
import { apiGet, loginWithWechat, logoutApiSession } from '../../miniprogram/services/api-client'
import { cacheImage } from '../../miniprogram/services/media-cache'
import { isAllowedImageUrl, resolveApiUrl } from '../../miniprogram/config/food-data'

vi.hoisted(() => vi.stubGlobal('wx', { getDeviceInfo: () => ({ platform: 'devtools' }) }))

afterEach(() => vi.unstubAllGlobals())

it('本机连接失败只在原地址重试，不读取历史环境开关', async () => {
  const request = vi.fn(options => options.fail({ errMsg: 'offline' }))
  vi.stubGlobal('wx', { request, getStorageSync: () => 'production' })
  await expect(apiGet('/canteens')).rejects.toThrow('offline')
  expect(request.mock.calls.map(([o]) => o.url)).toEqual(Array(2).fill('http://127.0.0.1:8080/api/v1/canteens'))
})

it('不读取原有会话，也不向微信请求登录凭证', async () => {
  const login = vi.fn()
  const request = vi.fn(options => options.success({ statusCode: 200, data: { data: { token: 'local-session' } } }))
  const setStorageSync = vi.fn()
  vi.stubGlobal('wx', { login, request, setStorageSync, removeStorageSync: vi.fn() })
  await loginWithWechat()
  expect(login).not.toHaveBeenCalled()
  expect(request.mock.calls[0][0].data).toEqual({ code: 'local-demo' })
  expect(setStorageSync).toHaveBeenCalledWith('eat-in-wust-local-demo-session-v1', 'local-session')
  await logoutApiSession()
})

it.each([
  ['android', 'touristappid', 'develop'],
  ['devtools', 'another-app', 'develop'],
  ['devtools', 'touristappid', 'trial'],
  ['devtools', 'touristappid', 'release'],
  ['', '', ''],
])('开发包拒绝不匹配的运行环境 %s %s %s', async (platform, appId, envVersion) => {
  vi.resetModules()
  const request = vi.fn(), login = vi.fn(), uploadFile = vi.fn(), downloadFile = vi.fn()
  vi.stubGlobal('wx', {
    getDeviceInfo: () => ({ platform }),
    getAccountInfoSync: () => ({ miniProgram: { appId, envVersion } }),
    getStorageSync: () => 'stale-token', request, login, uploadFile, downloadFile,
  })
  const client = await import('../../miniprogram/services/api-client')
  const config = await import('../../miniprogram/config/food-data')
  await expect(client.apiGet('/canteens')).rejects.toThrow('游客模式')
  await expect(client.loginWithWechat()).rejects.toThrow('游客模式')
  await expect(client.apiUploadAuthenticated('/media/uploads', 'file', {})).rejects.toThrow('游客模式')
  expect(config.resolveApiUrl('/media/avatar')).toBe('')
  for (const operation of [request, login, uploadFile, downloadFile]) expect(operation).not.toHaveBeenCalled()
})

it('游客模拟器不会读取正式版收藏、最近浏览、图片索引和会话', async () => {
  vi.resetModules()
  const getStorageSync = vi.fn((key: string) => {
    if (key === 'eat-in-wust-api-session-token') return 'wrong-session'
    if (key === 'eat-in-wust:favorites:v1') return [{ dishId: 'private', name: 'private' }]
  })
  vi.stubGlobal('wx', {
    getSystemInfoSync: () => ({ platform: 'devtools' }),
    getAccountInfoSync: () => ({ miniProgram: { appId: 'touristappid', envVersion: 'develop' } }),
    getStorageSync,
  })
  const client = await import('../../miniprogram/services/api-client')
  const { favoriteService } = await import('../../miniprogram/services/favorite-service')
  const { recentViewService } = await import('../../miniprogram/services/recent-view-service')
  const { getCachedImagePath } = await import('../../miniprogram/services/media-cache')
  expect(client.hasApiSession()).toBe(false)
  expect(favoriteService.getFavorites()).toEqual([])
  expect(recentViewService.getRecentDishes()).toEqual([])
  expect(getCachedImagePath('http://127.0.0.1:8080/api/v1/media/file')).toBeUndefined()
  expect(getStorageSync.mock.calls.map(([key]) => key)).toEqual([
    'eat-in-wust-local-demo-session-v1', 'demo-eat-in-wust:favorites:v1',
    'demo-eat-in-wust:recent-dishes:v1', 'demo-eat-in-wust-image-cache-index-v1',
  ])
})

it('包内资源和本机媒体可用，拒绝第三方图片与协议相对地址', async () => {
  const downloadFile = vi.fn()
  vi.stubGlobal('wx', { downloadFile })
  for (const url of ['https://example.invalid/a.png', '//example.invalid/image', 'http://127.0.0.1:8080.example.invalid/file']) {
    expect(resolveApiUrl(url)).toBe('')
    expect(isAllowedImageUrl(url)).toBe(false)
    expect(await cacheImage(url)).toBe('')
  }
  expect(downloadFile).not.toHaveBeenCalled()
  for (const path of ['/images/demo-meal.png', 'wxfile://tmp/demo', 'http://tmp/mock']) {
    expect(isAllowedImageUrl(path)).toBe(true)
  }
  expect(resolveApiUrl('/api/v1/media/demo')).toBe('http://127.0.0.1:8080/api/v1/media/demo')
})

it('公告旧字段不会触发群推广或将账号写入剪贴板', () => {
  for (const file of ['components/announcement-popup/index', 'pages/announcements/announcements', 'pages/announcement-detail/announcement-detail']) {
    for (const ext of ['ts', 'wxml']) {
      const source = readFileSync('miniprogram/' + file + '.' + ext, 'utf8')
      expect(source).not.toMatch(/showCommunityGroup|setClipboardData|qrImage|qqGroup/i)
    }
  }
})
