import { Link } from 'react-router-dom'
import { ApiError } from '@/lib/api/client'
import { ContainerActions } from './ContainerActions'
import { useContainerActionRunner } from './useContainerActionRunner'
import { Fragment, useState, type ReactNode } from 'react'
import { ComposeBanner } from './ComposeBanner'
import { ComposeProjectButtons } from './ComposeProjectButtons'
import { useComposeJobs } from './useComposeJobs'
import { RemoveStoppedButton } from './RemoveStoppedButton'
import { useRemoveStopped } from './useRemoveStopped'
import { ContainerInspectDialog } from './ContainerInspectDialog'
import { UsageCell } from './UsageCell'
import { ContainerLogsDialog } from './ContainerLogsDialog'
import { useContainers } from '@/lib/api/useContainers'
import { containerBadges, containerHealth, groupPorts, portUrl } from '@/lib/containerStatus'
import { formatRelativeTime } from '@/lib/format'
import type { Container, ContainerPort, Profile } from '@/lib/api/types'

const dotClass = {
  running: 'bg-success',
  paused: 'bg-muted-foreground',
  exited: 'bg-muted-foreground',
  crashed: 'bg-destructive',
  other: 'bg-muted-foreground',
}

/**
 * The one column layout both tables draw: label, the classes that hide the header and cells on narrow screens
 * (Created first, CPU and Memory last) and the column width. The widths feed a shared colgroup under
 * table-layout fixed, so the columns of the Running and Stopped tables line up.
 */
const COLUMNS = [
  { label: 'Name', hide: '', col: 'w-[17%]' },
  { label: 'Image', hide: '', col: 'w-[17%]' },
  { label: 'Status', hide: '', col: 'w-[15%]' },
  { label: 'Ports', hide: 'hidden md:table-cell', col: 'hidden md:table-column w-[12%]' },
  { label: 'Created', hide: 'hidden lg:table-cell', col: 'hidden lg:table-column w-[8%]' },
  { label: 'CPU', hide: 'hidden sm:table-cell', col: 'hidden sm:table-column w-[6%]' },
  { label: 'Memory', hide: 'hidden sm:table-cell', col: 'hidden sm:table-column w-[8%]' },
  { label: 'Logs', hide: '', col: 'w-[7%]' },
  { label: 'Actions', hide: '', col: 'w-[15%]' },
] as const

/** Running and paused containers still hold memory, so both count as Running. */
function splitGroups(list: Container[]) {
  const live: Container[] = []
  const stopped: Container[] = []
  for (const c of list) {
    const h = containerHealth(c.status, c.state)
    ;(h === 'running' || h === 'paused' ? live : stopped).push(c)
  }
  return { live, stopped }
}

interface ProjectGroup {
  project: string
  items: Container[]
}

/**
 * Splits a table's rows into Compose projects (alphabetical; containers by service, then name) and the rest,
 * which keep their order and get no sub-header.
 */
function groupByProject(items: Container[]): { projects: ProjectGroup[]; loose: Container[] } {
  const byProject = new Map<string, Container[]>()
  const loose: Container[] = []
  for (const c of items) {
    if (c.composeProject === '') loose.push(c)
    else byProject.set(c.composeProject, [...(byProject.get(c.composeProject) ?? []), c])
  }
  const cmp = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0)
  const projects = [...byProject.entries()]
    .sort(([a], [b]) => cmp(a, b))
    .map(([project, list]) => ({
      project,
      items: [...list].sort((a, b) => cmp(a.composeService, b.composeService) || cmp(a.name, b.name)),
    }))
  return { projects, loose }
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

/** Above this many labels the cell shows only the first PORTS_SHOWN and a toggle for the rest. */
const PORTS_LIMIT = 6
const PORTS_SHOWN = 5

