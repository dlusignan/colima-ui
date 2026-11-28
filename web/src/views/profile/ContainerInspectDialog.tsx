import { lazy, Suspense } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogTitle } from '@/components/ui/dialog'
import { ApiError } from '@/lib/api/client'
import { api } from '@/lib/api/endpoints'
import { queryKeys } from '@/lib/api/keys'
import { formatBytes } from '@/lib/format'

function errorText(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.status === 0) return 'Could not reach the server.'
    if (error.code === 'docker_unavailable') return 'Docker is not reachable in this VM yet.'
    if (error.code === 'invalid_state') return 'The VM is not running.'
    if (error.status === 404) return 'This container no longer exists. Close this panel and refresh the list.'
  }
  return 'The container could not be loaded.'
}

function when(iso: string | null): string {
  if (iso === null) return 'Unknown'
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString()
}

// Its own chunk: uPlot loads only when a running container's panel is open.
const ContainerUsage = lazy(() => import('./ContainerUsage'))

const DT = 'text-muted-foreground'
const GRID = 'grid grid-cols-[max-content_1fr] gap-x-4 gap-y-1'

/**
 * Read-only details of one container. They are requested once when the panel opens and only again on
 * Refresh or Retry, never on a timer. The server sends no environment, command or labels.
 */
