// Reconstruct the expected project from Git and the private profile. Never
// trust paths or hashes supplied by the exported project or its receipt.
import { lstatSync, readdirSync, readFileSync, realpathSync } from 'node:fs'
import { basename, dirname, isAbsolute, join } from 'node:path'
import { pathToFileURL } from 'node:url'
import { expectedProject } from './prepare.mjs'

export function verify(profile, projectPath, source) {
  const { parent, files, receipt } = expectedProject(profile, source)
  if (!projectPath || !isAbsolute(projectPath) || !lstatSync(projectPath).isDirectory()) {
    throw Error('请传入生成的 project 目录绝对路径')
  }
  const project = realpathSync(projectPath)
  const output = dirname(project)
  if (dirname(output) !== parent || basename(project) !== 'project') {
    throw Error('请在配置文件旁核验原始微信工程')
  }
  const record = join(output, 'receipt.json')
  if (!lstatSync(record).isFile() || readFileSync(record, 'utf8') !== JSON.stringify(receipt, null, 2) + '\n') {
    throw Error('生成记录与当前提交或配置不一致，请重新生成')
  }
  const remaining = new Set(files.keys())
  const directories = new Set()
  for (const path of remaining) {
    for (let end = path.indexOf('/'); end >= 0; end = path.indexOf('/', end + 1)) {
      directories.add(path.slice(0, end))
    }
  }
  function check(dir, prefix) {
    for (const entry of readdirSync(dir, { withFileTypes: true })) {
      const path = prefix + entry.name
      const file = join(dir, entry.name)
      if (entry.isDirectory() && directories.has(path)) check(file, path + '/')
      else if (!entry.isFile() || !remaining.delete(path) ||
          !readFileSync(file).equals(Buffer.from(files.get(path)))) {
        throw Error('微信工程存在额外文件、链接或内容变更，请重新生成')
      }
    }
  }
  check(project, '')
  if (remaining.size) throw Error('微信工程缺少文件，请重新生成')
  return { sourceCommit: receipt.sourceCommit, fileCount: files.size, testChannelEnabled: receipt.testChannelEnabled }
}

if (process.argv[1] && pathToFileURL(process.argv[1]).href === import.meta.url) {
  try {
    if (process.argv.length !== 4) throw Error('用法：npm run verify:wechat -- <配置文件绝对路径> <project 目录绝对路径>')
    const result = verify(process.argv[2], process.argv[3])
    console.info('微信工程核验通过，提交', result.sourceCommit, '共', result.fileCount, '个文件。')
    if (!result.testChannelEnabled) console.warn('独立测试接口未配置，当前工程仅供离线核验，请勿提审。')
  } catch (error) {
    console.error(error.message)
    process.exitCode = 1
  }
}
