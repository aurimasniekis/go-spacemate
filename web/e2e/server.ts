import { spawn, type ChildProcess } from 'node:child_process'
import { closeSync, mkdirSync, openSync, readFileSync, rmSync } from 'node:fs'
import net from 'node:net'
import path from 'node:path'

const BIN = process.env.SPACEMATE_BIN ?? path.resolve('../bin/spacemate')
export const ADMIN = { username: 'admin', password: 'e2e-admin-password' }

const running = new Set<ChildProcess>()
// A worker that dies must not leave servers behind.
process.on('exit', () => running.forEach((c) => c.kill('SIGKILL')))

const freePort = () =>
  new Promise<number>((resolve, reject) => {
    const s = net.createServer()
    s.on('error', reject)
    s.listen(0, '127.0.0.1', () => {
      const { port } = s.address() as net.AddressInfo
      s.close(() => resolve(port))
    })
  })

export interface Server {
  url: string
  /** What it wrote so far. */
  log: () => string
  stop: () => Promise<void>
}

/** startServer runs the real server on a free port. The data directory is new, unless `keep`. */
export async function startServer(name: string, { env = {}, keep = false, admin = true }: { env?: Record<string, string>; keep?: boolean; admin?: boolean } = {}): Promise<Server> {
  const dir = path.resolve('.e2e', name)
  if (!keep) rmSync(dir, { recursive: true, force: true })
  mkdirSync(dir, { recursive: true })
  const listen = `127.0.0.1:${await freePort()}`
  const url = `http://${listen}`
  const file = path.join(dir, 'server.log')
  const log = () => readFileSync(file, 'utf8')
  const fd = openSync(file, 'a')
  const own = Object.fromEntries(Object.entries(process.env).filter(([k]) => !k.startsWith('SPACEMATE_')))
  const child = spawn(BIN, ['serve'], {
    cwd: dir,
    stdio: ['ignore', fd, fd],
    env: {
      ...own,
      SPACEMATE_HTTP_LISTEN: listen,
      SPACEMATE_HTTP_EXTERNAL_URL: url,
      SPACEMATE_DATA_DIR: path.join(dir, 'data'),
      SPACEMATE_FEATURES_MCP: 'true',
      SPACEMATE_FEATURES_PULSE: 'true',
      SPACEMATE_FEATURES_WEBHOOKS: 'true',
      SPACEMATE_FEATURES_TERRALINK: 'true',
      ...(admin ? { SPACEMATE_BOOTSTRAP_USERNAME: ADMIN.username, SPACEMATE_BOOTSTRAP_PASSWORD: ADMIN.password } : {}),
      ...env,
    },
  })
  closeSync(fd)
  return started(child, url, log, () => fetch(`${url}/readyz`).then((r) => r.ok, () => false))
}

/** The password of everybody in the demo. */
export const DEMO_PASSWORD = 'demo-password'

/**
 * startDemo runs the demo: the real server with data in it, beside a pretended
 * SpaceMan, Slack and Claude. Nothing in it says how the real ones behave.
 */
export async function startDemo(name: string): Promise<Server> {
  const dir = path.resolve('.e2e', name)
  mkdirSync(dir, { recursive: true })
  const port = await freePort()
  const file = path.join(dir, 'demo.log')
  const fd = openSync(file, 'w')
  const child = spawn(path.resolve('../bin/spacemate-demo'), ['-listen', `127.0.0.1:${port}`], { cwd: dir, stdio: ['ignore', fd, fd] })
  closeSync(fd)
  const log = () => readFileSync(file, 'utf8')
  // It says where it is once the data is in.
  return started(child, `http://localhost:${port}`, log, () => Promise.resolve(log().includes('with demo data')))
}

async function started(child: ChildProcess, url: string, log: () => string, ready: () => Promise<boolean>): Promise<Server> {
  running.add(child)
  child.on('exit', () => running.delete(child))
  const deadline = Date.now() + 15_000
  for (;;) {
    if (child.exitCode !== null) throw new Error(`the server ended with ${child.exitCode}:\n${log().slice(-3000)}`)
    if (Date.now() > deadline) throw new Error(`the server is not ready:\n${log().slice(-3000)}`)
    if (await ready()) break
    await new Promise((r) => setTimeout(r, 50))
  }
  return {
    url,
    log,
    stop: () =>
      new Promise<void>((resolve) => {
        if (child.exitCode !== null || child.signalCode !== null) return resolve()
        const t = setTimeout(() => child.kill('SIGKILL'), 5_000)
        child.once('exit', () => (clearTimeout(t), resolve()))
        child.kill('SIGTERM')
      }),
  }
}
