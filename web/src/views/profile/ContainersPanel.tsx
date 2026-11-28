import { Link } from 'react-router-dom'
import { ApiError } from '@/lib/api/client'
import { ContainerActions } from './ContainerActions'
import { useContainerActionRunner } from './useContainerActionRunner'
import { useState } from 'react'
import { RemoveStoppedButton } from './RemoveStoppedButton'
import { useRemoveStopped } from './useRemoveStopped'
import { ContainerInspectDialog } from './ContainerInspectDialog'
import { ContainerLogsDialog } from './ContainerLogsDialog'
import { useContainers } from '@/lib/api/useContainers'
import { containerHealth, formatPorts, portUrl } from '@/lib/containerStatus'
import { formatBytes, formatRelativeTime } from '@/lib/format'
import type { Container, ContainerPort, Profile } from '@/lib/api/types'

const dotClass = {
  running: 'bg-success',
  paused: 'bg-muted-foreground',
  exited: 'bg-muted-foreground',
  crashed: 'bg-destructive',
  other: 'bg-muted-foreground',
}

/** Column label and the classes that hide it on narrow screens (Created first, CPU and Memory last). */
const COLUMNS = [
  ['Name', ''],
  ['Image', ''],
  ['Status', ''],
  ['Ports', 'hidden md:table-cell'],
  ['Created', 'hidden lg:table-cell'],
  ['CPU', 'hidden sm:table-cell'],
  ['Memory', 'hidden sm:table-cell'],
  ['Logs', ''],
  ['Actions', ''],
] as const

/** Running and paused containers still hold memory, so both count as Running. */
function splitGroups(list: Container[]) {
  const live: Container[] = []
  const stopped: Container[] = []
  for (const c of list) {
    const h = containerHealth(c.status, c.state)
    ;(h === 'running' || h === 'paused' ? live : stopped).push(c)
  }
  return [
    { label: 'Running', items: live },
    { label: 'Stopped', items: stopped },
  ].filter((g) => g.items.length > 0)
}

/** One port line; a published TCP host port links to localhost in a new tab, an exposed-only port stays text. */
function PortLabel({ label, ports }: { label: string; ports: ContainerPort[] }) {
  const url = portUrl(label, ports)
  if (url === null) return <div>{label}</div>
  return (
    <div>
      <a href={url} target="_blank" rel="noopener noreferrer" title={`Open ${url}`} className="underline underline-offset-4">
        {label}
      </a>
    </div>
  )
}

const note = 'rounded-lg border border-border px-3 py-3 text-sm text-muted-foreground'

function errorText(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.code === 'docker_unavailable') return 'Docker is not reachable in this VM yet.'
    if (error.status === 0) return 'Could not reach the server.'
  }
  return 'Containers could not be loaded.'
}

