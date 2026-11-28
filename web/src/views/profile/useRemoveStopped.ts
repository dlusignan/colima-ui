import { useRef } from 'react'
import { api } from '@/lib/api/endpoints'
import type { Container } from '@/lib/api/types'
import { useDockerMutation } from '@/views/docker/useDockerMutation'
import { describeContainerActionError, pruneContainersTitle, shortIdNames } from './containerActionText'

/**
 * Remove all stopped: the prune mutation. `all` is every container the table holds (to turn the short ids of
 * the answer into names); a second confirm while the call runs is ignored.
 */
export function useRemoveStopped(profile: string, all: Container[]) {
  const inFlight = useRef(false)
  const mutation = useDockerMutation<void, Awaited<ReturnType<typeof api.pruneContainers>>>({
    profile,
    section: 'containers',
    action: 'container-prune',
    mutationFn: () => api.pruneContainers(profile),
    successTitle: (result) => pruneContainersTitle(result, shortIdNames(all)),
    errorTitle: () => 'Could not remove the stopped containers',
    describeError: describeContainerActionError,
    onSettled: () => {
      inFlight.current = false
    },
  })
  return {
    pending: mutation.isPending,
    run: () => {
      if (inFlight.current) return
      inFlight.current = true
      mutation.run()
    },
  }
}

export type RemoveStopped = ReturnType<typeof useRemoveStopped>
