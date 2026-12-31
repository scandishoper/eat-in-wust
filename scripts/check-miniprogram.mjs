// Local structural checks only. No WeChat login, network calls or compilation.
import { existsSync, readFileSync, readdirSync } from 'node:fs'
import { join, posix, relative, sep } from 'node:path'
import { fileURLToPath } from 'node:url'
import postcss from 'postcss'

const project = JSON.parse(readFileSync(new URL('../project.config.json', import.meta.url), 'utf8'))
const localFile = new URL('../project.private.config.json', import.meta.url)
const localSettings = existsSync(localFile) ? JSON.parse(readFileSync(localFile, 'utf8')) : {}
for (const config of [project, { ...project, ...localSettings, setting: { ...project.setting, ...localSettings.setting } }]) {
  if (config.compileType !== 'miniprogram' || config.appid !== 'touristappid' || config.miniprogramRoot !== 'miniprogram/' ||
      (config.srcMiniprogramRoot && config.srcMiniprogramRoot !== 'miniprogram/') ||
      config.setting?.urlCheck !== false || config.setting?.uploadWithSourceMap !== false) {
    throw new Error('开发工程必须使用游客 AppID、miniprogram/、本机 HTTP 和关闭源码映射上传，请检查项目及个人配置')
  }
}
const root = fileURLToPath(new URL('../' + project.miniprogramRoot, import.meta.url))
const read = path => readFileSync(join(root, path), 'utf8')
// Compare the actual spelling even on case-insensitive Windows filesystems.
const files = new Set(readdirSync(root, { recursive: true, withFileTypes: true })
  .filter(entry => entry.isFile())
  .map(entry => relative(root, join(entry.parentPath, entry.name)).split(sep).join('/')))
const app = JSON.parse(read('app.json'))
const pages = new Set(app.pages)
const components = new Set()
const errors = new Set()
const local = (file, path) => path.startsWith('/')
  ? path.slice(1)
  : posix.join(posix.dirname(file), path)

function checkFile(file, path) {
  if (!files.has(path)) errors.add(file + ' → 缺少文件或大小写不符 ' + path)
}
function checkRoute(file, path) {
  if (!pages.has(path)) errors.add(file + ' → 页面未注册 ' + path)
}
function checkBundle(file, base) {
  for (const ext of ['ts', 'json', 'wxml', 'wxss']) checkFile(file, base + '.' + ext)
}

if (!pages.size || app.pages.length !== pages.size) errors.add('app.json → 页面列表为空或含重复项')
for (const page of pages) checkBundle('app.json', page)
for (const tab of app.tabBar?.list ?? []) {
  checkRoute('app.json', tab.pagePath)
  for (const path of [tab.iconPath, tab.selectedIconPath]) if (path) checkFile('app.json', path)
}
if (app.tabBar?.custom) components.add('custom-tab-bar/index')
for (const entry of project.condition?.miniprogram?.list ?? []) {
  if (entry.pathName) checkRoute('project.config.json', entry.pathName)
}
if (app.sitemapLocation) {
  for (const rule of JSON.parse(read(app.sitemapLocation)).rules) {
    if (rule.page !== '*') checkRoute(app.sitemapLocation, rule.page)
  }
}

for (const file of files) {
  if (!/\.(ts|json|wxss|wxml)$/.test(file)) continue
  const text = read(file)
  if (file.endsWith('.wxss')) postcss.parse(text, { from: file })
  if (file.endsWith('.json')) {
    for (const path of Object.values(JSON.parse(text).usingComponents ?? {})) {
      if (!path.includes('://')) components.add(local(file, path))
    }
  }
  for (const [, path] of text.matchAll(/["'\x60]\/(pages\/[\w/-]+)(?=[?"'\x60])/g)) checkRoute(file, path)
  for (const [, path] of text.matchAll(/["'\x60]\/(images\/[\w./-]+\.\w+)["'\x60]/g)) checkFile(file, path)
  if (file.endsWith('.wxml') || file.endsWith('.wxss')) {
    for (const [, path] of text.matchAll(/(?:\bsrc\s*=\s*|@import\s+)["']([^"']+)["']/g)) {
      if (!path.includes('{{') && !/^(?:\w+:|\/\/)/.test(path)) checkFile(file, local(file, path))
    }
  }
}
for (const path of components) {
  checkBundle('usingComponents', path)
  if (files.has(path + '.json') && !JSON.parse(read(path + '.json')).component) {
    errors.add(path + '.json → 缺少 component 声明')
  }
}
if (errors.size) {
  console.error([...errors].join('\n'))
  process.exitCode = 1
} else {
  console.info('小程序结构检查通过，共 %d 个页面、%d 个组件。', pages.size, components.size)
}
