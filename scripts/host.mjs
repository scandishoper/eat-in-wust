import { spawn } from 'node:child_process'

// The demo inherits tools and system paths only, never a deployed app's settings.
export function localEnvironment(source) {
  const allowed = new Set([
    'PATH', 'PATHEXT', 'COMSPEC', 'SYSTEMROOT', 'WINDIR', 'HOME', 'USERPROFILE', 'APPDATA', 'LOCALAPPDATA',
    'TEMP', 'TMP', 'TMPDIR', 'LANG', 'LC_ALL', 'TZ', 'CI', 'NO_COLOR', 'XDG_CACHE_HOME', 'XDG_RUNTIME_DIR',
    'GOPATH', 'GOMODCACHE', 'GOCACHE', 'GOMAXPROCS', 'GOPROXY', 'PG_BIN', 'CC', 'CXX',
    'SSL_CERT_FILE', 'SSL_CERT_DIR', 'HTTP_PROXY', 'HTTPS_PROXY', 'NO_PROXY',
  ])
  return Object.fromEntries(Object.entries(source).filter(([key]) => allowed.has(key.toUpperCase())))
}

export function runLinux(mode) {
  const command = ['bash', 'scripts/runtime.sh', mode]
  if (process.platform === 'win32') command.unshift('wsl.exe', '--exec')
  return spawn(command[0], command.slice(1), {
    env: localEnvironment(process.env),
    stdio: ['pipe', 'pipe', 'inherit'],
    windowsHide: true,
  })
}
