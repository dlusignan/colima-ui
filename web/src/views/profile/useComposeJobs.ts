import { useEffect, useRef, useState } from 'react'
import { useMutation, useQueries, useQueryClient } from '@tanstack/react-query'
import { ApiError } from '@/lib/api/client'
import { api } from '@/lib/api/endpoints'
import { queryKeys } from '@/lib/api/keys'
import type { ComposeVerb, Job } from '@/lib/api/types'
import { useToast } from '@/lib/toast/useToast'
import { COMPOSE_VERB_TITLE, describeComposeError } from './composeText'

const POLL_MS = 2_000
const NOT_FOUND_RETRY_MS = 500

interface TrackedProject {
  jobId: string
  project: string
}

export interface RunningProject extends TrackedProject {
  /** The job action the server reported (`compose-stop`), or null until the first read. */
  action: string | null
  /** The newest progress line, or null before there is one. */
  lastLine: string | null
  cancelling: boolean
}

/**
 * Follows the Compose project jobs of one profile the way usePullJobs follows
 * pulls: it polls `GET /api/jobs/{id}` every 2 s while a job runs. The outcome
 * toast belongs to JobOutcomeToasts. The containers query refetches on every
 * progress line and when the job ends, so rows move between the tables. A 409
 * `conflict` adopts the running job from `details.jobId`. Tracking lives in
 * memory: after a reload the next attempt hits the same 409 and adopts the job.
 */
export function useComposeJobs(profile: string) {
  const queryClient = useQueryClient()
  const toast = useToast()
  const [all, setAll] = useState<(TrackedProject & { profile: string })[]>([])
  const [cancelling, setCancelling] = useState<ReadonlySet<string>>(new Set())
  const mine = all.filter((p) => p.profile === profile)

  const results = useQueries({
    queries: mine.map((p) => ({
      queryKey: queryKeys.job(p.jobId),
      queryFn: ({ signal }: { signal: AbortSignal }) => api.getJob(p.jobId, signal),
      refetchInterval: (query: { state: { data?: Job } }) =>
        query.state.data?.state === 'running' ? POLL_MS : false,
      retry: (count: number, error: unknown) =>
        error instanceof ApiError ? error.code === 'job_not_found' && count < 1 : count < 2,
      retryDelay: NOT_FOUND_RETRY_MS,
    })),
  })

  const running: RunningProject[] = []
  const ended: string[] = []
  mine.forEach((p, i) => {
    const r = results[i]
    const gone = r?.error instanceof ApiError && r.error.code === 'job_not_found'
    if (gone || (r?.data && r.data.state !== 'running')) {
      ended.push(p.jobId)
      return
    }
    const lines = r?.data?.output ?? []
    running.push({
      jobId: p.jobId,
      project: p.project,
      action: r?.data?.action ?? null,
      lastLine: lines.length > 0 ? lines[lines.length - 1].line : null,
      cancelling: cancelling.has(p.jobId),
    })
  })

  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: queryKeys.containers(profile) })
    void queryClient.invalidateQueries({ queryKey: queryKeys.engine(profile) })
  }

  // Rows move while the job works: refetch whenever a progress line arrives, and once more when it ends.
  const progressKey = running.map((r) => `${r.jobId}:${r.lastLine ?? ''}`).join('|')
  useEffect(() => {
    if (progressKey) void queryClient.invalidateQueries({ queryKey: queryKeys.containers(profile) })
  }, [progressKey, profile, queryClient])

  const handled = useRef(new Set<string>())
  const endedKey = ended.join('|')
  useEffect(() => {
    let any = false
    for (const id of endedKey ? endedKey.split('|') : []) {
      if (handled.current.has(id)) continue
      handled.current.add(id)
      any = true
    }
    if (any) {
      setAll((prev) => prev.filter((p) => !handled.current.has(p.jobId)))
      void queryClient.invalidateQueries({ queryKey: queryKeys.containers(profile) })
      void queryClient.invalidateQueries({ queryKey: queryKeys.engine(profile) })
    }
  }, [endedKey, profile, queryClient])

  const track = (jobId: string, project: string) =>
    setAll((prev) => [...prev.filter((p) => p.jobId !== jobId), { profile, jobId, project }])

  const inFlight = useRef(false)
  const start = useMutation({
    mutationFn: ({ project, verb }: { project: string; verb: ComposeVerb }) =>
      api.composeProject(profile, project, verb),
    onSuccess: (accepted, { project }) => track(accepted.jobId, project),
    onError: (error, { project, verb }) => {
      if (error instanceof ApiError && error.status === 401) return
      const adopted = error instanceof ApiError && error.code === 'conflict' ? error.details.jobId : undefined
      if (typeof adopted === 'string' && adopted !== '') {
        track(adopted, project)
        toast.info({
          title: `A job is already running on project ${project}`,
          description: 'Following that job instead.',
          key: `compose:${profile}:${project}:adopt`,
        })
        return
      }
      const title = COMPOSE_VERB_TITLE[verb]
      const code = error instanceof ApiError ? `${error.status}:${error.code}` : 'unknown'
      toast.error({
        title,
        description: describeComposeError(error, title),
        key: `compose:${profile}:${project}:${verb}:${code}`,
      })
    },
    onSettled: () => {
      inFlight.current = false
      refresh()
    },
  })

  const cancel = useMutation({
    mutationFn: (jobId: string) => api.cancelJob(jobId),
    onSuccess: (job) => queryClient.setQueryData(queryKeys.job(job.id), job),
    onError: (error, jobId) => {
      if (error instanceof ApiError && error.code === 'job_not_running') {
        void queryClient.invalidateQueries({ queryKey: queryKeys.job(jobId) })
        return
      }
      setCancelling((prev) => {
        const next = new Set(prev)
        next.delete(jobId)
        return next
      })
      if (error instanceof ApiError && error.status === 401) return
      toast.error({
        title: 'Could not cancel the project job',
        description: error instanceof ApiError && error.status === 0 ? 'Could not reach the server.' : 'The server refused to cancel it.',
        key: `compose-cancel:${jobId}`,
      })
    },
  })

  return {
    running,
    /** Projects whose job runs, or whose request is still in flight: their buttons stay disabled. */
    busyProjects: new Set([...running.map((r) => r.project), ...(start.isPending ? [start.variables?.project ?? ''] : [])]),
    /** Sends one request; a second call while one is in flight is ignored (double confirm). */
    run: (project: string, verb: ComposeVerb) => {
      if (inFlight.current) return
      inFlight.current = true
      start.mutate({ project, verb })
    },
    cancel: (jobId: string) => {
      if (cancelling.has(jobId)) return
      setCancelling((prev) => new Set(prev).add(jobId))
      cancel.mutate(jobId)
    },
  }
}

export type ComposeJobs = ReturnType<typeof useComposeJobs>