/** Containers of a running VM. Nothing is requested while the VM is not running. */
export function ContainersPanel({
  profile,
  busy = false,
  unavailable = false,
}: {
  profile: Profile
  /** A profile job runs or a request is in flight: container actions are disabled. */
  busy?: boolean
  /** Colima is unavailable: container actions are disabled. */
  unavailable?: boolean
}) {
  const runner = useContainerActionRunner(profile.name)
  const [inspecting, setInspecting] = useState<string | null>(null)
  const running = profile.status === 'running'
  const query = useContainers(profile.name, running)
  const list = query.data?.containers
  const removeStopped = useRemoveStopped(profile.name, list ?? [])
  const actionsOff = unavailable
    ? 'Colima is unavailable.'
    : busy
      ? 'A profile job is running.'
      : removeStopped.pending
        ? 'Removing the stopped containers.'
        : undefined

  let body
  if (!running) {
    body = <p className={note}>Start the profile to see its containers.</p>
  } else if (query.isPending) {
    body = <p className={note}>Loading containers…</p>
  } else if (query.isError && !list) {
    body = (
      <p role="alert" className="rounded-lg border border-destructive px-3 py-2 text-sm">
        {errorText(query.error)}
      </p>
    )
  } else if (!list || list.length === 0) {
    body = (
      <p className={note}>
        {profile.runtime === 'docker'
          ? 'No containers.'
          : 'Container data is available for the docker runtime only.'}
      </p>
    )
  } else {
    body = (
      <div className="overflow-x-auto rounded-lg border border-border" tabIndex={0} role="region" aria-label="Containers table">
        <table className="w-full text-sm">
          <caption className="sr-only">Containers in {profile.name}</caption>
          <thead>
            <tr className="border-b border-border text-left text-xs text-muted-foreground">
              {COLUMNS.map(([c, hide]) => (
                <th key={c} scope="col" className={`px-3 py-2 font-medium ${hide}`}>
                  {c}
                </th>
              ))}
            </tr>
          </thead>
          {splitGroups(list).map((g) => (
          <tbody key={g.label}>
            <tr className="border-b border-border bg-muted/40">
              <th
                colSpan={COLUMNS.length}
                scope="colgroup"
                className="px-3 py-1.5 text-left text-xs font-semibold text-muted-foreground"
              >
                <span className="flex flex-wrap items-start gap-3">
                  <span className="py-0.5">
                    {g.label} ({g.items.length})
                  </span>
                  {g.label === 'Stopped' && (
                    <RemoveStoppedButton
                      stopped={g.items}
                      remove={removeStopped}
                      disabledReason={
                        unavailable ? 'Colima is unavailable.' : busy ? 'A profile job is running.' : runner.pending ? 'Another container action is running.' : undefined
                      }
                    />
                  )}
                </span>
              </th>
            </tr>
            {g.items.map((c) => {
              const health = containerHealth(c.status, c.state)
              const ports = formatPorts(c.ports)
              const created = new Date(c.createdAt)
              return (
                <tr key={c.id} className="border-b border-border last:border-0 align-top">
                  <th scope="row" title={c.name} className="px-3 py-2 text-left font-mono font-medium break-words">
                    {c.name}
                  </th>
                  <td title={c.image} className="px-3 py-2 font-mono break-all">{c.image}</td>
                  <td
                    title={`Ports: ${ports.length === 0 ? 'None' : ports.join(', ')}. Created: ${Number.isNaN(created.getTime()) ? 'unknown' : created.toLocaleString()}`}
                    className="px-3 py-2"
                  >
                    <span aria-hidden="true" className={`mr-2 inline-block size-2 rounded-full ${dotClass[health]}`} />
                    {c.status || c.state}
                    {health === 'paused' && <span className="ml-2 font-medium text-muted-foreground">(paused)</span>}
                    {health === 'crashed' && <span className="ml-2 font-medium text-destructive">(crashed)</span>}
                  </td>
                  <td className="hidden px-3 py-2 font-mono break-words md:table-cell">
                    {ports.length === 0 ? (
                      <span className="font-sans">None</span>
                    ) : (
                      ports.map((p) => <PortLabel key={p} label={p} ports={c.ports} />)
                    )}
                  </td>
                  <td className="hidden px-3 py-2 lg:table-cell">
                    <span title={Number.isNaN(created.getTime()) ? undefined : created.toLocaleString()}>
                      {formatRelativeTime(c.createdAt)}
                    </span>
                  </td>
                  <td className="hidden px-3 py-2 font-mono sm:table-cell">{c.cpuPercent.toFixed(1)}%</td>
                  <td className="hidden px-3 py-2 font-mono sm:table-cell">{formatBytes(c.memoryBytes)}</td>
                  <td className="px-3 py-2">
                    <ContainerLogsDialog profile={profile.name} container={c} />
                  </td>
                  <td className="px-3 py-2">
                    <ContainerActions
                      name={c.name}
                      fullId={c.fullId}
                      health={health}
                      runner={runner}
                      disabledReason={actionsOff}
                      onInspect={setInspecting}
                    />
                  </td>
                </tr>
              )
            })}
          </tbody>
          ))}
        </table>
      </div>
    )
  }

  return (
    <section aria-labelledby="containers-heading" className="flex flex-col gap-2">
      <div className="flex items-baseline justify-between">
        <h3 id="containers-heading" className="text-base font-semibold">
          Containers
        </h3>
        <Link
          className="text-sm underline underline-offset-4"
          to={`/profiles/${encodeURIComponent(profile.name)}/capacity`}
        >
          Capacity
        </Link>
      </div>
      {body}
      <ContainerInspectDialog profile={profile.name} container={inspecting} onClose={() => setInspecting(null)} />
    </section>
  )
}
