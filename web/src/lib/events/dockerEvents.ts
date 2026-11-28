// Turns docker.event messages into query invalidations: at most one per
// second per query, leading edge first so the table reacts at once.

import type { QueryClient } from '@tanstack/react-query'
import { queryKeys } from '@/lib/api/keys'
import type { DockerEvent, DockerEventType } from './types'

export const INVALIDATE_INTERVAL_MS = 1000

type Resource = 'containers' | 'images' | 'volumes' | 'networks' | 'engine'

/** The list segment of a profile query key: ['profiles', name, <segment>, ...]. */
const ALL: readonly Resource[] = ['containers', 'images', 'volumes', 'networks', 'engine']

/** The engine overview shows counts of every kind, so any event refreshes it too. */
const BY_TYPE: Record<DockerEventType, readonly Resource[]> = {
  container: ['containers', 'engine'],
  image: ['images', 'engine'],
  volume: ['volumes', 'engine'],
  network: ['networks', 'engine'],
}

const KEY: Record<Resource, (profile: string) => readonly unknown[]> = {
  containers: queryKeys.containers,
  images: queryKeys.images,
  volumes: queryKeys.volumes,
  networks: queryKeys.networks,
  engine: queryKeys.engine,
}

export class DockerInvalidator {
  private last = new Map<string, number>()
  private timers = new Map<string, ReturnType<typeof setTimeout>>()

  private readonly queryClient: QueryClient
  private readonly now: () => number

  constructor(queryClient: QueryClient, now: () => number = Date.now) {
    this.queryClient = queryClient
    this.now = now
  }

  event(e: DockerEvent) {
    const resources = BY_TYPE[e.type]
    if (!resources) return
    for (const r of resources) this.request(e.profile, r)
  }

  /** Some events may be missing: refresh every Docker list of the profile. */
  dropped(profile: string) {
    for (const r of ALL) this.request(profile, r)
  }

  /** After a reconnect: every Docker list of every profile, now. */
  all() {
    this.cancel()
    void this.queryClient.invalidateQueries({
      predicate: ({ queryKey }) =>
        queryKey[0] === 'profiles' && ALL.includes(queryKey[2] as Resource),
    })
  }

  cancel() {
    this.timers.forEach((t) => clearTimeout(t))
    this.timers.clear()
  }

  private request(profile: string, resource: Resource) {
    const id = `${profile}\u0000${resource}`
    if (this.timers.has(id)) return // a trailing refresh is already queued
    const wait = (this.last.get(id) ?? -Infinity) + INVALIDATE_INTERVAL_MS - this.now()
    if (wait <= 0) {
      this.fire(id, profile, resource)
      return
    }
    this.timers.set(
      id,
      setTimeout(() => {
        this.timers.delete(id)
        this.fire(id, profile, resource)
      }, wait),
    )
  }

  private fire(id: string, profile: string, resource: Resource) {
    this.last.set(id, this.now())
    void this.queryClient.invalidateQueries({ queryKey: KEY[resource](profile) })
  }
}
