// Optional offline WXML/WXSS compilation using an existing installation.
// Does not open DevTools, log in, preview, upload, or send any project data.
import { existsSync, readdirSync } from 'node:fs'
import { join } from 'node:path'
import { spawnSync } from 'node:child_process'

const root = 'miniprogram'
const suffix = process.platform === 'win32' ? '.exe' : ''
const candidates = [
  process.env.WECHAT_COMPILER_DIR,
  ...[process.env['ProgramFiles(x86)'], process.env.ProgramFiles].filter(Boolean)
    .map(path => join(path, 'Tencent', '微信web开发者工具', 'resources', 'app.asar.unpacked', 'node_modules', 'wcc-exec')),
]
const dir = candidates.find(path => path && ['wcc', 'wcsc'].every(tool => existsSync(join(path, tool + suffix))))
if (!dir) throw Error('找不到微信离线编译器。请将 WECHAT_COMPILER_DIR 指向同时包含 wcc 和 wcsc 的本机目录。')
const files = readdirSync(root, { recursive: true }).map(file => './' + file.replaceAll('\\', '/')).sort()
const templates = files.filter(file => file.endsWith('.wxml'))
const styles = files.filter(file => file.endsWith('.wxss'))
const entries = styles.filter(file => file === './app.wxss' || files.includes(file.replace(/\.wxss$/, '.json')))
const imports = styles.filter(file => !entries.includes(file))

function compile(tool, args) {
  const result = spawnSync(join(dir, tool + suffix), args, {
    cwd: root, windowsHide: true, maxBuffer: 16 * 1024 * 1024, timeout: 60_000,
  })
  if (result.error) throw result.error
  if (result.stderr.length) process.stderr.write(result.stderr)
  if (result.status !== 0 || !result.stdout.length) throw Error(tool + ' 编译失败')
}
compile('wcc', templates)
compile('wcsc', ['-pc', String(entries.length), ...entries, ...imports])
console.log('离线编译通过，%d 份 WXML，%d 份 WXSS。', templates.length, styles.length)
