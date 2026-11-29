import { useQuery } from '@tanstack/react-query'
import { api } from './endpoints'
import { queryKeys } from './keys'

/** One merged log snapshot. A new filter or tail fetches once; otherwise only `refetch` (Refresh) does. No polling, no follow. */
export function useComposeLogs(profile: string, project: string, service: string, tail: number, enabled: boolean) {
  return useQuery({
    queryKey: queryKeys.composeLogs(profile, project, service, tail),
    queryFn: ({ signal }) => api.getComposeLogs(profile, project, { tail, ...(service !== '' ? { service } : {}) }, signal),
    enabled,
    retry: false,
    gcTime: 0,
    staleTime: Infinity,
    refetchInterval: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })
}
