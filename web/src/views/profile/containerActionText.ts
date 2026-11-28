import { ApiError } from '@/lib/api/client'
import type { ContainerHealth } from '@/lib/containerStatus'
import { formatBytes } from '@/lib/format'
import type { ContainerPruneResult } from '@/lib/api/types'
import { describeDockerError } from '@/views/docker/describeDockerError'

export type ContainerActionName = 'start' | 'stop' | 'restart' | 'pause' | 'unpause' | 'remove'

export const PAST: Record<ContainerActionName, string> = { start: 'Started', stop: 'Stopped', restart: 'Restarted', pause: 'Paused', unpause: 'Unpaused', remove: 'Removed' }

/** Fixed error texts for the container action routes; server text is never shown. */
export function describeContainerActionError(error: unknown, fallback: string): string {
  if (error instanceof ApiError) {
    if (error.status === 404) return 'That container no longer exists (already gone). The list was refreshed.'
    if (error.code === 'profile_busy') return 'A job is running on this profile. Try again when it finishes.'
    if (error.code === 'invalid_state') return 'The VM is not running.'
    if (error.status === 409) return 'Docker refused to change this container in its current state.'
    if (error.status === 422) return 'That is not a valid container id. Refresh the list and try again.'
    if (error.status !== 0 && error.status !== 401 && error.code !== 'docker_unavailable' && error.code !== 'shutting_down') {
      return fallback
    }
  }
  return describeDockerError(error, fallback)
}

/** Toast title for a finished action; `changed` false means Docker found it already in that state. */
export function containerActionTitle(action: ContainerActionName, name: string, changed: boolean): string {
  if (changed) return `${PAST[action]} ${name}`
  if (action === 'pause') return `${name} is already paused`
  if (action === 'unpause') return `${name} is not paused`
  return action === 'start' ? `${name} is already running` : `${name} is already stopped`
}

/** Which actions a container offers: exited or crashed start or remove, other states remove only (the server refuses what Docker keeps), running pause, stop or restart, paused unpause. */
export function actionsFor(health: ContainerHealth): ContainerActionName[] {
  if (health === 'exited' || health === 'crashed') return ['start', 'remove']
  if (health === 'running') return ['pause', 'stop', 'restart']
  if (health === 'paused') return ['unpause']
  return health === 'other' ? ['remove'] : []
}

const count = (n: number) => `${n} ${n === 1 ? 'container' : 'containers'}`

/** Short id (first 12 characters of the full id) to name, for the containers the table holds. */
export function shortIdNames(list: { fullId: string; name: string }[]): Map<string, string> {
  return new Map(list.filter((c) => c.fullId.length >= 12).map((c) => [c.fullId.slice(0, 12), c.name]))
}

/** Toast title of a finished Remove all stopped, honest about figures the server could not read. Ids are shown as names where the table knows them. */
export function pruneContainersTitle(r: ContainerPruneResult, names: Map<string, string>): string {
  if (!r.resultComplete || r.removedCount === null) {
    return 'Remove all stopped ran and some containers were removed. The exact result is unknown, refresh the list to see what is left.'
  }
  if (r.removedCount === 0) return 'No stopped containers were removed.'
  let title = `Removed ${count(r.removedCount)}`
  if (r.reclaimedBytes !== null) title += `, freed ${formatBytes(r.reclaimedBytes)}`
  const shown = r.removed.slice(0, 5).map((id) => names.get(id) ?? id)
  if (shown.length > 0) title += `: ${shown.join(', ')}`
  if (r.removed.length > shown.length) title += `, and ${r.removed.length - shown.length} more`
  if (r.truncated) title += ' (not every container is listed)'
  return title
}
