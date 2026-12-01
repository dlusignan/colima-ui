import type { Container } from '@/lib/api/types'
import { ActionButton } from '@/views/docker/ActionButton'
import type { RemoveStopped } from './useRemoveStopped'

/** The button in the Stopped group header; the caller renders it only for a non-empty group. */
export function RemoveStoppedButton({
  stopped,
  remove,
  disabledReason,
}: {
  stopped: Container[]
  remove: RemoveStopped
  disabledReason?: string
}) {
  return (
    <ActionButton
      size="xs"
      accessibleName="Remove all stopped containers"
      action={{
        id: 'remove-all-stopped',
        label: 'Remove all stopped',
        onSelect: remove.run,
        pending: remove.pending,
        disabledReason: disabledReason ?? (stopped.length === 0 ? 'No stopped containers' : undefined),
        confirm: {
          title: `Remove all stopped containers?`,
          description:
            `Docker removes every stopped container of this VM at the moment you confirm, including any created or stopped since this list loaded. ` +
            `The containers and their writable layers are deleted and cannot be recovered. Volumes stay behind. ` +
            `The ones on screen are listed below (${stopped.length}).`,
          confirmLabel: 'Remove all stopped',
          cancelLabel: 'Cancel',
          destructive: true,
          items: stopped.map((c) => c.name),
        },
      }}
    />
  )
}
