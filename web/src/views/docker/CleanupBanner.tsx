import { Link } from 'react-router-dom'
import { Button } from '@/components/ui/button'
import { logPath } from '@/views/log/logPath'
import type { RunningCleanup } from './useCleanupJob'

/** The running Docker clean-up above the disk usage table: last progress line, log link and Cancel. */
export function CleanupBanner({
  profile,
  job,
  onCancel,
}: {
  profile: string
  job: RunningCleanup | null
  onCancel: () => void
}) {
  if (!job) return null
  return (
    <div
      role="status"
      aria-label="Running clean-up"
      className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border border-border px-3 py-2 text-sm"
    >
      <div className="flex min-w-0 flex-1 flex-col">
        <span>{job.cancelling ? 'Cancelling the clean-up…' : 'Cleaning up unused Docker data…'}</span>
        {job.lastLine && <span className="truncate font-mono text-xs text-muted-foreground">{job.lastLine}</span>}
      </div>
      <Link className="text-sm underline underline-offset-4" to={logPath(profile, job.jobId)} aria-label="View log of the clean-up">
        View log
      </Link>
      <Button
        type="button"
        size="sm"
        variant="outline"
        aria-label="Cancel the clean-up"
        disabled={job.cancelling}
        focusableWhenDisabled
        onClick={onCancel}
      >
        {job.cancelling ? 'Cancelling…' : 'Cancel'}
      </Button>
    </div>
  )
}
