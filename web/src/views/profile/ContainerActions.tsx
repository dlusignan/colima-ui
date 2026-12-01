import type { ContainerHealth } from '@/lib/containerStatus'
import { useRef, useState } from 'react'
import { ConfirmDialog, type ConfirmDialogCopy } from '@/components/ConfirmDialog'
import { MenuButton, type MenuItem } from '@/components/MenuButton'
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
 * The Actions menu of one table row: Inspect, then the actions the state allows (Pause or Unpause,
 * Start or Stop, Restart), then Remove after a divider. Renders nothing for a row without a full id (the
 * routes accept only the 64 character id). Every action but Inspect asks for confirmation first; focus
 * returns to the Actions button when the dialog closes.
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
  const [confirming, setConfirming] = useState<{ copy: ConfirmDialogCopy; run: () => void } | null>(null)
  const [dialogOpen, setDialogOpen] = useState(false)
  const button = useRef<HTMLButtonElement | null>(null)
  if (fullId === '') return null
  const mine = runner.pending && runner.activeId === fullId
  const reason = disabledReason ?? (runner.pending && !mine ? 'Another container action is running.' : undefined)
  const items: MenuItem[] = [{ id: 'inspect', label: 'Inspect', onSelect: () => onInspect(fullId) }]
  for (const action of actionsFor(health)) {
    const { label } = ACTIONS[action]
    const run = () => runner.run({ id: fullId, name, action })
    items.push({
      id: action,
      label,
      destructive: action === 'remove',
      separatorBefore: action === 'remove',
      disabledReason: reason,
      onSelect: () => {
        setConfirming({
          run,
          copy: {
            title: `${label} ${name}?`,
            description: DESCRIBE[action](name),
            confirmLabel: label,
            cancelLabel: 'Cancel',
            destructive: action === 'remove',
          },
        })
        setDialogOpen(true)
      },
    })
  }
  return (
    <>
      <MenuButton label="Actions" ariaLabel={`Actions for ${name}`} items={items} busy={mine} buttonRef={button} />
      {confirming && (
        <ConfirmDialog
          {...confirming.copy}
          open={dialogOpen}
          onOpenChange={(next) => {
            setDialogOpen(next)
            if (!next) {
              setTimeout(() => button.current?.focus(), 0)
            }
          }}
          onConfirm={confirming.run}
        />
      )}
    </>
  )
}
