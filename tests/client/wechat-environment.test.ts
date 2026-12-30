import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'
import { expect, it, vi } from 'vitest'
import { validateProfile } from '../../scripts/wechat/prepare.mjs'
import { localEnvironment } from '../../scripts/host.mjs'

const appId = 'wx' + 'a'.repeat(16)
const releaseOrigin = 'https://app.example.org'
const testOrigin = 'https://preview.example.org'
const hosts = { appId, releaseOrigin, testOrigin }

it('本地启动器保留工具路径，移除正式和远端测试的配置', () => {
  const tools = { Path: 'bin', HOME: '/tmp', PG_BIN: '/pg', GOPROXY: 'https://proxy.example.org' }
  expect(localEnvironment({
    ...tools, NODE_ENV: 'production', DATABASE_URL: 'production', TEST_DATABASE_URL: 'test',
    SESSION_SECRET: 'secret', WECHAT_APP_ID: 'app', WECHAT_APP_SECRET: 'secret',
    MEDIA_STORAGE_ROOT: '/remote', PGHOST: 'remote', PGPORT: '5000', API_PORT: '99',
    DIRECTUS_INTERNAL_URL: 'remote', DEMO_TEST_PGDATA: 'stale', NODE_OPTIONS: '--require=unknown',
  })).toEqual(tools)
})

// Load the same adapter used in the export. No WeChat or HTTP calls leave this VM.
function compile(path: string) {
  return ts.transpileModule(readFileSync(path, 'utf8'), {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2017 },
  }).outputText
}
const adapter = compile('scripts/wechat/target.ts')
const config = compile('miniprogram/config/food-data.ts')
const client = compile('miniprogram/services/api-client.ts')
function load(envVersion: string, platform = 'ios', actualAppId = appId, testHost = testOrigin) {
  const storage = new Map([['eat-in-wust-local-demo-session-v1', 'demo-value'], ['eat-in-wust-devtools-api-mode', 'local']])
  const wx = {
    getDeviceInfo: () => ({ platform }),
    getAccountInfoSync() {
      if (envVersion === 'unavailable') throw Error('unavailable')
      return { miniProgram: { appId: actualAppId, envVersion, version: '2.4.0' } }
    },
    getStorageSync: (key: string) => storage.get(key),
    setStorageSync: (key: string, value: string) => storage.set(key, value),
    login: vi.fn(async () => ({ code: 'wechat-one-use-code' })),
    request: vi.fn(o => o.success({ statusCode: 200, data: { data: { token: 'new-session' } } })),
    uploadFile: vi.fn(o => o.success({ statusCode: 200, data: '{"data":{"id":"new"}}' })),
    downloadFile: vi.fn(o => o.success({ statusCode: 200, tempFilePath: 'wxfile://tmp/image' })),
  }
  const target: any = {}, settings: any = {}, api: any = {}
  const privateFiles = {
    clearPrivateMealSession() {}, privateMealEpoch: () => 0, retainPrivateFile: () => true,
    cachedPrivatePhoto: (_path: string, get: Function) => get(), trackPrivateTask: () => () => {},
  }
  runInNewContext(adapter, { wx, exports: target, require: () => ({ ...hosts, testOrigin: testHost }) })
  runInNewContext(config, { wx, exports: settings, require: () => target })
  runInNewContext(client, { wx, exports: api, require: (path: string) =>
    path.endsWith('/target') ? target : path.endsWith('/food-data') ? settings : privateFiles })
  return { wx, api, settings, target, storage }
}

const photo = '/api/v1/me/meal-records/media/aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa/thumbnail'

