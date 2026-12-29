import { afterEach, expect, it, vi } from 'vitest'
import { readFileSync } from 'node:fs'
import { apiGet, loginWithWechat, logoutApiSession } from '../../miniprogram/services/api-client'
import { cacheImage } from '../../miniprogram/services/media-cache'
import { isLocalImageUrl, resolveApiUrl } from '../../miniprogram/config/food-data'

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

it('包内资源和本机媒体可用，拒绝第三方图片与协议相对地址', async () => {
  const downloadFile = vi.fn()
  vi.stubGlobal('wx', { downloadFile })
  for (const url of ['https://example.invalid/a.png', '//example.invalid/image', 'http://127.0.0.1:8080.example.invalid/file']) {
    expect(resolveApiUrl(url)).toBe('')
    expect(isLocalImageUrl(url)).toBe(false)
    expect(await cacheImage(url)).toBe('')
  }
  expect(downloadFile).not.toHaveBeenCalled()
  for (const path of ['/images/demo-meal.png', 'wxfile://tmp/demo', 'http://tmp/mock']) {
    expect(isLocalImageUrl(path)).toBe(true)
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
