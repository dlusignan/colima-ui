import type { Container, ComposeVerb } from '@/lib/api/types'
import { ActionButton, type DockerAction } from '@/views/docker/ActionButton'

/** Only the name is read, so the project page can pass its own container rows. */
type Named = Pick<Container, 'name'>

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
    destructive = false,
  ): DockerAction => ({
    id: `${verb}-project`,
    label,
    onSelect: () => run(project, verb),
    disabledReason,
    confirm: {
      title: `${label}: ${project}?`,
      description: `${description} ${wholeProject} The containers on screen are listed below (${items.length}).`,
      confirmLabel: label,
      cancelLabel: 'Cancel',
      destructive,
      items: names(items),
    },
  })
  const actions =
    mode === 'running'
      ? [
          make('stop', 'Stop project', `Stops every container of project ${project}, the ones that depend on others first. The job runs in the background.`, here),
          make('restart', 'Restart project', `Stops every container of project ${project}, then starts all of them again, including members that were stopped before. The job runs in the background.`, all),
        ]
      : [
          make('start', 'Start project', `Starts every container of project ${project}, dependencies first. Containers already running are skipped. The job runs in the background.`, here),
          make('remove', 'Remove project', `Removes the containers of project ${project} and their writable layers; this cannot be undone. Volumes stay behind, nothing is forced, and the server refuses while any of its containers is not stopped.`, here, true),
        ]
  return (
    <div className="flex flex-wrap items-start gap-2">
      {actions.map((a) => (
        <ActionButton key={a.id} size="xs" action={a} accessibleName={`${a.label} ${project}`} />
      ))}
    </div>
  )
}
