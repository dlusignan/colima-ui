import { useQuery } from '@tanstack/react-query'
import { useStreamConnected } from '@/lib/events/hooks'
import { api } from './endpoints'
import { queryKeys } from './keys'

export const CONTAINERS_REFETCH_MS = 5_000
/** Slow fallback while the event stream is open: events drive the refreshes. */
export const CONTAINERS_LIVE_REFETCH_MS = 30_000

/** Container usage, polled while `enabled` (the profile is running). */
export function useContainers(profile: string, enabled: boolean) {
  const live = useStreamConnected()
  return useQuery({
    queryKey: queryKeys.containers(profile),
    queryFn: ({ signal }) => api.getContainers(profile, signal),
    enabled,
    refetchInterval: live ? CONTAINERS_LIVE_REFETCH_MS : CONTAINERS_REFETCH_MS,
    retry: false,
  })
}
