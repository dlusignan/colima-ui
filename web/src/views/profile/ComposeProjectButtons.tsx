import type { Container, ComposeVerb } from '@/lib/api/types'
import { ActionButton, type DockerAction } from '@/views/docker/ActionButton'

/** Only the name is read, so the project page can pass its own container rows. */
type Named = Pick<Container, 'name'> & Partial<Pick<Container, 'state'>>

const isUp = (c: Named) => c.state === 'running' || c.state === 'paused'

const names = (list: Named[]) => list.map((c) => c.name)

/**
 * The project buttons of a sub-header. They act on the WHOLE project, which the
 * server resolves by the project label, so the dialogs say so and list the
 * container names this table knows.
 */
export function ComposeProjectButtons({
  project,
  mode,
  here,
  all,
  run,
  disabledReason,
}: {
  project: string
  mode: 'running' | 'stopped'
  /** The project's containers in this table. */
  here: Named[]
  /** The project's containers in both tables. */
  all: Named[]
  run: (project: string, verb: ComposeVerb) => void
  disabledReason?: string
}) {
  const wholeProject = `The server finds the containers of project ${project} itself, so this covers the whole project, including any container not shown in this table.`
  const make = (
    verb: ComposeVerb,
    label: string,
    description: string,
    items: Named[],
    emptyReason: string | undefined,
    destructive = false,
  ): DockerAction => ({
    id: `${verb}-project`,
    label,
    onSelect: () => run(project, verb),
    // A reason from the page (VM state, a running job) wins over the empty one.
    disabledReason: disabledReason ?? emptyReason,
    confirm: {
      title: `${label}: ${project}?`,
      description: `${description} ${wholeProject} The containers on screen are listed below (${items.length}).`,
      confirmLabel: label,
      cancelLabel: 'Cancel',
      destructive,
      items: names(items),
    },
  })
  // Known states only: a container without a state never counts as running or stopped.
  const up = all.filter(isUp).length
  const nobodyRuns = all.length > 0 && all.every((c) => c.state !== undefined) && up === 0 ? 'No container of this project runs' : undefined
  const everyoneRuns = all.length > 0 && up === all.length ? 'Every container of this project already runs' : undefined
  const someRun = up > 0 ? 'Some containers of this project still run' : undefined
  const actions =
    mode === 'running'
      ? [
          make('stop', 'Stop project', `Stops every container of project ${project}, the ones that depend on others first. The job runs in the background.`, here, nobodyRuns),
          make('restart', 'Restart project', `Stops every container of project ${project}, then starts all of them again, including members that were stopped before. The job runs in the background.`, all, nobodyRuns),
        ]
      : [
          make('start', 'Start project', `Starts every container of project ${project}, dependencies first. Containers already running are skipped. The job runs in the background.`, here, everyoneRuns),
          make('remove', 'Remove project', `Removes the containers of project ${project} and their writable layers; this cannot be undone. Volumes stay behind, nothing is forced, and the server refuses while any of its containers is not stopped.`, here, someRun, true),
        ]
  return (
    <div className="flex flex-wrap items-start gap-2">
      {actions.map((a) => (
        <ActionButton key={a.id} size="xs" action={a} accessibleName={`${a.label} ${project}`} />
      ))}
    </div>
  )
}
