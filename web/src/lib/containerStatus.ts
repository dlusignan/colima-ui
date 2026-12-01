import type { ContainerPort } from '@/lib/api/types'

export type ContainerHealth = 'running' | 'paused' | 'exited' | 'crashed' | 'other'

/**
 * Classifies a container from Docker's state and status text. `paused` comes from state `paused`
 * (Docker's status text then reads `Up 5 minutes (Paused)`). `crashed` means `Exited (N)` with N not 0.
 * `Created`, `Restarting (1) ...` and empty text are `other`.
 */
export function containerHealth(status: string, state = ''): ContainerHealth {
  const text = status.trim()
  if (state === 'paused' || /\(Paused\)/i.test(text)) return 'paused'
  if (/^Up\b/.test(text)) return 'running'
  const exited = /^Exited\b(?:\s*\((-?\d+)\))?/.exec(text)
  if (exited) return exited[1] !== undefined && Number(exited[1]) !== 0 ? 'crashed' : 'exited'
  return 'other'
}

/**
 * One label per port, deduplicated (Docker lists a published port once for 0.0.0.0 and once for ::):
 * `8080:80/tcp` published, `80/tcp` exposed only.
 */
export function formatPorts(ports: ContainerPort[]): string[] {
  const labels = ports.map((p) => {
    const target = `${p.containerPort}/${p.protocol}`
    return p.hostPort ? `${p.hostPort}:${target}` : target
  })
  return [...new Set(labels)]
}

/**
 * Like `formatPorts`, but runs of 3 or more consecutive ports of the same kind become one range label:
 * `4510-4559/tcp` exposed only, `8000-8003:9000-9003/tcp` published (host and container ports must both be
 * consecutive). Same kind means same protocol and same publish state. Order is kept.
 */
export function groupPorts(ports: ContainerPort[]): string[] {
  const seen = new Set<string>()
  const uniq = ports.filter((p) => {
    const k = `${p.hostPort ?? ''}:${p.containerPort}/${p.protocol}`
    if (seen.has(k)) return false
    seen.add(k)
    return true
  })
  const single = (p: ContainerPort) => {
    const target = `${p.containerPort}/${p.protocol}`
    return p.hostPort ? `${p.hostPort}:${target}` : target
  }
  const out: string[] = []
  let i = 0
  while (i < uniq.length) {
    let j = i
    while (j + 1 < uniq.length) {
      const a = uniq[j]
      const b = uniq[j + 1]
      const next =
        a.protocol === b.protocol &&
        !a.hostPort === !b.hostPort &&
        b.containerPort === a.containerPort + 1 &&
        (!a.hostPort || b.hostPort === a.hostPort + 1)
      if (!next) break
      j += 1
    }
    const first = uniq[i]
    const last = uniq[j]
    if (j - i + 1 >= 3) {
      const host = first.hostPort ? `${first.hostPort}-${last.hostPort}:` : ''
      out.push(`${host}${first.containerPort}-${last.containerPort}/${first.protocol}`)
    } else {
      for (let k = i; k <= j; k++) out.push(single(uniq[k]))
    }
    i = j + 1
  }
  return out
}

/**
 * The link for one `formatPorts` label: `http://localhost:{hostPort}` for a published TCP port, null for
 * an exposed-only port or any other protocol. The port number comes from the validated list, never the label text.
 */
export function portUrl(label: string, ports: ContainerPort[]): string | null {
  const p = ports.find((x) => x.hostPort && `${x.hostPort}:${x.containerPort}/${x.protocol}` === label)
  if (!p || p.protocol !== 'tcp' || !p.hostPort || !Number.isInteger(p.hostPort)) return null
  return `http://localhost:${p.hostPort}`
}

export interface ContainerBadge {
  key: string
  text: string
  label: string
  warn: boolean
}

/** Restart count at which a running or restarting container reads as a possible crash loop. */
export const CRASH_LOOP_RESTARTS = 5

/**
 * The trouble badges for one container. A null field gives no badge. `Exit N` only for an exited container
 * with a non-zero code; the crash-loop wording only while the container is running or restarting.
 */
export function containerBadges(c: {
  state: string
  restartCount: number | null
  oomKilled: boolean | null
  exitCode: number | null
}): ContainerBadge[] {
  const badges: ContainerBadge[] = []
  if (c.restartCount !== null && c.restartCount >= 1) {
    const loop = c.restartCount >= CRASH_LOOP_RESTARTS && (c.state === 'running' || c.state === 'restarting')
    const text = `Restarts: ${c.restartCount}`
    badges.push({ key: 'restarts', text, label: loop ? `${text}, possible crash loop` : text, warn: loop })
  }
  if (c.oomKilled === true) badges.push({ key: 'oom', text: 'Out of memory', label: 'Out of memory', warn: true })
  if (c.state === 'exited' && c.exitCode !== null && c.exitCode !== 0) {
    const text = `Exit ${c.exitCode}`
    badges.push({ key: 'exit', text, label: text, warn: true })
  }
  return badges
}
