// This prepares a separate DevTools project. It never opens the IDE, uploads or deploys.
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import {
  lstatSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync,
} from 'node:fs'
import { dirname, isAbsolute, join, relative, sep } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import ts from 'typescript'

const git = (root, ...args) => execFileSync('git', args, { cwd: root, encoding: 'utf8', windowsHide: true })
const pretty = value => JSON.stringify(value, null, 2) + '\n'
const hash = value => createHash('sha256').update(value).digest('hex')

function checkOrigin(value) {
  let url
  try { url = new URL(value) } catch { throw Error('接口必须是完整的 HTTPS 域名') }
  const parts = url.hostname.split('.')
  if (url.protocol !== 'https:' || url.port || url.origin !== value ||
      parts.length < 2 || url.hostname.length > 253 || !/^[a-z]{2,63}$/.test(parts.at(-1)) ||
      parts.some(part => !/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(part)) ||
      ['localhost', 'local', 'internal', 'lan'].includes(parts.at(-1))) {
    throw Error('只允许 HTTPS 域名，不能包含路径、端口、参数、账号或本机地址')
  }
  return value
}

export function validateProfile(profile) {
  if (!profile || typeof profile !== 'object' ||
      Object.keys(profile).some(key => !['appId', 'releaseOrigin', 'testOrigin'].includes(key))) {
    throw Error('配置只接受 appId、releaseOrigin 和可选的 testOrigin，请勿加入密钥')
  }
  if (typeof profile.appId !== 'string' || !/^wx[a-f0-9]{16}$/.test(profile.appId)) {
    throw Error('正式工程需要正确的小程序 AppID')
  }
  const releaseOrigin = checkOrigin(profile.releaseOrigin)
  const testOrigin = 'testOrigin' in profile ? checkOrigin(profile.testOrigin) : ''
  if (testOrigin === releaseOrigin) throw Error('测试与正式接口不得相同')
  return { appId: profile.appId, releaseOrigin, testOrigin }
}

function readProfile(root, file) {
  if (!file || !isAbsolute(file) || !lstatSync(file).isFile()) throw Error('请传入仓库外的配置文件绝对路径')
  const path = realpathSync(file)
  const rel = relative(root, path)
  if (!isAbsolute(rel) && !rel.startsWith('..' + sep)) throw Error('正式配置和输出目录必须位于仓库之外')
  let json
  try { json = JSON.parse(readFileSync(path, 'utf8').replace(/^\uFEFF/, '')) }
  catch { throw Error('无法读取微信工程配置，请检查 JSON 格式') }
  return { parent: dirname(path), profile: validateProfile(json) }
}

// Only regular files in the committed client tree can enter the package.
// Read blobs from the selected commit, including on machines with autoCRLF.
function clientFiles(root, commit) {
  const files = new Map()
  const hashes = []
  for (const entry of git(root, 'ls-tree', '-rz', commit, '--', 'miniprogram').split('\0').filter(Boolean)) {
    const [mode, type, id, file] = entry.split(/[ \t]/)
    if (mode !== '100644' || type !== 'blob' || !/^miniprogram\/[\w./-]+\.(ts|json|wxml|wxss|svg|png)$/.test(file) ||
        entry.split('\t')[1] !== file || file.includes('..') || /\/\./.test(file) || file === 'miniprogram/config/hosts.ts') {
      throw Error('小程序目录存在未登记的文件类型、链接或保留文件')
    }
    if (file === 'miniprogram/config/target.ts') continue
    files.set(file, null)
    hashes.push(id)
  }
  if (!files.has('miniprogram/app.ts')) throw Error('缺少小程序入口')
  const blobs = execFileSync('git', ['cat-file', '--batch'], {
    cwd: root, input: hashes.join('\n') + '\n', maxBuffer: 64 * 1024 * 1024, windowsHide: true,
  })
  let offset = 0
  for (const file of files.keys()) {
    const end = blobs.indexOf(10, offset)
    const size = Number(blobs.toString('ascii', offset, end).split(' ')[2])
    const data = blobs.subarray(end + 1, end + 1 + size)
    offset = end + 2 + size
    if (data.length !== size || /127\.0\.0\.1|localhost|local-demo|touristappid|本地演示/.test(data.toString('utf8'))) {
      throw Error('微信工程含开发配置或文件不完整，已停止生成')
    }
    files.set(file, data)
  }
  return files
}

