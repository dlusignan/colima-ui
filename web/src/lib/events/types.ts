import type { JobFinishedEvent, JobOutputEvent, MetricEvent } from '@/lib/api/types'

export type { JobFinishedEvent, JobOutputEvent, MetricEvent }

export type DockerEventType = 'container' | 'image' | 'volume' | 'network'

/** `docker.event` (docs/api.md 5.3): a hint to refetch, never state. */
export interface DockerEvent {
  profile: string
  type: DockerEventType
  action: string
  /** Container events only. */
  id?: string
  /** Container events only; plain text, may be missing. */
  name?: string
  /** A container `die` only. */
  exitCode?: number
}

/** `docker.events_dropped`: some events of the profile may be missing, refetch every Docker list. */
export interface DockerEventsDroppedEvent {
  profile: string
}

export type ConnectionState = 'connecting' | 'open' | 'reconnecting' | 'closed'

export interface EventMap {
  'job.output': JobOutputEvent
  'job.finished': JobFinishedEvent
  metric: MetricEvent
  'docker.event': DockerEvent
  'docker.events_dropped': DockerEventsDroppedEvent
}

/** Client side filter. The one connection always carries every profile. */
export interface EventFilter {
  profile?: string
  jobId?: string
  scope?: string
}

export interface JobLine {
  seq: number
  line: string
}

/** What the hooks and stores need from a stream client (the real one or a fake). */
export interface EventStreamSource {
  connect(): void
  close(): void
  getState(): ConnectionState
  /** Number of re-opens after the first open. Rises on every reconnect. */
  getEpoch(): number
  subscribe<K extends keyof EventMap>(
    type: K,
    listener: (event: EventMap[K]) => void,
    filter?: EventFilter,
  ): () => void
  /** Called when the stream opens again after an earlier open. */
  onResync(callback: () => void): () => void
  /** Called on every state or epoch change. */
  onStateChange(callback: () => void): () => void
}
