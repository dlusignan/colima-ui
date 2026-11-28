import { useEffect, useMemo, useSyncExternalStore } from 'react'
import { useQuery } from '@tanstack/react-query'
import { api } from '@/lib/api/endpoints'
import { queryKeys } from '@/lib/api/keys'
import { MAX_POINTS, RANGES, rangeParams } from '@/lib/api/useMetricHistory'
import { useOptionalEventListener } from '@/lib/events'
import { formatBytes, formatPercent } from '@/lib/format'
import { ChartCard } from '@/views/capacity/ChartCard'
import { SeriesBuffer } from '@/views/capacity/SeriesBuffer'

/** The dialog charts always show the last hour. */
const HOUR = RANGES[1]

function Meter({ label, value, max }: { label: string; value: number; max: number }) {
  const pct = max > 0 ? Math.min(100, (value / max) * 100) : 0
  return (
    <div
      role="progressbar"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(pct)}
      className="h-1.5 w-full rounded-sm bg-muted"
    >
      <div className="h-full rounded-sm bg-primary" style={{ width: `${pct}%` }} />
    </div>
  )
}

/**
 * Usage of one running container: CPU and memory against its own limits, and the last hour as two charts
 * (history from the metrics route, then live `metric` events). It is a separate chunk loaded with the dialog,
 * and its request is aborted when the dialog closes and this component unmounts.
 */
export default function ContainerUsage({
  profile,
  id,
  memoryLimitBytes,
  cpuLimit,
}: {
  profile: string
  /** The 12 character short id, the scope of the metrics. */
  id: string
  memoryLimitBytes: number | null
  cpuLimit: number | null
}) {
  const buffer = useMemo(
    () => new SeriesBuffer(HOUR.ms, HOUR.ms / MAX_POINTS),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [profile, id],
  )
  const history = useQuery({
    queryKey: queryKeys.metricsRange(profile, id, HOUR.id),
    queryFn: ({ signal }) => api.getMetrics(profile, { ...rangeParams(HOUR, Date.now()), scope: id }, signal),
    retry: false,
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })
  useEffect(() => {
    if (history.data) buffer.setHistory(history.data.points)
  }, [history.data, buffer])
  useOptionalEventListener('metric', (e) => buffer.append(e), { profile, scope: id })
  useSyncExternalStore(buffer.subscribe, () => buffer.version)

  const latest = buffer.latest()
  const cpu = latest?.cpu ?? null
  const mem = latest?.mem ?? null
  const cpuMax = cpuLimit === null ? null : cpuLimit * 100

  let charts
  if (history.isPending) {
    charts = <p className="text-muted-foreground">Loading usage…</p>
  } else if (history.isError && buffer.length === 0) {
    charts = (
      <p role="alert" className="text-destructive">
        Could not load the usage history.
      </p>
    )
  } else if (buffer.length === 0) {
    charts = <p role="status" className="text-muted-foreground">No samples in the last hour yet.</p>
  } else {
    charts = (
      <>
        <ChartCard
          title="CPU"
          help="Where 100% is one full core. The dashed line is this container's CPU limit."
          buffer={buffer}
          seriesKey="cpu"
          colorIndex={0}
          limit={cpuMax}
          formatValue={formatPercent}
        />
        <ChartCard
          title="Memory"
          help="Memory the container uses. The dashed line is its memory limit."
          buffer={buffer}
          seriesKey="mem"
          colorIndex={1}
          limit={memoryLimitBytes}
          formatValue={formatBytes}
        />
      </>
    )
  }

  return (
    <div className="flex flex-col gap-3">
      <dl className="grid grid-cols-[max-content_1fr] items-center gap-x-4 gap-y-2">
        <dt className="text-muted-foreground">CPU</dt>
        <dd className="flex flex-col gap-1">
          <span className="font-mono">
            {cpu === null ? '-' : formatPercent(cpu)}
            {cpuMax === null ? ' (no limit)' : ` / ${formatPercent(cpuMax)}`}
          </span>
          {cpuMax !== null && cpu !== null && <Meter label="CPU against limit" value={cpu} max={cpuMax} />}
        </dd>
        <dt className="text-muted-foreground">Memory</dt>
        <dd className="flex flex-col gap-1">
          <span className="font-mono">
            {mem === null ? '-' : formatBytes(mem)}
            {memoryLimitBytes === null ? ' (no limit)' : ` / ${formatBytes(memoryLimitBytes)}`}
          </span>
          {memoryLimitBytes !== null && mem !== null && (
            <Meter label="Memory against limit" value={mem} max={memoryLimitBytes} />
          )}
        </dd>
      </dl>
      {charts}
    </div>
  )
}
