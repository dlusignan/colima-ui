import { useSyncExternalStore } from 'react'
import { act, render, screen, waitFor } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '@/lib/api/endpoints'
import type { ContainerDetail, Metrics } from '@/lib/api/types'
import { EventStreamTestProvider } from '@/lib/events/EventStreamTestProvider'
import { createFakeEventStream, type FakeEventStream } from '@/lib/events/testing'
import { ToastProvider } from '@/lib/toast/ToastProvider'
import { expectNoA11yViolations } from '@/test/axe'
import { profileFixture } from '@/test/fixtures'
import { createTestClient } from '@/test/queryWrapper'
import type { UPlotChartProps } from '@/views/capacity/UPlotChart'

vi.mock('@/views/capacity/UPlotChart', () => ({
  UPlotChart: (props: UPlotChartProps) => {
    const n = useSyncExternalStore(props.buffer.subscribe, () => props.buffer.version)
    return (
      <div data-testid={`chart-${props.seriesKey}`} data-limit={String(props.limit)}>
        {`v${n}:${JSON.stringify(props.buffer.column(props.seriesKey).values)}`}
      </div>
    )
  },
}))

import { ContainerInspectDialog } from './ContainerInspectDialog'
import { ContainersPanel } from './ContainersPanel'

const FULL = 'a'.repeat(64)
const detail = (over: Partial<ContainerDetail> = {}, status = 'running'): ContainerDetail => ({
  id: 'aaaaaaaaaaaa',
  fullId: FULL,
  name: 'synthetic-web',
  image: 'synthetic:1',
  createdAt: null,
  platform: 'linux/amd64',
  state: { status, exitCode: 0, restartCount: 3, oomKilled: true, startedAt: null, finishedAt: null, health: '' } as ContainerDetail['state'],
  restartPolicy: { name: '', maxRetries: 0 },
  ports: [],
  mounts: [],
  networks: [],
  memoryLimitBytes: null,
  cpuLimit: null,
  ...over,
})
const at = (sec: number) => new Date(Date.UTC(2026, 0, 1, 0, 0, sec)).toISOString()
const metrics = (points: Metrics['points']): Metrics => ({ profile: 'dev', scope: 'aaaaaaaaaaaa', from: '', to: '', points })

let fake: FakeEventStream
beforeEach(() => {
  fake = createFakeEventStream()
})
afterEach(() => vi.restoreAllMocks())

function renderDialog(onClose = () => {}) {
  return render(
    <QueryClientProvider client={createTestClient()}>
      <EventStreamTestProvider client={fake}>
        <ContainerInspectDialog profile="dev" container={FULL} onClose={onClose} />
      </EventStreamTestProvider>
    </QueryClientProvider>,
  )
}

describe('container usage in the inspect dialog', () => {
  it('draws history plus live points, with a gap for null, and shows no limit', async () => {
    vi.spyOn(api, 'getContainer').mockResolvedValue(detail())
    const get = vi.spyOn(api, 'getMetrics').mockResolvedValue(
      metrics([
        { takenAt: at(0), cpuPercent: 10, memoryBytes: 100, diskBytes: null },
        { takenAt: at(5), cpuPercent: null, memoryBytes: null, diskBytes: null },
      ]),
    )
    renderDialog()
    const cpu = await screen.findByTestId('chart-cpu')
    expect(get).toHaveBeenCalledWith('dev', expect.objectContaining({ scope: 'aaaaaaaaaaaa' }), expect.anything())
    expect(cpu.textContent).toContain('[10,null]')
    expect(cpu.dataset.limit).toBe('null')
    expect(screen.getAllByText(/no limit/).length).toBeGreaterThan(0)
    expect(screen.queryByRole('progressbar')).toBeNull()
    act(() => {
      fake.emit('metric', { profile: 'dev', scope: 'aaaaaaaaaaaa', takenAt: at(600), cpuPercent: 30, memoryBytes: 300, diskBytes: null })
    })
    await waitFor(() => expect(screen.getByTestId('chart-cpu').textContent).toContain('[10,null,30]'))
    expect(screen.getByTestId('chart-mem').textContent).toContain('[100,null,300]')
  })

  it('shows used against limit with a bar only when a limit exists, and passes axe', async () => {
    vi.spyOn(api, 'getContainer').mockResolvedValue(detail({ memoryLimitBytes: 1024 ** 3, cpuLimit: 2 }))
    vi.spyOn(api, 'getMetrics').mockResolvedValue(
      metrics([{ takenAt: at(0), cpuPercent: 50, memoryBytes: 512 * 1024 ** 2, diskBytes: null }]),
    )
    renderDialog()
    const mem = await screen.findByRole('progressbar', { name: 'Memory against limit' })
    expect(mem).toHaveAttribute('aria-valuenow', '50')
    expect(screen.getByRole('progressbar', { name: 'CPU against limit' })).toHaveAttribute('aria-valuenow', '25')
    expect(screen.getByText('512 MiB / 1 GiB')).toBeInTheDocument()
    expect(screen.getByTestId('chart-mem').dataset.limit).toBe(String(1024 ** 3))
    expect(screen.getByTestId('chart-cpu').dataset.limit).toBe('200')
    await expectNoA11yViolations(document.body)
  })

  it('shows a note and requests nothing for a stopped container', async () => {
    vi.spyOn(api, 'getContainer').mockResolvedValue(detail({}, 'exited'))
    const get = vi.spyOn(api, 'getMetrics')
    renderDialog()
    expect(await screen.findByText('Usage is recorded while the container runs.')).toBeInTheDocument()
    expect(screen.queryByTestId('chart-cpu')).toBeNull()
    expect(get).not.toHaveBeenCalled()
  })

  it('aborts the history request when the dialog closes', async () => {
    vi.spyOn(api, 'getContainer').mockResolvedValue(detail())
    let signal: AbortSignal | undefined
    vi.spyOn(api, 'getMetrics').mockImplementation((_n, _p, s) => {
      signal = s
      return new Promise(() => {})
    })
    const view = render(
      <QueryClientProvider client={createTestClient()}>
        <EventStreamTestProvider client={fake}>
          <ContainerInspectDialog profile="dev" container={FULL} onClose={() => {}} />
        </EventStreamTestProvider>
      </QueryClientProvider>,
    )
    await waitFor(() => expect(signal).toBeDefined())
    expect(signal?.aborted).toBe(false)
    view.rerender(
      <QueryClientProvider client={createTestClient()}>
        <EventStreamTestProvider client={fake}>
          <ContainerInspectDialog profile="dev" container={null} onClose={() => {}} />
        </EventStreamTestProvider>
      </QueryClientProvider>,
    )
    await waitFor(() => expect(signal?.aborted).toBe(true))
  })
})

