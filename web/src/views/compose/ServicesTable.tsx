import { Button } from '@/components/ui/button'
import type { ComposeProjectContainer, ComposeProjectService } from '@/lib/api/types'

function healthSummary(containers: ComposeProjectContainer[]): string {
  if (containers.length === 0) return 'None'
  const counts = new Map<string, number>()
  for (const c of containers) {
    const key = c.health === null ? 'no health check' : c.health
    counts.set(key, (counts.get(key) ?? 0) + 1)
  }
  return [...counts.entries()].sort(([a], [b]) => (a < b ? -1 : 1)).map(([k, n]) => `${n} ${k}`).join(', ')
}

function restartTotal(containers: ComposeProjectContainer[]): string {
  if (containers.length === 0) return 'None'
  const known = containers.filter((c) => c.restartCount !== null)
  if (known.length === 0) return 'Unknown'
  const sum = known.reduce((n, c) => n + (c.restartCount ?? 0), 0)
  return known.length < containers.length ? `${sum} (some unknown)` : String(sum)
}

/** One row per service. A service only named in a `depends_on` has no containers and reads "not created". */
export function ServicesTable({
  services,
  onInspect,
}: {
  services: ComposeProjectService[]
  onInspect: (fullId: string) => void
}) {
  const sorted = [...services].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0))
  return (
    <div className="max-w-full overflow-x-auto rounded-lg border border-border" tabIndex={0} role="region" aria-label="Services table">
      <table className="w-full min-w-[34rem] text-sm">
        <caption className="sr-only">Services of the project</caption>
        <thead>
          <tr className="border-b border-border text-left text-xs text-muted-foreground">
            {['Service', 'Running / total', 'Health', 'Restarts', 'Containers'].map((h) => (
              <th key={h} scope="col" className="px-3 py-2 font-medium">
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {sorted.map((s) => (
            <tr key={s.name} className="border-b border-border align-top last:border-0">
              <th scope="row" className="px-3 py-2 text-left font-mono font-medium break-all">
                {s.name}
              </th>
              {s.containers.length === 0 ? (
                <td colSpan={4} className="px-3 py-2 text-muted-foreground">
                  not created
                </td>
              ) : (
                <>
                  <td className="px-3 py-2">
                    {s.running} / {s.total}
                  </td>
                  <td className="px-3 py-2">{healthSummary(s.containers)}</td>
                  <td className="px-3 py-2">{restartTotal(s.containers)}</td>
                  <td className="px-3 py-2">
                    <ul className="flex flex-col gap-1">
                      {s.containers.map((c) => (
                        <li key={c.fullId}>
                          <Button
                            type="button"
                            variant="link"
                            size="xs"
                            className="h-auto max-w-full px-0 font-mono break-all whitespace-normal"
                            aria-label={`Inspect ${c.name}`}
                            onClick={() => onInspect(c.fullId)}
                          >
                            {c.name}
                          </Button>
                        </li>
                      ))}
                    </ul>
                  </td>
                </>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
