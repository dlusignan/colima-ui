import type { ReactNode } from 'react'
import { Button } from '@/components/ui/button'
import { HintTooltip } from '@/components/HintTooltip'
import { ConfirmDialog, type ConfirmDialogCopy } from '@/components/ConfirmDialog'

/** One action of a toolbar or a table row. */
export interface DockerAction {
  /** Stable key. */
  id: string
  /** Visible label ("Remove"). The row adds the object to the accessible name. */
  label: string
  onSelect: () => void
  /** Disables the action and shows this text as a hint on hover and focus (never as visible text). Never leave a disabled action unexplained. */
  disabledReason?: string
  /** True while the action runs: disables it and keeps it visible. */
  pending?: boolean
  /** Opens a confirm dialog first; `onSelect` runs only after confirming. */
  confirm?: ConfirmDialogCopy
}

/**
 * A button for a DockerAction. A disabled action stays focusable so keyboard
 * and screen reader users reach it, is described by its reason (a hover and focus
 * hint, plus a visually hidden description, only while disabled), and does nothing when activated.
 */
export function ActionButton({
  action,
  accessibleName,
  size = 'sm',
  sharedReason,
}: {
  action: DockerAction
  /** Full accessible name; defaults to the label. */
  accessibleName?: string
  size?: 'xs' | 'sm' | 'default'
  /** A reason for the whole toolbar (VM state, a running job); disables the button and wins over the action's own. */
  sharedReason?: string
}): ReactNode {
  const reason = sharedReason ?? action.disabledReason
  const blocked = Boolean(reason) || Boolean(action.pending)
  const name = accessibleName ?? action.label
  const button = (describedBy: string | undefined) => (
    <Button
      type="button"
      variant={action.confirm?.destructive ? 'destructive' : 'outline'}
      size={size}
      aria-label={name}
      aria-describedby={describedBy}
      disabled={blocked}
      focusableWhenDisabled
      onClick={action.confirm ? undefined : action.onSelect}
    >
      {action.pending ? `${action.label}…` : action.label}
    </Button>
  )
  return (
    <HintTooltip hint={reason}>
      {(describedBy) =>
        action.confirm ? (
          <ConfirmDialog {...action.confirm} trigger={button(describedBy)} onConfirm={action.onSelect} />
        ) : (
          button(describedBy)
        )
      }
    </HintTooltip>
  )
}
