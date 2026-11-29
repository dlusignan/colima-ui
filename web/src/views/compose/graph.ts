import type { ComposeProjectService } from '@/lib/api/types'

/** More services than this fall back to the text list: a diagram of that size is not readable. */
export const MAX_GRAPH_SERVICES = 40

export interface GraphNode {
  name: string
  layer: number
  /** Position inside its layer, 0 based. */
  row: number
}

export interface GraphEdge {
  /** The service that depends on `to`. */
  from: string
  to: string
  condition: string
}

export type GraphLayout =
  | { kind: 'diagram'; nodes: GraphNode[]; edges: GraphEdge[]; layers: number; rows: number }
  | { kind: 'list'; reason: 'cycle' | 'too_many'; edges: GraphEdge[] }

const cmp = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0)

/** Every edge, sorted by dependent then dependency, for the diagram and the text alternative. */
export function graphEdges(services: ComposeProjectService[]): GraphEdge[] {
  const edges: GraphEdge[] = []
  for (const s of services) for (const d of s.dependsOn) edges.push({ from: s.name, to: d.service, condition: d.condition })
  return edges.sort((a, b) => cmp(a.from, b.from) || cmp(a.to, b.to))
}

/**
 * Deterministic layered layout: a service's layer is the longest dependency path below it, so services
 * without dependencies are layer 0. Names sort inside a layer. A cycle or more than 40 services gives
 * `list`, which the page shows as the text alternative only.
 */
export function layoutGraph(services: ComposeProjectService[]): GraphLayout {
  const edges = graphEdges(services)
  if (services.length > MAX_GRAPH_SERVICES) return { kind: 'list', reason: 'too_many', edges }
  const known = new Set(services.map((s) => s.name))
  const deps = new Map<string, string[]>()
  for (const s of services) deps.set(s.name, s.dependsOn.map((d) => d.service).filter((n) => known.has(n)))

  const layer = new Map<string, number>()
  const state = new Map<string, 'visiting' | 'done'>()
  let cyclic = false
  const visit = (n: string): number => {
    if (state.get(n) === 'done') return layer.get(n) ?? 0
    if (state.get(n) === 'visiting') {
      cyclic = true
      return 0
    }
    state.set(n, 'visiting')
    let l = 0
    for (const d of deps.get(n) ?? []) l = Math.max(l, visit(d) + 1)
    state.set(n, 'done')
    layer.set(n, l)
    return l
  }
  for (const s of services) visit(s.name)
  if (cyclic) return { kind: 'list', reason: 'cycle', edges }

  const rowOf = new Map<number, number>()
  const nodes = [...services]
    .map((s) => s.name)
    .sort((a, b) => (layer.get(a) ?? 0) - (layer.get(b) ?? 0) || cmp(a, b))
    .map((name) => {
      const l = layer.get(name) ?? 0
      const row = rowOf.get(l) ?? 0
      rowOf.set(l, row + 1)
      return { name, layer: l, row }
    })
  return {
    kind: 'diagram',
    nodes,
    edges: edges.filter((e) => known.has(e.from) && known.has(e.to)),
    layers: Math.max(0, ...nodes.map((n) => n.layer)) + 1,
    rows: Math.max(0, ...rowOf.values()),
  }
}