export function ContainerInspectDialog({
  profile,
  container,
  onClose,
}: {
  profile: string
  /** The full 64 character id of the container to show; null keeps the panel closed. */
  container: string | null
  onClose: () => void
}) {
  const open = container !== null
  const query = useQuery({
    queryKey: queryKeys.container(profile, container ?? ''),
    queryFn: ({ signal }) => api.getContainer(profile, container ?? '', signal),
    enabled: open,
    retry: false,
    staleTime: 0,
    gcTime: 0,
    refetchInterval: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })
  const d = query.data

  let body
  if (query.isPending) {
    body = <p className="text-sm text-muted-foreground">Loading container…</p>
  } else if (query.isError || !d) {
    body = (
      <div role="alert" className="flex flex-col items-start gap-2 rounded-lg border border-destructive px-3 py-2 text-sm">
        <p>{errorText(query.error)}</p>
        {!(query.error instanceof ApiError && query.error.status === 404) && (
          <Button type="button" variant="outline" size="sm" onClick={() => void query.refetch()}>
            Retry
          </Button>
        )}
      </div>
    )
  } else {
    body = (
      <div className="flex flex-col gap-3 text-sm">
        <section aria-labelledby="ci-state">
          <h3 id="ci-state" className="mb-1 font-medium">State</h3>
          <dl className={GRID}>
            <dt className={DT}>Status</dt>
            <dd>{d.state.status || 'Unknown'}</dd>
            <dt className={DT}>Exit code</dt>
            <dd className="font-mono">{d.state.exitCode ?? 'unknown'}</dd>
            <dt className={DT}>Restarts</dt>
            <dd className="font-mono">{d.state.restartCount ?? 'unknown'}</dd>
            <dt className={DT}>Out of memory</dt>
            <dd>{d.state.oomKilled == null ? 'unknown' : d.state.oomKilled ? 'Yes' : 'No'}</dd>
            <dt className={DT}>Started</dt>
            <dd>{when(d.state.startedAt)}</dd>
            <dt className={DT}>Finished</dt>
            <dd>{when(d.state.finishedAt)}</dd>
            <dt className={DT}>Health</dt>
            <dd>{d.state.health || 'No health check'}</dd>
          </dl>
        </section>
        <section aria-labelledby="ci-image">
          <h3 id="ci-image" className="mb-1 font-medium">Image</h3>
          <dl className={GRID}>
            <dt className={DT}>Image</dt>
            <dd className="font-mono break-all">{d.image}</dd>
            <dt className={DT}>Platform</dt>
            <dd>{d.platform || 'Unknown'}</dd>
            <dt className={DT}>Created</dt>
            <dd>{when(d.createdAt)}</dd>
            <dt className={DT}>ID</dt>
            <dd className="font-mono break-all">{d.fullId}</dd>
          </dl>
        </section>
        <section aria-labelledby="ci-ports">
          <h3 id="ci-ports" className="mb-1 font-medium">Ports</h3>
          {d.ports.length === 0 ? (
            <p className="text-muted-foreground">No ports.</p>
          ) : (
            <ul className="list-inside list-disc font-mono text-xs">
              {d.ports.map((p, i) => (
                <li key={i}>
                  {p.hostPort !== null ? `${p.hostIp ? `${p.hostIp}:` : ''}${p.hostPort} to ` : 'Exposed only: '}
                  {p.containerPort}/{p.protocol}
                </li>
              ))}
            </ul>
          )}
        </section>
        <section aria-labelledby="ci-mounts">
          <h3 id="ci-mounts" className="mb-1 font-medium">Mounts</h3>
          {d.mounts.length === 0 ? (
            <p className="text-muted-foreground">No mounts.</p>
          ) : (
            <ul className="list-inside list-disc font-mono text-xs">
              {d.mounts.map((m, i) => (
                <li key={i} className="break-all">
                  {m.type}: {m.source} to {m.destination} ({m.readWrite ? 'read-write' : 'read-only'})
                </li>
              ))}
            </ul>
          )}
        </section>
        <section aria-labelledby="ci-networks">
          <h3 id="ci-networks" className="mb-1 font-medium">Networks</h3>
          {d.networks.length === 0 ? (
            <p className="text-muted-foreground">No networks.</p>
          ) : (
            <ul className="list-inside list-disc font-mono text-xs">
              {d.networks.map((n) => (
                <li key={n.name} className="break-all">
                  {n.name}: {n.ipAddress ?? 'no address'}
                </li>
              ))}
            </ul>
          )}
        </section>
        <section aria-labelledby="ci-limits">
          <h3 id="ci-limits" className="mb-1 font-medium">Limits</h3>
          <dl className={GRID}>
            <dt className={DT}>Memory</dt>
            <dd>{d.memoryLimitBytes === null ? 'No limit' : formatBytes(d.memoryLimitBytes)}</dd>
            <dt className={DT}>CPUs</dt>
            <dd>{d.cpuLimit === null ? 'No limit' : d.cpuLimit}</dd>
          </dl>
        </section>
        <section aria-labelledby="ci-usage">
          <h3 id="ci-usage" className="mb-1 font-medium">Usage</h3>
          {d.state.status === 'running' || d.state.status === 'paused' ? (
            <Suspense fallback={<p className="text-muted-foreground">Loading usage…</p>}>
              <ContainerUsage
                profile={profile}
                id={d.id}
                memoryLimitBytes={d.memoryLimitBytes}
                cpuLimit={d.cpuLimit}
              />
            </Suspense>
          ) : (
            <p className="text-muted-foreground">Usage is recorded while the container runs.</p>
          )}
        </section>
        <section aria-labelledby="ci-restart">
          <h3 id="ci-restart" className="mb-1 font-medium">Restart policy</h3>
          <p>
            {d.restartPolicy.name || 'no'}
            {d.restartPolicy.maxRetries > 0 ? `, at most ${d.restartPolicy.maxRetries} retries` : ''}
          </p>
        </section>
      </div>
    )
  }

  return (
    <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
      <DialogContent className="top-[8%] max-h-[85vh] max-w-lg overflow-y-auto">
        <DialogTitle>Container {d?.name ?? (container ?? '').slice(0, 12)}</DialogTitle>
        <DialogDescription>Read-only details. They load when this panel opens and do not update by themselves.</DialogDescription>
        {body}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="outline" size="sm" onClick={() => void query.refetch()} disabled={query.isFetching || query.isPending}>
            Refresh
          </Button>
          <Button type="button" size="sm" onClick={onClose}>
            Close
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  )
}
