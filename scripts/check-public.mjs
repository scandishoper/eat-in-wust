// A small, offline guard for known release mistakes, not a comprehensive secret scanner.
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { existsSync, lstatSync, readFileSync, readdirSync } from 'node:fs'
import { join } from 'node:path'

const problems = new Set()
const warn = (path, reason) => problems.add(path + ' — ' + reason)
const forbidden = /(?:^|\/)(?:\.local-data|node_modules|\.env(?:\..*)?|project\.private\.config\.json|cloudfunctions|cloudbaserc\.json|infra\/production|eat-in-wust-refactored|\.npmrc|\.netrc|id_rsa|id_ed25519|.*\.(?:key|pem|p12|pfx|dump|bak|log|sqlite3?|tgz|tar|zip|gz|bundle))($|\/)/i
const secrets = [
  [/-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----/, '私钥'],
  [/\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{40,}|(?:AKIA|ASIA)[A-Z0-9]{16}|AKID[A-Za-z0-9]{30,})\b/, '访问凭据'],
  [/\bwx[a-f0-9]{16}\b/i, '微信 AppID'],
  [/\bcloud\d*-[a-z0-9]{10,}\b/i, '云环境标识'],
  [/(?:QQ群|微信群|群号|qq[-_]?group)[^\n]{0,18}\d{5,13}/i, '个人联系渠道'],
  [/(?:^|[^\w])1[3-9][0-9]{9}(?!\w)/, '疑似手机号'],
  [/[a-zA-Z]:[\\/]Users[\\/]|\/home\/[^/\s]+\/(?:\.ssh|\.config|\.local)\//i, '本机私人路径'],
  [/(?:WECHAT_APP_SECRET|SESSION_SECRET|DIRECTUS_BACKOFFICE_SHARED_SECRET|API_KEY|ACCESS_TOKEN)\s*[:=]\s*["']?[A-Za-z0-9_+/.=-]{20,}/i, '疑似硬编码密钥'],
  [/\bpostgres(?:ql)?:\/\/[^\s:@/]+:[^\s@]+@(?!127\.0\.0\.1[:/]|localhost[:/])/i, '远程数据库连接'],
]

function inspect(path, data) {
  if (forbidden.test(path)) warn(path, '不应公开的文件')
  if (/\.private\.json$/i.test(path) || path === 'miniprogram/config/hosts.ts') warn(path, '微信工程配置必须保留在仓库外')
  if (path.endsWith('.sql') && !/^db\/(?:demo|migrations\/\d{4}_[a-z0-9_]+)\.sql$/.test(path)) warn(path, '未登记的数据库文件')
  if (path === 'miniprogram/images/demo-meal.png') {
    if (createHash('sha256').update(data).digest('hex') !== 'f14ff19e720c4443d355c79e9a300e246f90d2770ab93cc3da20e4914166fe6f') warn(path, '分享图片已更换，请复核来源、隐私和授权')
    return
  }
  if (data.includes(0) || /\.(?:png|jpe?g|webp|gif|ttf|woff2?)$/i.test(path)) {
    warn(path, '新增二进制文件需要先审核并登记来源')
    return
  }
  const text = data.toString('utf8')
  for (const [pattern, reason] of secrets) {
    const match = pattern.exec(text)
    if (match) warn(path + ':' + (text.slice(0, match.index).split('\n').length), reason)
  }
  if (path.startsWith('miniprogram/')) {
    for (const [url] of text.matchAll(/https?:\/\/[\w.:-]+/gi)) {
      if (url === 'http://127.0.0.1:8080' || url === 'http://tmp' || url === 'http://usr') continue
      if (path.endsWith('.svg') && url === 'http://www.w3.org') continue
      if (path === 'miniprogram/sitemap.json' && url === 'https://developers.weixin.qq.com') continue
      warn(path, '发现本机以外的 URL，请复核请求和媒体来源')
    }
  }
  if (path.endsWith('.svg') && /<script|<foreignObject|(?:href|src)\s*=|\bonload\s*=/i.test(text)) warn(path, '请人工复核 SVG 的活动内容和引用')
}

function* archiveFiles(dir = '') {
  for (const item of readdirSync(dir || '.', { withFileTypes: true })) {
    if (['node_modules', '.local-data', '.git', 'project.private.config.json'].includes(item.name)) continue
    const path = join(dir, item.name).replaceAll('\\', '/')
    if (item.isDirectory()) yield* archiveFiles(path)
    else yield path
  }
}

// Use the repository index so even force-added ignored files are checked.
// A source archive without .git can also run the same offline checks.
const files = existsSync('.git')
  ? execFileSync('git', ['ls-files', '-z', '--cached', '--others', '--exclude-standard'], { encoding: 'utf8' }).split('\0').filter(Boolean)
  : [...archiveFiles()]
for (const file of files) {
  if (!existsSync(file)) continue
  if (!lstatSync(file).isFile()) warn(file, '不接受符号链接或嵌套仓库')
  else inspect(file, readFileSync(file))
}
if (problems.size) {
  console.error([...problems].join('\n'))
  process.exitCode = 1
} else console.log('公开范围检查通过，共 ' + files.length + ' 个路径。')