function PortList({ labels, ports }: { labels: string[]; ports: ContainerPort[] }) {
  const [open, setOpen] = useState(false)
  const folded = labels.length > PORTS_LIMIT
  const rest = labels.length - PORTS_SHOWN
  const visible = folded && !open ? labels.slice(0, PORTS_SHOWN) : labels
  return (
    <>
      {visible.map((p) => (
        <PortLabel key={p} label={p} ports={ports} />
      ))}
      {folded && (
        <button
          type="button"
          aria-expanded={open}
          aria-label={open ? 'Show fewer ports' : `Show ${rest} more ports`}
          onClick={() => setOpen(!open)}
          className="font-sans underline underline-offset-4"
        >
          {open ? 'Show fewer' : `+${rest} more`}
        </button>
      )}
    </>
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

/** One titled table of the Containers section. Both groups share COLUMNS, so their columns line up. */
function ContainerGroup({
  label,
  items,
  profileName,
  renderRow,
  renderProjectHeader,
  headingAction,
}: {
  label: 'Running' | 'Stopped'
  items: Container[]
  profileName: string
  renderRow: (c: Container) => ReactNode
  /** The sub-header content of one Compose project of this table (the row spans every column). */
  renderProjectHeader: (project: string, items: Container[]) => ReactNode
  headingAction?: ReactNode
}) {
  const id = `containers-${label.toLowerCase()}-heading`
  const { projects, loose } = groupByProject(items)
  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap items-start gap-3">
        <h4 id={id} className="py-0.5 text-sm font-semibold text-muted-foreground">
          {label} ({items.length})
        </h4>
        {headingAction}
      </div>
      <div className="overflow-x-auto rounded-lg border border-border" tabIndex={0} role="region" aria-label={`${label} containers table`}>
        <table className="w-full min-w-[40rem] table-fixed text-sm">
          <caption className="sr-only">
            {label} containers in {profileName}
          </caption>
          <colgroup>
            {COLUMNS.map((c) => (
              <col key={c.label} className={c.col} />
            ))}
          </colgroup>
          <thead>
            <tr className="border-b border-border text-left text-xs text-muted-foreground">
              {COLUMNS.map((c) => (
                <th key={c.label} scope="col" className={`px-3 py-2 font-medium ${c.hide}`}>
                  {c.label}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {items.length === 0 ? (
              <tr>
                <td colSpan={COLUMNS.length} className="px-3 py-3 text-muted-foreground">
                  No {label.toLowerCase()} containers.
                </td>
              </tr>
            ) : (
              <>
                {projects.map((g) => (
                  <Fragment key={g.project}>
                    <tr className="border-y border-border bg-muted">
                      <td colSpan={COLUMNS.length} className="px-3 py-2">
                        <div className="flex flex-wrap items-start justify-between gap-x-3 gap-y-1">
                          <span className="font-medium">
                            Project{' '}
                            <Link
                              className="font-mono underline underline-offset-4"
                              to={`/profiles/${encodeURIComponent(profileName)}/compose/${encodeURIComponent(g.project)}`}
                            >
                              {g.project}
                            </Link>{' '}
                            <span className="text-muted-foreground">
                              ({g.items.length} {g.items.length === 1 ? 'container' : 'containers'})
                            </span>
                          </span>
                          <div className="ml-auto flex flex-wrap justify-end gap-2">{renderProjectHeader(g.project, g.items)}</div>
                        </div>
                      </td>
                    </tr>
                    {g.items.map(renderRow)}
                  </Fragment>
                ))}
                {loose.map(renderRow)}
              </>
            )}
          </tbody>
        </table>
      </div>
    </div>
  )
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
  const compose = useComposeJobs(profile.name)
  const actionsOff = unavailable
    ? 'Colima is unavailable.'
    : busy
      ? 'A profile job is running.'
      : removeStopped.pending
        ? 'Removing the stopped containers.'
        : undefined

  const projectHeader = (mode: 'running' | 'stopped', reason: string | undefined) => (project: string, here: Container[]) => (
    <ComposeProjectButtons
      project={project}
      mode={mode}
      here={here}
      all={(list ?? []).filter((c) => c.composeProject === project)}
      run={compose.run}
      disabledReason={compose.busyProjects.has(project) ? 'A job is running on this project.' : reason}
    />
  )

  const renderRow = (c: Container) => {
    const health = containerHealth(c.status, c.state)
    const badges = containerBadges(c)
    const ports = groupPorts(c.ports)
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
          {badges.length > 0 && (
            <span className="mt-1 flex flex-wrap gap-1">
              {badges.map((b) => (
                <span
                  key={b.key}
                  role="img"
                  aria-label={b.label}
                  className={`rounded border px-1.5 py-0.5 text-xs font-medium break-words ${b.warn ? 'border-destructive text-destructive' : 'border-border text-muted-foreground'}`}
                >
                  {b.text}
                </span>
              ))}
            </span>
          )}
        </td>
        <td className="hidden px-3 py-2 font-mono break-words md:table-cell">
          {ports.length === 0 ? (
            <span className="font-sans">None</span>
          ) : (
            <PortList labels={ports} ports={c.ports} />
          )}
        </td>
        <td className="hidden px-3 py-2 lg:table-cell">
          <span title={Number.isNaN(created.getTime()) ? undefined : created.toLocaleString()}>
            {formatRelativeTime(c.createdAt)}
          </span>
        </td>
        <UsageCell profile={profile.name} id={c.id} kind="cpu" listValue={c.cpuPercent} live={health === 'running' || health === 'paused'} />
        <UsageCell profile={profile.name} id={c.id} kind="memory" listValue={c.memoryBytes} live={health === 'running' || health === 'paused'} />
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
  }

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
    const { live, stopped } = splitGroups(list)
    const stoppedReason = unavailable
      ? 'Colima is unavailable.'
      : busy
        ? 'A profile job is running.'
        : runner.pending
          ? 'Another container action is running.'
          : undefined
    body = (
      <div className="flex flex-col gap-4">
        <ComposeBanner profile={profile.name} jobs={compose.running} onCancel={compose.cancel} />
        <ContainerGroup
          label="Running"
          items={live}
          renderRow={renderRow}
          renderProjectHeader={projectHeader('running', stoppedReason)}
          profileName={profile.name}
        />
        <ContainerGroup
          label="Stopped"
          items={stopped}
          renderRow={renderRow}
          renderProjectHeader={projectHeader('stopped', stoppedReason)}
          profileName={profile.name}
          headingAction={
            stopped.length > 0 && <RemoveStoppedButton stopped={stopped} remove={removeStopped} disabledReason={stoppedReason} />
          }
        />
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