it.each([['develop', testOrigin], ['trial', testOrigin], ['release', releaseOrigin]])(
  '%s 仅在绑定的接口登录、请求及传输媒体', async (envVersion, expected) => {
    const { wx, api, target, settings, storage } = load(envVersion)
    expect(api.hasApiSession()).toBe(false)
    await api.apiGetAuthenticated('/me')
    await api.apiUploadAuthenticated('/media/uploads', 'file', { purpose: 'MEAL_RECORD' })
    await api.apiDownloadMealPhoto(photo)
    expect(wx.login).toHaveBeenCalledTimes(1)
    expect(wx.request.mock.calls[0][0].data).toEqual({ code: 'wechat-one-use-code' })
    expect(wx.request.mock.calls.map(([o]) => o.url)).toEqual([expected + '/api/v1/auth/wechat', expected + '/api/v1/me'])
    expect(wx.uploadFile.mock.calls[0][0].url).toBe(expected + '/api/v1/media/uploads')
    expect(wx.downloadFile.mock.calls[0][0].url).toBe(expected + photo)
    expect(storage.get(target.sessionKey)).toBe('new-session')
    expect(storage.get('eat-in-wust-local-demo-session-v1')).toBe('demo-value')
    const other = expected === releaseOrigin ? testOrigin : releaseOrigin
    expect(settings.resolveApiUrl('/api/v1/media/x')).toBe(expected + '/api/v1/media/x')
    expect(settings.resolveApiUrl(other + '/api/v1/media/x')).toBe('')
    expect(settings.isAllowedImageUrl(other + '/image')).toBe(false)
    expect(settings.isAllowedImageUrl(expected + '.example.org/image')).toBe(false)
    expect(target.versionLabel.includes('2.4.0')).toBe(envVersion === 'release')
  },
)

it('正式版保留原有收藏键，开发、体验和正式会话互相隔离', () => {
  const targets = ['release', 'trial', 'develop'].map(env => load(env).target)
  expect(targets[0].storagePrefix).toBe('')
  expect(new Set(targets.map(t => t.storagePrefix)).size).toBe(3)
  expect(new Set(targets.map(t => t.sessionKey)).size).toBe(3)
  expect(load('release', 'android', appId, '').target.origin).toBe(releaseOrigin)
})

it.each([
  ['release', 'devtools', appId, testOrigin],
  ['release', 'unknown', appId, testOrigin],
  ['release', 'ios', 'different', testOrigin],
  ['trial', 'android', appId, ''],
  ['develop', 'devtools', appId, ''],
  ['trial', 'ios', appId, releaseOrigin],
  ['unavailable', 'windows', appId, testOrigin],
  ['unknown', 'android', appId, testOrigin],
])('%s / %s 在配置或身份不匹配时拦截联网', async (env, platform, id, testHost) => {
  const { api, wx, target, settings } = load(env, platform, id, testHost)
  expect(target.origin).toBe('')
  await expect(api.apiGet('/home/feed')).rejects.toThrow('请核对')
  await expect(api.apiPostAuthenticated('/comments', {})).rejects.toThrow('请核对')
  await expect(api.apiUploadAuthenticated('/media/uploads', 'file', {})).rejects.toThrow('请核对')
  await expect(api.apiDownloadMealPhoto(photo)).rejects.toThrow('请核对')
  expect(settings.resolveApiUrl('/api/v1/media/x')).toBe('')
  for (const op of [wx.login, wx.request, wx.uploadFile, wx.downloadFile]) expect(op).not.toHaveBeenCalled()
})

it('微信登录缺少 code 时不会降级为演示身份', async () => {
  const { wx, api } = load('release')
  wx.login.mockResolvedValueOnce({ code: '' })
  await expect(api.loginWithWechat()).rejects.toThrow('登录凭证获取失败')
  expect(wx.request).not.toHaveBeenCalled()
})

it('只接受独立的 HTTPS 域名与 AppID，拒绝意外字段和无效地址', () => {
  expect(validateProfile(hosts)).toEqual(hosts)
  expect(validateProfile({ appId, releaseOrigin }).testOrigin).toBe('')
  for (const invalid of [
    { appId: 'touristappid' }, { testOrigin: releaseOrigin }, { secret: 'never-copy' }, { testOrigin: null },
    ...['http://app.example.org', 'https://app.example.org/', 'https://127.0.0.1', 'https://[::1]',
      'https://localhost', 'https://api.localhost', 'https://user@app.example.org', 'https://app.example.org:444',
      'https://app.example.org/api/v1', 'https://app.example.org?test=1', 'https://app.example.org#test', '',
    ].map(releaseOrigin => ({ releaseOrigin })),
  ]) expect(() => validateProfile({ ...hosts, ...invalid })).toThrow()
})
