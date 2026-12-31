import { once } from 'node:events'
import { setTimeout as delay } from 'node:timers/promises'
import { spawn } from 'node:child_process'
import { createInterface } from 'node:readline'
import { localEnvironment, runLinux } from './host.mjs'

// A Linux listener can be ready before Windows has forwarded its port.
async function waitForLocalDemo(port) {
  const url = 'http://127.0.0.1:' + port + '/api/v1/announcements/local-demo'
  for (let attempt = 0; attempt < 40; attempt++) {
    try {
      const response = await fetch(url, { signal: AbortSignal.timeout(1000), redirect: 'error' })
      const payload = await response.json()
      if (response.ok && payload.data?.id === 'local-demo') return true
    } catch { /* connection is not yet available on the host */ }
    await delay(250)
  }
  return false
}

const mode = process.argv[2]
if (!['check', 'serve'].includes(mode)) throw new Error('请选择 check 或 serve')
const runner = runLinux(mode)
const closed = once(runner, 'close')
const stop = () => runner.stdin.end()
process.once('SIGINT', stop)
process.once('SIGTERM', stop)
let ready = false
let tests
for await (const line of createInterface({ input: runner.stdout })) {
  const match = /^LOCAL_API_READY (\d+)$/.exec(line)
  if (!match) {
    console.log(line)
    continue
  }
  ready = await waitForLocalDemo(match[1])
  if (!ready) {
    console.error('未能从宿主机确认本地演示，请检查端口占用和 WSL 本机端口转发。')
    stop()
    continue
  }
  if (mode === 'serve') {
    console.log('本机演示已就绪，http://127.0.0.1:' + match[1] + '/health')
    console.log('请在微信开发者工具中导入当前仓库。所有人共用虚构身份，仅使用测试内容。按 Ctrl+C 清除临时数据。')
  } else {
    const test = spawn(process.execPath, ['node_modules/vitest/vitest.mjs', 'run', 'tests/integration'], {
      env: { ...localEnvironment(process.env), DEMO_API_PORT: match[1] }, stdio: 'inherit',
    })
    tests = once(test, 'close').finally(stop)
  }
}
const [code] = await closed
const [testCode] = tests ? await tests : [0]
if (!ready || code !== 0 || testCode !== 0) process.exitCode = 1
