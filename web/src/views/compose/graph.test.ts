import { describe, expect, it } from 'vitest'
import type { ComposeProjectService } from '@/lib/api/types'
import { layoutGraph } from './graph'

const svc = (name: string, ...deps: string[]): ComposeProjectService => ({
  name,
  dependsOn: deps.map((service) => ({ service, condition: 'service_started' as const })),
  containers: [],
  running: 0,
  total: 0,
})

describe('layoutGraph', () => {
  it('puts a service on the longest path below it, sorted by name inside a layer', () => {
    const g = layoutGraph([svc('web', 'api', 'db'), svc('api', 'db'), svc('db'), svc('cache')])
    if (g.kind !== 'diagram') throw new Error('expected a diagram')
    const at = (n: string) => g.nodes.find((x) => x.name === n)
    expect(at('db')).toMatchObject({ layer: 0, row: 1 })
    expect(at('cache')).toMatchObject({ layer: 0, row: 0 })
    expect(at('api')?.layer).toBe(1)
    expect(at('web')?.layer).toBe(2)
    expect(g.layers).toBe(3)
    expect(g.edges.map((e) => `${e.from}>${e.to}`)).toEqual(['api>db', 'web>api', 'web>db'])
  })

  it('is deterministic for any input order', () => {
    const a = layoutGraph([svc('b', 'a'), svc('a'), svc('c', 'b')])
    const b = layoutGraph([svc('c', 'b'), svc('a'), svc('b', 'a')])
    expect(a).toEqual(b)
  })

  it('falls back to the list on a cycle', () => {
    expect(layoutGraph([svc('a', 'b'), svc('b', 'a')])).toMatchObject({ kind: 'list', reason: 'cycle' })
    expect(layoutGraph([svc('a', 'a')])).toMatchObject({ kind: 'list', reason: 'cycle' })
  })

  it('falls back to the list above 40 services but not at 40', () => {
    const many = (n: number) => Array.from({ length: n }, (_, i) => svc(`s${String(i).padStart(2, '0')}`))
    expect(layoutGraph(many(40)).kind).toBe('diagram')
    expect(layoutGraph(many(41))).toMatchObject({ kind: 'list', reason: 'too_many' })
  })
})
