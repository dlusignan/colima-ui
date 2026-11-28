import type { ContainerHealth } from '@/lib/containerStatus'
import { RowActions } from '@/views/docker/RowActions'
import type { DockerAction } from '@/views/docker/ActionButton'
import { actionsFor, type ContainerActionName } from './containerActionText'
import type { ContainerActionRunner } from './useContainerActionRunner'

const ACTIONS: Record<ContainerActionName, { label: string }> = {
  start: { label: 'Start' },
  stop: { label: 'Stop' },
  restart: { label: 'Restart' },
  pause: { label: 'Pause' },
  unpause: { label: 'Unpause' },
  remove: { label: 'Remove' },
}

const DESCRIBE: Record<ContainerActionName, (name: string) => string> = {
  start: (n) => `Start the container ${n}.`,
  stop: (n) => `The container ${n} goes down briefly while it stops.`,
  restart: (n) => `The container ${n} goes down briefly while it restarts.`,
  pause: (n) => `Freeze every process in the container ${n}. It keeps its memory until you unpause it.`,
  unpause: (n) => `Resume the processes of the container ${n}.`,
  remove: (n) =>
    `The container ${n} and its writable layer are deleted and cannot be recovered. Anonymous volumes it used stay behind. A running container is never removed.`,
}

/**
 * Inspect, start, stop and restart for one table row. Renders nothing for a row without a full id (the
 * routes accept only the 64 character id) or a state with no action.
 */
export function ContainerActions({
  name,
  fullId,
  health,
  runner,
  disabledReason,
  onInspect,
}: {
  name: string
  fullId: string
  health: ContainerHealth
  runner: ContainerActionRunner
  disabledReason?: string
  onInspect: (id: string) => void
}) {
  if (fullId === '') return null
  const actions: DockerAction[] = actionsFor(health).map((action) => {
    const { label } = ACTIONS[action]
    return {
      id: action,
      label,
      onSelect: () => runner.run({ id: fullId, name, action }),
      pending: runner.pending && runner.activeId === fullId,
      disabledReason: disabledReason ?? (runner.pending && runner.activeId !== fullId ? 'Another container action is running.' : undefined),
      confirm: {
        title: `${label} ${name}?`,
        description: DESCRIBE[action](name),
        confirmLabel: label,
        cancelLabel: 'Cancel',
        destructive: action === 'remove',
      },
    }
  })
  return (
    <RowActions
      object={name}
      actions={[{ id: 'inspect', label: 'Inspect', onSelect: () => onInspect(fullId) }, ...actions]}
    />
  )
}
