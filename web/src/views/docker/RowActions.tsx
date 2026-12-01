import { useRef, useState } from 'react'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { MenuButton, type MenuItem } from '@/components/MenuButton'
import type { DockerAction } from './ActionButton'

/** An action is destructive when its confirmation says so, or it is a plain Remove. */
const isDestructive = (a: DockerAction) => Boolean(a.confirm?.destructive) || a.id === 'remove'

/**
 * The Actions menu of one table row, built on the shared MenuButton. The accessible name is
 * "Actions for <object>". A destructive action goes last, after a divider. A disabled action shows its
 * reason as a hover and focus hint. An action with `confirm` opens its confirm dialog first, and focus returns
 * to the Actions button when the dialog closes. While any action is pending the button shows `Working...`.
 * Put it in the last cell of the row.
 */
export function RowActions({ object, actions }: { object: string; actions: DockerAction[] }) {
  const [confirming, setConfirming] = useState<DockerAction | null>(null)
  const button = useRef<HTMLButtonElement | null>(null)
  if (actions.length === 0) return null
  const ordered = [...actions.filter((a) => !isDestructive(a)), ...actions.filter(isDestructive)]
  const firstDestructive = ordered.findIndex(isDestructive)
  const items: MenuItem[] = ordered.map((a, index) => ({
    id: a.id,
    label: a.label,
    disabledReason: a.disabledReason,
    destructive: isDestructive(a),
    separatorBefore: index === firstDestructive && index > 0,
    onSelect: () => (a.confirm ? setConfirming(a) : a.onSelect()),
  }))
  return (
    <>
      <MenuButton
        label="Actions"
        ariaLabel={`Actions for ${object}`}
        items={items}
        busy={actions.some((a) => a.pending)}
        buttonRef={button}
      />
      {confirming?.confirm && (
        <ConfirmDialog
          {...confirming.confirm}
          open
          onOpenChange={(next) => {
            if (!next) {
              setConfirming(null)
              setTimeout(() => button.current?.focus(), 0)
            }
          }}
          onConfirm={confirming.onSelect}
        />
      )}
    </>
  )
}
