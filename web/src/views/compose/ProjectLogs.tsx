import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { ApiError } from '@/lib/api/client'
import { useComposeLogs } from '@/lib/api/useComposeLogs'
import type { ComposeLogLine, ComposeLogSkipped } from '@/lib/api/types'

const TAILS = [50, 100, 200, 500] as const
const DEFAULT_TAIL = 100

const SKIP_TEXT: Record<ComposeLogSkipped['reason'], string> = {
  logs_unavailable: 'its log driver does not allow reading logs',
  unavailable: 'it could not be read in time',
}

function errorText(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.status === 0) return 'Could not reach the server.'
    if (error.status === 404) return 'The project or service no longer exists.'
    if (error.code === 'docker_unavailable') return 'Docker is not reachable in this VM yet.'
    if (error.code === 'invalid_state') return 'The VM is not running, or the project has too many containers.'
  }
  return 'The logs could not be loaded.'
}

/** Plain text only: the server's raw output goes into one text node, so markup and escape codes stay literal. */
function logText(lines: ComposeLogLine[]): string {
  return lines.map((l) => `${l.service !== '' ? l.service : l.container} | ${l.text}`).join('\n')
}

const select = 'h-7 rounded-lg border border-input bg-background px-2 text-sm'

/** A merged, one-shot log snapshot. A filter or tail change fetches once and Refresh fetches again; nothing polls. */
export function ProjectLogs({ profile, project, services }: { profile: string; project: string; services: string[] }) {
  const [service, setService] = useState('')
  const [tail, setTail] = useState<number>(DEFAULT_TAIL)
  const [copy, setCopy] = useState<'idle' | 'done' | 'failed'>('idle')
  const query = useComposeLogs(profile, project, service, tail, true)
  const data = query.data
  const text = data ? logText(data.lines) : ''

  const doCopy = async () => {
    try {
      await navigator.clipboard.writeText(text)
      setCopy('done')
    } catch {
      setCopy('failed')
    }
  }

  let body
  if (query.isPending) {
    body = <p className="text-sm text-muted-foreground">Loading logs…</p>
  } else if (query.isError && !data) {
    body = (
      <p role="alert" className="rounded-lg border border-destructive px-3 py-2 text-sm">
        {errorText(query.error)}
      </p>
    )
  } else if (data) {
    body = (
      <>
        {data.truncated && (
          <p role="status" className="text-sm text-warning">
            Some lines are not shown: the project has more than 20 containers, more than 1000 lines or more than 1 MiB of output.
          </p>
        )}
        {data.skipped.length > 0 && (
          <div role="status" className="text-sm text-warning">
            <p>Some containers were skipped:</p>
            <ul className="list-disc pl-6">
              {data.skipped.map((s) => (
                <li key={s.container} className="break-words">
                  <span className="font-mono">{s.container}</span>: {SKIP_TEXT[s.reason] ?? 'it could not be read'}
                </li>
              ))}
            </ul>
          </div>
        )}
        {data.lines.length === 0 ? (
          <p className="text-sm text-muted-foreground">No log lines.</p>
        ) : (
          <pre
            tabIndex={0}
            aria-label="Project log"
            className="max-h-96 overflow-auto rounded-lg border border-border bg-muted/40 p-3 font-mono text-xs break-all whitespace-pre-wrap"
          >
            {text}
          </pre>
        )}
      </>
    )
  }

  return (
    <section aria-labelledby="compose-logs-heading" className="flex flex-col gap-2">
      <h3 id="compose-logs-heading" className="text-base font-semibold">
        Logs
      </h3>
      <div className="flex flex-wrap items-center gap-3 text-sm">
        <label className="flex items-center gap-2">
          Service
          <select className={select} value={service} onChange={(e) => setService(e.target.value)}>
            <option value="">All services</option>
            {services.map((s) => (
              <option key={s} value={s}>
                {s}
              </option>
            ))}
          </select>
        </label>
        <label className="flex items-center gap-2">
          Lines per container
          <select className={select} value={tail} onChange={(e) => setTail(Number(e.target.value))}>
            {TAILS.map((t) => (
              <option key={t} value={t}>
                {t}
              </option>
            ))}
          </select>
        </label>
        <Button type="button" size="sm" variant="outline" disabled={query.isFetching} onClick={() => void query.refetch()}>
          {query.isFetching ? 'Refreshing…' : 'Refresh'}
        </Button>
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={text === ''}
          onClick={() => {
            setCopy('idle')
            void doCopy()
          }}
        >
          Copy
        </Button>
        <span role="status" className="text-xs text-muted-foreground">
          {copy === 'done' ? 'Copied.' : copy === 'failed' ? 'Could not copy.' : ''}
        </span>
      </div>
      {body}
    </section>
  )
}
