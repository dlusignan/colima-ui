import { useRef, useState } from 'react'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { DeleteDialogBody } from '@/components/DeleteProfileDialog'
import { MenuButton, type MenuItem } from '@/components/MenuButton'
import type { Profile, ProfileAction } from '@/lib/api/types'
import { actionReasons, CONFIRM, deleteBlockedReason } from './profileActionRules'

interface ProfileActionsMenuProps {
  profile: Profile
  /** A job is running, or a request is in flight, for this profile. */
  busy: boolean
  unavailable: boolean
  onAction: (action: ProfileAction) => void
  /** Called once the delete dialog is confirmed (typed name, Docker contents checked). */
  onDelete: (deleteData: boolean) => void
}

/**
 * The Actions menu of a dashboard row: Start, Stop, Restart, then Delete after a divider. It reads the
 * same rules as the button layout in ProfileActions, so the two cannot drift. Stop and Restart confirm,
 * Delete opens its own dialog; focus returns to the Actions button when a dialog closes.
 */
export function ProfileActionsMenu({ profile, busy, unavailable, onAction, onDelete }: ProfileActionsMenuProps) {
  const { name, status } = profile
  const reasons = actionReasons(status, busy || unavailable, unavailable && !busy)
  const [confirming, setConfirming] = useState<'stop' | 'restart' | null>(null)
  const [deleting, setDeleting] = useState(false)
  const button = useRef<HTMLButtonElement | null>(null)
  const returnFocus = () => setTimeout(() => button.current?.focus(), 0)
  const deleteReason = deleteBlockedReason(busy, unavailable)
  // A job started meanwhile: close, so the dialog does not come back when it ends.
  if (deleting && deleteReason !== null) setDeleting(false)

  const items: MenuItem[] = [
    { id: 'start', label: 'Start', disabledReason: reasons.start, onSelect: () => onAction('start') },
    { id: 'stop', label: 'Stop', disabledReason: reasons.stop, onSelect: () => setConfirming('stop') },
    { id: 'restart', label: 'Restart', disabledReason: reasons.restart, onSelect: () => setConfirming('restart') },
    {
      id: 'delete',
      label: 'Delete',
      destructive: true,
      separatorBefore: true,
      disabledReason: deleteReason ?? undefined,
      onSelect: () => setDeleting(true),
    },
  ]
  return (
    <>
      <MenuButton label="Actions" ariaLabel={`Actions for ${name}`} items={items} buttonRef={button} />
      {confirming && (
        <ConfirmDialog
          open
          onOpenChange={(next) => {
            if (!next) {
              setConfirming(null)
              returnFocus()
            }
          }}
          title={`${CONFIRM[confirming].label} ${name}?`}
          description={CONFIRM[confirming].description(name)}
          confirmLabel={CONFIRM[confirming].label}
          destructive
          onConfirm={() => onAction(confirming)}
        />
      )}
      {deleting && deleteReason === null && (
        <DeleteDialogBody
          profile={profile}
          onClose={() => {
            setDeleting(false)
            returnFocus()
          }}
          onDelete={onDelete}
        />
      )}
    </>
  )
}
