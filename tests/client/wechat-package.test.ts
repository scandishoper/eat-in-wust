import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { cpSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { expect, it } from 'vitest'
import { prepare } from '../../scripts/wechat/prepare.mjs'
import { verify } from '../../scripts/wechat/verify.mjs'

it('从干净提交生成独立工程，不复制工作区配置、演示适配器和非客户端文件', () => {
  const base = realpathSync(tmpdir())
  const temp = mkdtempSync(join(base, 'eat-wust-package-'))
  const source = join(temp, 'source')
  const profile = join(temp, 'release.private.json')
  const git = (...args: string[]) => execFileSync('git', args, { cwd: source, encoding: 'utf8', windowsHide: true })
  const read = (file: string) => readFileSync(file, 'utf8')
  try {
    const id = 'wx' + 'b'.repeat(16)
    writeFileSync(profile, JSON.stringify({ appId: id, releaseOrigin: 'https://app.example.org' }))
    mkdirSync(join(source, 'scripts/wechat'), { recursive: true })
    cpSync('scripts/wechat/target.ts', join(source, 'scripts/wechat/target.ts'))
    cpSync('miniprogram', join(source, 'miniprogram'), { recursive: true, filter: path => !path.endsWith('hosts.ts') })
    writeFileSync(join(source, '.gitignore'), 'project.private.config.json\nminiprogram/config/hosts.ts\n')
    writeFileSync(join(source, 'project.private.config.json'), '{"setting":{"urlCheck":false}}')
    writeFileSync(join(source, 'miniprogram/config/hosts.ts'), 'untracked local file')
    git('init', '-q')
    git('config', 'core.autocrlf', 'false')
    git('add', '-A')
    git('-c', 'user.name=Test', '-c', 'user.email=test@example.invalid', '-c', 'commit.gpgSign=false',
      '-c', 'core.hooksPath=.no-hooks', 'commit', '-qm', 'test inputs')
    const head = git('rev-parse', 'HEAD').trim()
    expect(() => prepare(join(source, 'project.private.config.json'), source)).toThrow('仓库之外')
    const { project, testChannelEnabled } = prepare(profile, source)
    expect(testChannelEnabled).toBe(false)
    expect(readdirSync(project).sort()).toEqual(['miniprogram', 'project.config.json'])
    const config = JSON.parse(read(join(project, 'project.config.json')))
    expect(config).toMatchObject({ appid: id, setting: { urlCheck: true, uploadWithSourceMap: false } })
    const receipt = JSON.parse(read(join(dirname(project), 'receipt.json')))
    expect(receipt.sourceCommit).toBe(head)
    for (const [file, sha] of Object.entries(receipt.files)) {
      const content = readFileSync(join(project, file))
      expect(createHash('sha256').update(content).digest('hex')).toBe(sha)
      expect(content.toString()).not.toMatch(/local-demo|127\.0\.0\.1|touristappid|本地演示|untracked local file/)
    }
    expect(read(join(project, 'miniprogram/config/target.ts'))).toContain('wx.login()')
    expect(read(join(source, 'miniprogram/config/target.ts'))).toContain('local-demo')
    expect(git('status', '--porcelain')).toBe('')
    expect(verify(profile, project, source)).toEqual({
      sourceCommit: head, fileCount: Object.keys(receipt.files).length, testChannelEnabled: false,
    })
    const extra = join(project, 'project.private.config.json')
    writeFileSync(extra, '{"setting":{"urlCheck":false}}')
    expect(() => verify(profile, project, source)).toThrow('额外文件')
    rmSync(extra)
    const app = join(project, 'miniprogram/app.ts')
    const originalApp = readFileSync(app)
    rmSync(app)
    expect(() => verify(profile, project, source)).toThrow('缺少文件')
    writeFileSync(app, 'edited')
    expect(() => verify(profile, project, source)).toThrow('内容变更')
    // Even editing the receipt to match the changed app must fail.
    const record = join(dirname(project), 'receipt.json')
    const originalRecord = readFileSync(record)
    receipt.files['miniprogram/app.ts'] = createHash('sha256').update('edited').digest('hex')
    writeFileSync(record, JSON.stringify(receipt, null, 2) + '\n')
    expect(() => verify(profile, project, source)).toThrow('生成记录')
    writeFileSync(record, originalRecord)
    writeFileSync(app, originalApp)
    writeFileSync(profile, JSON.stringify({ appId: id, releaseOrigin: 'https://app.example.org', testOrigin: 'https://preview.example.org' }))
    expect(() => verify(profile, project, source)).toThrow('生成记录')
    const preview = prepare(profile, source)
    expect(preview.project).not.toBe(project)
    expect(verify(profile, preview.project, source).testChannelEnabled).toBe(true)
    writeFileSync(join(source, 'miniprogram/app.ts'), 'dirty edit')
    expect(() => prepare(profile, source)).toThrow('干净提交')
    writeFileSync(profile, '{"notJson":"sensitive value"')
    expect(() => prepare(profile, source)).toThrow('检查 JSON 格式')
  } finally {
    if (dirname(temp) === base && realpathSync(temp) === temp) rmSync(temp, { recursive: true, force: true })
  }
}, 45_000)
