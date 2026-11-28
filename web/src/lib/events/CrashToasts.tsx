import { useRef } from 'react'
import { useNavigate } from 'react-router-dom'
import { useToast } from '@/lib/toast/useToast'
import { useEventListener } from './hooks'
import type { DockerEvent } from './types'

/** A die this soon after a kill or stop of the same container was asked for (by us or a terminal). */
export const STOP_WINDOW_MS = 15_000
export const DEDUP_WINDOW_MS = 30_000
export const RATE_WINDOW_MS = 10_000
export const RATE_MAX = 3

/**
 * Toasts when a container dies on its own: a die with a non-zero exit code
 * that no kill or stop announced, or an out-of-memory kill. Renders nothing.
 * Only events received after mount count. The name comes from the event and is
 * shown as plain text. Needs the toast provider, the router and the event
 * stream above it.
 */
export function CrashToasts(): null {
  const toast = useToast()
  const navigate = useNavigate()
  const stops = useRef(new Map<string, number>())
  const toasted = useRef(new Map<string, number>())
  const recent = useRef<number[]>([])
  const summaryAt = useRef(-Infinity)

  useEventListener('docker.event', (e: DockerEvent) => {
    if (e.type !== 'container' || !e.id) return
    const now = Date.now()
    if (e.action === 'kill' || e.action === 'stop') {
      stops.current.set(e.id, now)
      return
    }
    let title: string
    if (e.action === 'die') {
      if (typeof e.exitCode !== 'number' || e.exitCode === 0) return
      const stopped = stops.current.get(e.id)
      if (stopped !== undefined && now - stopped <= STOP_WINDOW_MS) return
      title = `${label(e)} stopped with exit code ${e.exitCode}`
    } else if (e.action === 'oom') {
      title = `${label(e)} was killed: out of memory`
    } else {
      return
    }

    for (const [id, at] of stops.current) if (now - at > STOP_WINDOW_MS) stops.current.delete(id)
    for (const [id, at] of toasted.current) if (now - at > DEDUP_WINDOW_MS) toasted.current.delete(id)
    const before = toasted.current.get(e.id)
    if (before !== undefined && now - before <= DEDUP_WINDOW_MS) return
    toasted.current.set(e.id, now)

    recent.current = recent.current.filter((t) => now - t <= RATE_WINDOW_MS)
    const path = `/profiles/${encodeURIComponent(e.profile)}`
    const action = { label: 'View containers', href: path, onClick: () => navigate(path) }
    if (recent.current.length >= RATE_MAX) {
      if (now - summaryAt.current > RATE_WINDOW_MS) {
        summaryAt.current = now
        toast.error({ title: 'More containers stopped unexpectedly', key: 'crash-summary', action })
      }
      return
    }
    recent.current.push(now)
    toast.error({ title, key: `crash-${e.id}`, action })
  })
  return null
}

function label(e: DockerEvent): string {
  return e.name || `Container ${e.id?.slice(0, 12)}`
}
