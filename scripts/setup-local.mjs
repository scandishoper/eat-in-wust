import { createHash } from 'node:crypto'
import { mkdir, readFile, stat, writeFile } from 'node:fs/promises'
import { once } from 'node:events'
import { runLinux } from './host.mjs'

// Verified, per-user toolchain. No system services, global packages or sudo.
const packages = [
  ['go.tar.gz', 'https://dl.google.com/go/go1.26.11.linux-amd64.tar.gz',
    '9849f4e04ee35303714e34fbc3ac8ab44ea3e448a95aa182f91e3b9b79c710ec'],
  ['postgres.tgz', 'https://registry.npmjs.org/@embedded-postgres/linux-x64/-/linux-x64-17.11.0-beta.19.tgz',
    '5296077a6773d77fa3003b004b7d59e9df2fed0985ecdd5fcf4fcc94c75d4f18'],
]
await mkdir('.local-data/packages', { recursive: true })
for (const [file, url, expected] of packages) {
  const path = '.local-data/packages/' + file
  const verified = data => createHash('sha256').update(data).digest('hex') === expected
  const cached = await readFile(path).catch(err => {
    if (err.code !== 'ENOENT') throw err
  })
  if (cached && verified(cached)) continue
  console.info('下载并校验', file)
  const response = await fetch(url, { signal: AbortSignal.timeout(180_000) })
  if (!response.ok) throw new Error(file + ' HTTP ' + response.status)
  const data = Buffer.from(await response.arrayBuffer())
  if (!verified(data)) throw new Error(file + ' SHA-256 不匹配，已停止')
  await writeFile(path, data)
}
// WSL may have no direct connection to the Go proxy even when Windows does.
// Cache the public modules on the host. Go authenticates them against go.sum.
async function cacheModules() {
  const mod = await readFile('backend-go/go.mod', 'utf8')
  const sums = await readFile('backend-go/go.sum', 'utf8')
  const jobs = []
  for (const [, name, version] of sums.matchAll(/^([a-z0-9./_-]+) (v[a-z0-9.+-]+)\/go\.mod h1:/gm)) {
    if (!/^(github\.com|golang\.org|google\.golang\.org|go\.uber\.org|go\.yaml\.in|gopkg\.in)\//.test(name) || name.includes('..')) {
      throw new Error('仅支持明确列出的公共依赖，其他模块请在 Linux 内使用 go mod download')
    }
    const required = mod.includes(name + ' ' + version + '\n') || mod.includes(name + ' ' + version + ' ')
    const sources = required && name !== 'github.com/davidbyttow/govips/v2'
    if (sources && !sums.includes(name + ' ' + version + ' h1:')) throw new Error('缺少 go.sum 记录 ' + name)
    const dir = name + '/@v/'
    await mkdir('.local-data/goproxy/' + dir, { recursive: true })
    for (const ext of sources ? ['info', 'mod', 'zip'] : ['mod']) jobs.push(dir + version + '.' + ext)
  }
  async function download() {
    while (jobs.length) {
      const file = jobs.pop()
      const path = '.local-data/goproxy/' + file
      if (await stat(path).catch(() => null)) continue
      for (let attempt = 1; attempt <= 3; attempt++) {
        try {
          const res = await fetch('https://proxy.golang.org/' + file, { signal: AbortSignal.timeout(60_000) })
          if (!res.ok) throw new Error(file + ' HTTP ' + res.status)
          await writeFile(path, Buffer.from(await res.arrayBuffer()))
          break
        } catch (err) {
          if (attempt === 3) throw err
        }
      }
    }
  }
  await Promise.all(Array.from({ length: 4 }, download))
}
if (process.platform === 'win32') await cacheModules()

const child = runLinux('install')
child.stdout.pipe(process.stdout)
child.stdin.end()
const [code] = await once(child, 'close')
process.exitCode = code ?? 1
if (code === 0) console.info('环境已就绪，可以运行 npm run dev:local 或 npm run check:full。')
