import { Link } from 'react-router-dom'
import { Button } from '@/components/ui/button'
import { logPath } from '@/views/log/logPath'
import { COMPOSE_ING } from './composeText'
import type { RunningProject } from './useComposeJobs'

/** One row per running project job above the container tables. Renders nothing when none runs. */
export function ComposeBanner({
  profile,
  jobs,
  onCancel,
}: {
  profile: string
  jobs: readonly RunningProject[]
  onCancel: (jobId: string) => void
}) {
  if (jobs.length === 0) return null
  return (
    <ul aria-label="Running project jobs" className="flex flex-col gap-2">
      {jobs.map((j) => {
        const verb = (j.action && COMPOSE_ING[j.action]) ?? 'Working on'
        return (
          <li
            key={j.jobId}
            className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border border-border px-3 py-2 text-sm"
          >
            <div className="flex min-w-0 flex-1 flex-col">
              <span className="break-all">
                {j.cancelling ? 'Cancelling the job on project' : `${verb} project`} <span className="font-mono">{j.project}</span>…
              </span>
              {j.lastLine && <span className="truncate font-mono text-xs text-muted-foreground">{j.lastLine}</span>}
            </div>
            <Link
              className="text-sm underline underline-offset-4"
              to={logPath(profile, j.jobId)}
              aria-label={`View log of the job on project ${j.project}`}
            >
              View log
            </Link>
            <Button
              type="button"
              size="sm"
              variant="outline"
              aria-label={`Cancel the job on project ${j.project}`}
              disabled={j.cancelling}
              focusableWhenDisabled
              onClick={() => onCancel(j.jobId)}
            >
              {j.cancelling ? 'Cancelling…' : 'Cancel'}
            </Button>
          </li>
        )
      })}
    </ul>
  )
}
