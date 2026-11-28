import { ApiError } from '@/lib/api/client'
import type { ComposeVerb } from '@/lib/api/types'
import { describeDockerError } from '@/views/docker/describeDockerError'

/** Present participle shown in the banner, keyed by the job action the server reports. */
export const COMPOSE_ING: Record<string, string> = {
  'compose-start': 'Starting',
  'compose-stop': 'Stopping',
  'compose-restart': 'Restarting',
  'compose-remove': 'Removing',
}

export const COMPOSE_VERB_TITLE: Record<ComposeVerb, string> = {
  start: 'Could not start the project',
  stop: 'Could not stop the project',
  restart: 'Could not restart the project',
  remove: 'Could not remove the project',
}

/** Fixed error texts for the project routes; server text is never shown. */
export function describeComposeError(error: unknown, fallback: string): string {
  if (error instanceof ApiError) {
    if (error.status === 404) return 'That project no longer exists (its containers are gone). The list was refreshed.'
    if (error.code === 'profile_busy') return 'A job is running on this profile. Try again when it finishes.'
    if (error.status === 409 && error.code === 'invalid_state') {
      if (error.details.reason === 'project_running') {
        return 'Some containers of this project are still running. Stop the project first, then remove it.'
      }
      return 'The VM is not running, it does not use Docker, or the project has too many containers.'
    }
    if (error.status === 409 && error.code === 'conflict') {
      return error.details.limit !== undefined
        ? 'This profile already runs 2 project jobs. Wait for one to finish or cancel it, then try again.'
        : 'A job is already running on this project.'
    }
    if (error.status === 422) return 'The server did not accept the confirmation. Reload the page and try again.'
    if (error.status !== 0 && error.status !== 401 && error.code !== 'docker_unavailable' && error.code !== 'shutting_down') {
      return fallback
    }
  }
  return describeDockerError(error, fallback)
}
