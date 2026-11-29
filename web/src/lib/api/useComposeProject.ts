import { useQuery } from '@tanstack/react-query'
import { useStreamConnected } from '@/lib/events/hooks'
import { CONTAINERS_LIVE_REFETCH_MS, CONTAINERS_REFETCH_MS } from './useContainers'
import { api } from './endpoints'
import { queryKeys } from './keys'

/** One Compose project, refreshed like the container list: by Docker events, with a 30 s poll while the stream is open and 5 s otherwise. */
export function useComposeProject(profile: string, project: string, enabled: boolean) {
  const live = useStreamConnected()
  return useQuery({
    queryKey: queryKeys.composeProject(profile, project),
    queryFn: ({ signal }) => api.getComposeProject(profile, project, signal),
    enabled,
    refetchInterval: live ? CONTAINERS_LIVE_REFETCH_MS : CONTAINERS_REFETCH_MS,
    retry: false,
  })
}
