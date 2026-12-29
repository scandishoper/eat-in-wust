import { spawn } from 'node:child_process'

export function runLinux(mode) {
  const command = ['bash', 'scripts/runtime.sh', mode]
  if (process.platform === 'win32') command.unshift('wsl.exe', '--exec')
  return spawn(command[0], command.slice(1), {
    stdio: ['pipe', 'pipe', 'inherit'],
    windowsHide: true,
  })
}