function checkTypes(path, files) {
  const sources = [...files.keys()].filter(file => file.endsWith('.ts')).map(file => join(path, file))
  const program = ts.createProgram(sources, {
    target: ts.ScriptTarget.ES2017, module: ts.ModuleKind.CommonJS, noEmit: true, skipLibCheck: true, types: [],
  })
  const errors = ts.getPreEmitDiagnostics(program)
  if (errors.length) {
    const first = errors[0]
    const name = first.file ? relative(path, first.file.fileName) : 'project'
    throw Error('微信工程类型检查失败 ' + name + ' TS' + first.code)
  }
}

export function expectedProject(file, source = fileURLToPath(new URL('../../', import.meta.url))) {
  const root = realpathSync(source)
  const { parent, profile } = readProfile(root, file)
  if (git(root, 'status', '--porcelain', '--untracked-files=normal').trim()) throw Error('请先保存并提交改动，正式工程只从干净提交生成')
  const commit = git(root, 'rev-parse', 'HEAD').trim()
  const files = clientFiles(root, commit)
  files.set('miniprogram/config/target.ts', git(root, 'show', commit + ':scripts/wechat/target.ts'))
  files.set('miniprogram/config/hosts.ts', Object.entries(profile)
    .map(([key, value]) => 'export const ' + key + ': string = ' + JSON.stringify(value) + ';\n').join(''))
  files.set('project.config.json', pretty({
    appid: profile.appId, projectname: 'eat-in-wust-release', compileType: 'miniprogram',
    miniprogramRoot: 'miniprogram/',
    setting: {
      urlCheck: true, uploadWithSourceMap: false, useCompilerPlugins: ['typescript'],
      es6: true, enhance: true, postcss: true, minified: true, useCompilerModule: true,
    },
  }))

  const receipt = {
    sourceCommit: commit, testChannelEnabled: !!profile.testOrigin,
    files: Object.fromEntries([...files].map(([name, data]) => [name, hash(data)])),
  }
  return { parent, files, receipt }
}

export function prepare(file, source) {
  const { parent, files, receipt } = expectedProject(file, source)
  const output = mkdtempSync(join(parent, 'wechat-' + receipt.sourceCommit.slice(0, 10) + '-'))
  const project = join(output, 'project')
  try {
    for (const [name, data] of files) {
      const dest = join(project, name)
      mkdirSync(dirname(dest), { recursive: true })
      writeFileSync(dest, data, { flag: 'wx', mode: 0o600 })
    }
    checkTypes(project, files)
    writeFileSync(join(output, 'receipt.json'), pretty(receipt), { flag: 'wx', mode: 0o600 })
  } catch (error) {
    if (dirname(output) === parent && realpathSync(output) === output) rmSync(output, { recursive: true })
    throw error
  }
  return { project, testChannelEnabled: receipt.testChannelEnabled }
}

if (process.argv[1] && pathToFileURL(process.argv[1]).href === import.meta.url) {
  try {
    if (process.argv.length !== 3) throw Error('用法：npm run build:wechat -- <仓库外的配置文件绝对路径>')
    const result = prepare(process.argv[2])
    console.info('独立微信工程已生成，未上传或发布。', result.project)
    if (!result.testChannelEnabled) console.warn('开发版和体验版均禁止联网。提审前请先配置独立测试接口并实测。')
  } catch (error) {
    console.error(error.message)
    process.exitCode = 1
  }
}
