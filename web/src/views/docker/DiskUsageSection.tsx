import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ApiError } from '@/lib/api/client'
import { api } from '@/lib/api/endpoints'
import { queryKeys } from '@/lib/api/keys'
import { formatCount } from '@/lib/format'
import { useToast } from '@/lib/toast/useToast'
import type { DockerUsage, Profile } from '@/lib/api/types'
import type { DockerAction } from './ActionButton'
import { CleanupBanner } from './CleanupBanner'
import { CleanupDialog } from './CleanupDialog'
import { buildCacheTitle, bytesOrUnknown, nothingToClean, reclaimablePercent } from './diskUsageText'
import { describeDockerError } from './describeDockerError'
import { SectionError, noteClass } from './SectionState'
import { SectionToolbar } from './SectionToolbar'
import { useCleanupJob } from './useCleanupJob'

const ROWS: ReadonlyArray<readonly [keyof DockerUsage, string]> = [
  ['images', 'Images'],
  ['containers', 'Containers'],
  ['volumes', 'Volumes'],
  ['buildCache', 'Build cache'],
]

/**
 * Disk usage per category with what a clean-up could free, plus the two
 * clean-up actions. The usage is read once when the tab shows (and when the
 * profile runs), then only after a clean-up or a build cache clear: no polling.
 */
export function DiskUsageSection({ profile }: { profile: Profile }) {
  const running = profile.status === 'running'
  const queryClient = useQueryClient()
  const toast = useToast()
  const [cleaning, setCleaning] = useState(false)
  const job = useCleanupJob(profile.name)

  const query = useQuery({
    queryKey: queryKeys.usage(profile.name),
    queryFn: ({ signal }) => api.getDockerUsage(profile.name, signal),
    enabled: running,
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    retry: false,
  })

  // The same read the clean-up dialog opens with: it tells the button whether anything is left to remove.
  const preview = useQuery({
    queryKey: [...queryKeys.usage(profile.name), 'cleanup-preview'] as const,
    queryFn: ({ signal }) => api.getDockerCleanupPreview(profile.name, signal),
    enabled: running,
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    retry: false,
  })

  const clearCache = useMutation({
    mutationFn: () => api.pruneBuildCache(profile.name),
    onSuccess: (result) => toast.success({ title: buildCacheTitle(result), key: `docker:${profile.name}:build-cache` }),
    onError: (error) => {
      const title = 'Could not clear the build cache'
      const description = describeDockerError(error, title)
      if (description === '') return
      const code = error instanceof ApiError ? `${error.status}:${error.code}` : 'unknown'
      toast.error({ title, description, key: `docker:${profile.name}:build-cache:${code}` })
    },
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.usage(profile.name) }),
        queryClient.invalidateQueries({ queryKey: queryKeys.engine(profile.name) }),
      ]),
  })

  let reason: string | undefined
  if (!running) reason = 'Start the profile to use these actions.'
  else if (profile.activeJobId !== null) reason = 'A start, stop or restart is running on this profile.'
  else if (job.running || job.starting) reason = 'A clean-up is running.'

  // Empty reasons: only a known zero disables. An unknown or null figure never guesses, so it stays enabled.
  const usageLoading = running && query.isPending
  const previewLoading = running && preview.isPending
  const cacheReason = usageLoading
    ? 'Usage not loaded yet'
    : query.data?.buildCache.reclaimableBytes === 0
      ? 'No build cache to clear'
      : undefined
  const cleanReason =
    usageLoading || previewLoading
      ? 'Usage not loaded yet'
      : preview.data && nothingToClean(preview.data)
        ? 'Nothing to clean up'
        : undefined

  const actions: DockerAction[] = [
    {
      id: 'clear-build-cache',
      disabledReason: cacheReason,
      label: 'Clear build cache',
      pending: clearCache.isPending,
      onSelect: () => {
        if (!clearCache.isPending) clearCache.mutate()
      },
      confirm: {
        title: 'Clear the build cache?',
        description:
          'Deletes the whole Docker build cache of this profile. This cannot be undone, but builds can produce it again, only slower.',
        confirmLabel: 'Clear build cache',
        destructive: true,
      },
    },
    { id: 'clean-up', label: 'Clean up unused', disabledReason: cleanReason, onSelect: () => setCleaning(true), pending: job.starting },
  ]

  let body
  if (!running) {
    body = <p className={noteClass}>Start the profile to see its disk usage.</p>
  } else if (query.isPending) {
    body = <p className={noteClass}>Loading disk usage…</p>
  } else if (query.isError && !query.data) {
    body = (
      <SectionError
        error={query.error}
        fallback="Disk usage could not be loaded."
        onRetry={() => void queryClient.invalidateQueries({ queryKey: queryKeys.usage(profile.name) })}
      />
    )
  } else if (query.data) {
    const usage = query.data
    body = (
      <div className="overflow-x-auto rounded-lg border border-border" tabIndex={0} role="region" aria-label="Disk usage table">
        <table className="w-full text-sm">
          <caption className="sr-only">Docker disk usage in {profile.name}</caption>
          <thead>
            <tr className="border-b border-border text-left text-xs text-muted-foreground">
              <th scope="col" className="px-3 py-2 font-medium">Category</th>
              <th scope="col" className="px-3 py-2 font-medium">Count</th>
              <th scope="col" className="px-3 py-2 font-medium">Total</th>
              <th scope="col" className="px-3 py-2 font-medium">Reclaimable</th>
              <th scope="col" className="hidden px-3 py-2 font-medium md:table-cell">Reclaimable share</th>
            </tr>
          </thead>
          <tbody>
            {ROWS.map(([key, label]) => {
              const c = usage[key]
              const percent = reclaimablePercent(c)
              return (
                <tr key={key} className="border-b border-border last:border-0">
                  <th scope="row" className="px-3 py-2 text-left font-medium">{label}</th>
                  <td className="px-3 py-2 font-mono">{formatCount(c.count)}</td>
                  <td className="px-3 py-2 font-mono whitespace-nowrap">{bytesOrUnknown(c.totalBytes)}</td>
                  <td className="px-3 py-2 font-mono whitespace-nowrap">{bytesOrUnknown(c.reclaimableBytes)}</td>
                  <td className="hidden px-3 py-2 md:table-cell">
                    <div aria-hidden="true" className="h-2 w-32 overflow-hidden rounded-full border border-border bg-muted">
                      {percent !== null && percent > 0 && <div className="h-full bg-chart-1" style={{ width: `${percent}%` }} />}
                    </div>
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
    )
  }

  return (
    <section aria-labelledby="disk-usage-heading" className="flex flex-col gap-2">
      <h3 id="disk-usage-heading" className="text-base font-semibold">
        Disk usage
      </h3>
      <SectionToolbar label="Disk usage actions" actions={actions} disabledReason={reason} />
      <CleanupBanner profile={profile.name} job={job.running} onCancel={job.cancel} />
      {body}
      <CleanupDialog profile={profile.name} open={cleaning} onOpenChange={setCleaning} onConfirm={job.start} />
    </section>
  )
}
