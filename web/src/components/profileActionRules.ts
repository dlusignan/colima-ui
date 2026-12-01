// Shared by the dashboard buttons and the command palette, so both follow the same
// enable rules and show the same confirmation wording.
import type { ProfileAction, Profile } from '@/lib/api/types'

/** Confirmation wording for Stop and Restart; the command palette reuses it. */
export const CONFIRM: Record<'stop' | 'restart' | 'update', { description: (n: string) => string; label: string }> = {
  stop: {
    label: 'Stop',
    description: (n) => `Stop ${n}? Its containers stop until you start it again.`,
  },
  restart: {
    label: 'Restart',
    description: (n) =>
      `Restart ${n}? Its containers stop and start again, so anything running in them is interrupted.`,
  },
  update: {
    label: 'Update runtime',
    description: (n) =>
      `Update the container runtime of ${n}? The runtime restarts its services, so containers may restart briefly.`,
  },
}

/** Why an action is off, or undefined when it is available. The button and menu layouts both read this. */
export function actionReasons(
  status: Profile['status'],
  locked: boolean,
  unavailable = false,
): Record<ProfileAction, string | undefined> {
  const lock = locked ? (unavailable ? 'Colima is not available.' : 'Another job is running on this profile.') : undefined
  return {
    start: lock ?? (status === 'running' ? 'The profile is already running.' : undefined),
    stop: lock ?? (status === 'stopped' ? 'The profile is already stopped.' : undefined),
    restart: lock,
    update: lock ?? (status !== 'running' ? 'Start the profile first.' : undefined),
  }
}

/** Which actions are off: all while locked, Start when running, Stop when stopped. */
export function actionsDisabled(
  status: Profile['status'],
  locked: boolean,
): Record<ProfileAction, boolean> {
  const reasons = actionReasons(status, locked)
  return {
    start: reasons.start !== undefined,
    stop: reasons.stop !== undefined,
    restart: reasons.restart !== undefined,
    update: reasons.update !== undefined,
  }
}

/** Why Delete is off, or null when its dialog may open. */
export function deleteBlockedReason(busy: boolean, unavailable: boolean) {
  if (busy) return 'Another job is running on this profile.'
  if (unavailable) return 'Colima is not available.'
  return null
}