describe('CPU and Memory columns', () => {
  const row = (over: Record<string, unknown> = {}) => ({
    id: 'aaaaaaaaaaaa',
    fullId: FULL,
    name: 'synthetic-web',
    image: 'synthetic:1',
    state: 'running',
    status: 'Up 2 hours',
    cpuPercent: 1.5,
    memoryBytes: 2 * 1024 ** 2,
    createdAt: '2026-01-01T00:00:00Z',
    ports: [],
    composeProject: '',
    composeService: '',
    restartCount: null,
    oomKilled: null,
    exitCode: null,
    ...over,
  })

  function renderPanel() {
    return render(
      <QueryClientProvider client={createTestClient()}>
        <EventStreamTestProvider client={fake}>
          <MemoryRouter>
            <ToastProvider>
              <ContainersPanel profile={profileFixture({ name: 'dev', status: 'running', runtime: 'docker' })} />
            </ToastProvider>
          </MemoryRouter>
        </EventStreamTestProvider>
      </QueryClientProvider>,
    )
  }

  it('fills from the list, updates from metric events without a refetch, and shows - for stopped rows', async () => {
    const list = vi.spyOn(api, 'getContainers').mockResolvedValue({
      containers: [row(), row({ id: 'bbbbbbbbbbbb', fullId: 'b'.repeat(64), name: 'synthetic-old', state: 'exited', status: 'Exited (0) 1 day ago', cpuPercent: 0, memoryBytes: 0 })],
    })
    renderPanel()
    expect(await screen.findByText('1.5%')).toBeInTheDocument()
    expect(screen.getByText('2 MiB')).toBeInTheDocument()
    expect(screen.getAllByText('-').length).toBe(2)
    act(() => {
      fake.emit('metric', { profile: 'dev', scope: 'aaaaaaaaaaaa', takenAt: at(1), cpuPercent: 42, memoryBytes: 5 * 1024 ** 2, diskBytes: null })
    })
    expect(await screen.findByText('42.0%')).toBeInTheDocument()
    expect(screen.getByText('5 MiB')).toBeInTheDocument()
    expect(list).toHaveBeenCalledTimes(1)
  })

  it('shows - when a live row has no value', async () => {
    vi.spyOn(api, 'getContainers').mockResolvedValue({
      containers: [row({ cpuPercent: null, memoryBytes: null }) as never],
    })
    renderPanel()
    await screen.findByText('synthetic-web')
    expect(screen.getAllByText('-').length).toBeGreaterThanOrEqual(2)
  })
})

describe('crash figures in the inspect dialog', () => {
  it('shows restart count, OOM flag and exit code, and unknown for null', async () => {
    const spy = vi.spyOn(api, 'getContainer').mockResolvedValue(detail())
    vi.spyOn(api, 'getMetrics').mockResolvedValue(metrics([]))
    const { unmount } = renderDialog()
    expect(await screen.findByText('Restarts')).toBeTruthy()
    expect(screen.getByText('3')).toBeTruthy()
    expect(screen.getByText('Yes')).toBeTruthy()
    unmount()
    spy.mockResolvedValue(
      detail({ state: { status: 'running', exitCode: null, restartCount: null, oomKilled: null, startedAt: null, finishedAt: null, health: '' } as unknown as ContainerDetail['state'] }),
    )
    renderDialog()
    await screen.findByText('Restarts')
    expect(screen.getAllByText('unknown').length).toBe(3)
  })
})
