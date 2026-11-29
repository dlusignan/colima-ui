import type { ComposeProjectService } from '@/lib/api/types'
import { layoutGraph, MAX_GRAPH_SERVICES, type GraphEdge } from './graph'

const BOX_W = 150
const BOX_H = 30
const GAP_X = 110
const GAP_Y = 22
const PAD = 8

const SHORT: Record<string, string> = {
  service_started: 'started',
  service_healthy: 'healthy',
  service_completed_successfully: 'completed',
}

const FALLBACK_TEXT = {
  cycle: 'The services depend on each other in a cycle, so there is no diagram. The list below shows every dependency.',
  too_many: `The project has more than ${MAX_GRAPH_SERVICES} services, so there is no diagram. The list below shows every dependency.`,
} as const

function clip(name: string): string {
  return name.length > 20 ? `${name.slice(0, 19)}…` : name
}

/**
 * Layered diagram of `depends_on` (services as boxes, arrows from a service to what it needs, the condition as
 * the label) plus the same facts as an ordered list. The diagram is decoration for sighted users; the list is
 * the text alternative and the only view when the project has a cycle or more than 40 services.
 */
export function DependencyGraph({ services }: { services: ComposeProjectService[] }) {
  const layout = layoutGraph(services)
  const edges: GraphEdge[] = layout.edges
  return (
    <section aria-labelledby="compose-graph-heading" className="flex flex-col gap-2">
      <h3 id="compose-graph-heading" className="text-base font-semibold">
        Dependencies
      </h3>
      {layout.kind === 'list' && <p className="text-sm text-muted-foreground">{FALLBACK_TEXT[layout.reason]}</p>}
      {layout.kind === 'diagram' && edges.length > 0 && <Diagram layout={layout} />}
      {edges.length === 0 ? (
        <p className="text-sm text-muted-foreground">No service declares a dependency.</p>
      ) : (
        <ol aria-label="Dependencies" className="flex list-decimal flex-col gap-0.5 pl-6 text-sm">
          {edges.map((e) => (
            <li key={`${e.from}>${e.to}`} className="break-words">
              <span className="font-mono">{e.from}</span> depends on <span className="font-mono">{e.to}</span> ({e.condition})
            </li>
          ))}
        </ol>
      )}
    </section>
  )
}

function Diagram({ layout }: { layout: Extract<ReturnType<typeof layoutGraph>, { kind: 'diagram' }> }) {
  const width = PAD * 2 + layout.layers * BOX_W + (layout.layers - 1) * GAP_X
  const height = PAD * 2 + layout.rows * BOX_H + (layout.rows - 1) * GAP_Y
  const pos = new Map(layout.nodes.map((n) => [n.name, { x: PAD + n.layer * (BOX_W + GAP_X), y: PAD + n.row * (BOX_H + GAP_Y) }]))
  return (
    <div className="max-w-full overflow-x-auto rounded-lg border border-border p-2" data-testid="dependency-diagram">
      <svg
        aria-hidden="true"
        focusable="false"
        width={width}
        height={height}
        viewBox={`0 0 ${width} ${height}`}
        className="text-foreground"
      >
        <defs>
          <marker id="compose-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M0 0 L10 5 L0 10 z" fill="currentColor" />
          </marker>
        </defs>
        {layout.edges.map((e) => {
          const a = pos.get(e.from)
          const b = pos.get(e.to)
          if (!a || !b) return null
          const x1 = a.x
          const y1 = a.y + BOX_H / 2
          const x2 = b.x + BOX_W
          const y2 = b.y + BOX_H / 2
          return (
            <g key={`${e.from}>${e.to}`}>
              <line x1={x1} y1={y1} x2={x2} y2={y2} stroke="currentColor" strokeWidth="1" markerEnd="url(#compose-arrow)" />
              <text x={(x1 + x2) / 2} y={(y1 + y2) / 2 - 3} textAnchor="middle" fontSize="10" fill="currentColor">
                {SHORT[e.condition] ?? e.condition}
              </text>
            </g>
          )
        })}
        {layout.nodes.map((n) => {
          const p = pos.get(n.name)
          if (!p) return null
          return (
            <g key={n.name}>
              <rect x={p.x} y={p.y} width={BOX_W} height={BOX_H} rx="6" fill="var(--background)" stroke="currentColor" strokeWidth="1" />
              <text x={p.x + BOX_W / 2} y={p.y + BOX_H / 2 + 4} textAnchor="middle" fontSize="12" fontFamily="monospace" fill="currentColor">
                {clip(n.name)}
              </text>
            </g>
          )
        })}
      </svg>
    </div>
  )
}
