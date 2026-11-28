import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { queryKeys } from '@/lib/api/keys'
import { useContainers, CONTAINERS_LIVE_REFETCH_MS, CONTAINERS_REFETCH_MS } from '@/lib/api/useContainers'
import { EventStreamTestProvider } from './EventStreamTestProvider'
import { createFakeEventStream, makeStream, sseFrame } from './testing'
import { EventStreamClient } from './EventStreamClient'
import { setTokenForTests } from '@/lib/auth/token'
import { createTestClient } from '@/test/queryWrapper'
import type { DockerEvent } from './types'

let qc: QueryClient
let invalidate: ReturnType<typeof vi.spyOn>
let stream: ReturnType<typeof createFakeEventStream>

const ev = (type: DockerEvent['type'], action = 'create', profile = 'dev'): DockerEvent => ({
  profile,
  type,
  action,
})

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-01-01T00:00:00Z'))
  qc = createTestClient()
  invalidate = vi.spyOn(qc, 'invalidateQueries')
  stream = createFakeEventStream()
  renderHook(() => null, {
    wrapper: ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={qc}>
        <EventStreamTestProvider client={stream}>{children}</EventStreamTestProvider>
      </QueryClientProvider>
    ),
  })
})
afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

const keys = () => invalidate.mock.calls.map((c: unknown[]) => (c[0] as { queryKey?: unknown }).queryKey)

describe('docker.event invalidation', () => {
  it.each([
    ['container', queryKeys.containers('dev')],
    ['image', queryKeys.images('dev')],
    ['volume', queryKeys.volumes('dev')],
    ['network', queryKeys.networks('dev')],
  ] as const)('a %s event invalidates its list and the engine overview', (type, key) => {
    act(() => stream.emit('docker.event', ev(type)))
    expect(keys()).toEqual([key, queryKeys.engine('dev')])
  })

  it('only touches the profile of the event', () => {
    act(() => stream.emit('docker.event', ev('container', 'start', 'other')))
    expect(keys()).toContainEqual(queryKeys.containers('other'))
    expect(keys()).not.toContainEqual(queryKeys.containers('dev'))
  })

  it('refreshes at most once per second per query, with a trailing refresh', () => {
    act(() => stream.emit('docker.event', ev('container')))
    expect(keys()).toHaveLength(2)
    for (let i = 0; i < 20; i++) act(() => stream.emit('docker.event', ev('container')))
    expect(keys()).toHaveLength(2)
    act(() => void vi.advanceTimersByTime(999))
    expect(keys()).toHaveLength(2)
    act(() => void vi.advanceTimersByTime(1))
    expect(keys()).toHaveLength(4)
    act(() => void vi.advanceTimersByTime(5000))
    expect(keys()).toHaveLength(4)
    act(() => stream.emit('docker.event', ev('container')))
    expect(keys()).toHaveLength(6)
  })

  it('does not hold back a different query', () => {
    act(() => stream.emit('docker.event', ev('container')))
    act(() => stream.emit('docker.event', ev('volume')))
    expect(keys()).toContainEqual(queryKeys.volumes('dev'))
  })

  it('refreshes every Docker list of the profile on events_dropped', () => {
    act(() => stream.emit('docker.events_dropped', { profile: 'dev' }))
    expect(keys()).toEqual([
      queryKeys.containers('dev'),
      queryKeys.images('dev'),
      queryKeys.volumes('dev'),
      queryKeys.networks('dev'),
      queryKeys.engine('dev'),
    ])
  })

  it('refreshes every Docker list of every profile on reconnect', () => {
    act(() => stream.reconnect())
    const predicates = invalidate.mock.calls
      .map((c: unknown[]) => (c[0] as { predicate?: (q: { queryKey: readonly unknown[] }) => boolean }).predicate)
      .filter(Boolean)
    expect(predicates).toHaveLength(1)
    const p = predicates[0]!
    expect(p({ queryKey: queryKeys.containers('a') })).toBe(true)
    expect(p({ queryKey: queryKeys.engine('b') })).toBe(true)
    expect(p({ queryKey: queryKeys.volumes('b') })).toBe(true)
    expect(p({ queryKey: queryKeys.config('a') })).toBe(false)
    expect(p({ queryKey: queryKeys.profiles })).toBe(false)
  })
})

describe('containers polling interval', () => {
  function interval(s: ReturnType<typeof createFakeEventStream> | null) {
    const client = createTestClient()
    const { result } = renderHook(() => useContainers('dev', false), {
      wrapper: ({ children }: { children: ReactNode }) => (
        <QueryClientProvider client={client}>
          {s ? <EventStreamTestProvider client={s}>{children}</EventStreamTestProvider> : children}
        </QueryClientProvider>
      ),
    })
    return {
      current: () => {
        const o = client.getQueryCache().find({ queryKey: queryKeys.containers('dev') })!.observers[0]
        return (o.options as { refetchInterval: number }).refetchInterval
      },
      result,
    }
  }

  it('is 30 s while connected, 5 s when not, and without a provider', () => {
    const s = createFakeEventStream()
    const view = interval(s)
    expect(view.current()).toBe(CONTAINERS_LIVE_REFETCH_MS)
    act(() => s.setState('reconnecting'))
    expect(view.current()).toBe(CONTAINERS_REFETCH_MS)
    act(() => s.setState('open'))
    expect(view.current()).toBe(CONTAINERS_LIVE_REFETCH_MS)
    expect(interval(null).current()).toBe(CONTAINERS_REFETCH_MS)
  })
})

describe('with the real client', () => {
  it('routes docker events from the wire to invalidations', async () => {
    vi.useRealTimers()
    setTokenForTests('t')
    const body = makeStream()
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(body.response)
    const client = new EventStreamClient()
    const c = createTestClient()
    const spy = vi.spyOn(c, 'invalidateQueries')
    renderHook(() => null, {
      wrapper: ({ children }: { children: ReactNode }) => (
        <QueryClientProvider client={c}>
          <EventStreamTestProvider client={client}>{children}</EventStreamTestProvider>
        </QueryClientProvider>
      ),
    })
    client.connect()
    body.push(sseFrame('docker.event', ev('image', 'pull')))
    await vi.waitFor(() => expect(spy).toHaveBeenCalled())
    expect(spy.mock.calls[0][0]).toEqual({ queryKey: queryKeys.images('dev') })
    client.close()
    fetchMock.mockRestore()
  })
})
