import { useOptionalLatestMetric } from '@/lib/events'
import { formatBytes, formatPercent } from '@/lib/format'

/**
 * CPU or Memory of one row. The latest `metric` event of the container (scope = its 12 character id) wins, and
 * the value from the container list fills in until the first event. A stopped row, or no value, shows "-",
 * never 0.
 */
export function UsageCell({
  profile,
  id,
  kind,
  listValue,
  live,
}: {
  profile: string
  id: string
  kind: 'cpu' | 'memory'
  listValue: number | null | undefined
  /** False for a stopped container: its last sample is not its usage. */
  live: boolean
}) {
  const event = useOptionalLatestMetric(profile, id)
  const fromEvent = kind === 'cpu' ? event?.cpuPercent : event?.memoryBytes
  const value = live ? (fromEvent ?? listValue ?? null) : null
  return (
    <td className="hidden px-3 py-2 font-mono sm:table-cell">
      {value === null ? '-' : kind === 'cpu' ? formatPercent(value) : formatBytes(value)}
    </td>
  )
}
