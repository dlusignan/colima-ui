import { useEffect, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ApiError } from '@/lib/api/client'
import { api } from '@/lib/api/endpoints'
import { queryKeys } from '@/lib/api/keys'
import type { Job } from '@/lib/api/types'
import { useToast } from '@/lib/toast/useToast'
import { describeDockerError } from './describeDockerError'
import { forgetCleanup, loadCleanup, rememberCleanup } from './cleanupStore'

const POLL_MS = 2_000
const NOT_FOUND_RETRY_MS = 500

export interface RunningCleanup {
  jobId: string
  /** The last output line (the current step), or null before there is one. */
  lastLine: string | null
  cancelling: boolean
}

/**
 * Follows the Docker clean-up job of one profile, the way usePullJobs follows
 * pulls: it polls `GET /api/jobs/{id}` every 2 s while the job runs. The
 * outcome toast belongs to JobOutcomeToasts. When the job ends (any state, or
 * it is gone after a backend restart) the Docker lists and the usage refresh.
 * A 409 `conflict` on start adopts the job that already runs.
 */
export function useCleanupJob(profile: string) {
  const queryClient = useQueryClient()
  const toast = useToast()
  const [jobId, setJobId] = useState<string | null>(() => loadCleanup(profile))
  const [cancelling, setCancelling] = useState(false)

  const query = useQuery({
    queryKey: queryKeys.job(jobId ?? ''),
    queryFn: ({ signal }) => api.getJob(jobId as string, signal),
    enabled: jobId !== null,
    refetchInterval: (q: { state: { data?: Job } }) => (q.state.data?.state === 'running' ? POLL_MS : false),
    retry: (count, error) =>
      error instanceof ApiError ? error.code === 'job_not_found' && count < 1 : count < 2,
    retryDelay: NOT_FOUND_RETRY_MS,
  })

  const gone = query.error instanceof ApiError && query.error.code === 'job_not_found'
  const ended = jobId !== null && (gone || (query.data !== undefined && query.data.state !== 'running'))
  const handled = useRef(new Set<string>())
  useEffect(() => {
    if (!ended || jobId === null || handled.current.has(jobId)) return
    handled.current.add(jobId)
    forgetCleanup(profile)
    setJobId(null)
    setCancelling(false)
    for (const key of [
      queryKeys.usage(profile),
      queryKeys.engine(profile),
      queryKeys.images(profile),
      queryKeys.containers(profile),
      queryKeys.volumes(profile),
      queryKeys.networks(profile),
    ]) {
      void queryClient.invalidateQueries({ queryKey: key })
    }
  }, [ended, jobId, profile, queryClient])

  const track = (id: string) => {
    rememberCleanup(profile, id)
    handled.current.delete(id)
    setCancelling(false)
    setJobId(id)
  }

  const start = useMutation({
    mutationFn: () => api.startDockerCleanup(profile),
    onSuccess: (accepted) => track(accepted.jobId),
    onError: (error) => {
      if (error instanceof ApiError && error.status === 409 && error.code === 'conflict') {
        const id = error.details.jobId
        if (typeof id === 'string' && id !== '') {
          track(id)
          toast.info({ title: 'A clean-up is already running on this profile. Following it.', key: `docker:${profile}:cleanup:adopt` })
          return
        }
      }
      if (error instanceof ApiError && error.code === 'profile_busy') {
        toast.error({
          title: 'Could not start the clean-up',
          description: 'A start, stop or restart is running on this profile. Try again when it has finished.',
          key: `docker:${profile}:cleanup:busy`,
        })
        return
      }
      const title = 'Could not start the clean-up'
      const description = describeDockerError(error, title)
      if (description === '') return
      const code = error instanceof ApiError ? `${error.status}:${error.code}` : 'unknown'
      toast.error({ title, description, key: `docker:${profile}:cleanup:${code}` })
    },
  })

  const cancel = useMutation({
    mutationFn: (id: string) => api.cancelJob(id),
    onSuccess: (job) => queryClient.setQueryData(queryKeys.job(job.id), job),
    onError: (error, id) => {
      if (error instanceof ApiError && error.code === 'job_not_running') {
        void queryClient.invalidateQueries({ queryKey: queryKeys.job(id) })
        return
      }
      setCancelling(false)
      if (error instanceof ApiError && error.status === 401) return
      toast.error({
        title: 'Could not cancel the clean-up',
        description: error instanceof ApiError && error.status !== 0 ? error.message : 'Could not reach the server.',
        key: `docker:${profile}:cleanup-cancel`,
      })
    },
  })

  const lines = query.data?.output ?? []
  const running: RunningCleanup | null =
    jobId !== null && !ended
      ? { jobId, lastLine: lines.length > 0 ? lines[lines.length - 1].line : null, cancelling }
      : null

  return {
    running,
    /** True from the click until the 202 (or an error): blocks a second request. */
    starting: start.isPending,
    start: () => {
      if (start.isPending || jobId !== null) return
      start.mutate()
    },
    cancel: () => {
      if (jobId === null || cancelling) return
      setCancelling(true)
      cancel.mutate(jobId)
    },
  }
}
