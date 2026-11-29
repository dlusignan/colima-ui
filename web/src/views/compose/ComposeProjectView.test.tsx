import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/lib/api/client'
import { api } from '@/lib/api/endpoints'
import type { ComposeLogs, ComposeProject, ComposeProjectService } from '@/lib/api/types'
import { Toaster } from '@/lib/toast/Toaster'
import { ToastProvider } from '@/lib/toast/ToastProvider'
import { expectNoA11yViolations } from '@/test/axe'
import { profileFixture } from '@/test/fixtures'
import { createTestClient } from '@/test/queryWrapper'
import { composeProjectRoute } from './route'

afterEach(() => vi.restoreAllMocks())

const ctr = (name: string, over: Partial<ComposeProject['services'][0]['containers'][0]> = {}) => ({
  id: name.slice(0, 12).padEnd(12, '0'),
  fullId: name.padEnd(64, '0'),
  name,
  state: 'running',
  health: null,
  restartCount: 0,
  ...over,
})
const svc = (name: string, deps: [string, ComposeProjectService['dependsOn'][0]['condition']][] = [], containers = [ctr(`${name}-1`)]): ComposeProjectService => ({
  name,
  dependsOn: deps.map(([service, condition]) => ({ service, condition })),
  containers,
  running: containers.filter((c) => c.state === 'running').length,
  total: containers.length,
})

const project = (services: ComposeProjectService[], ungrouped = 0): ComposeProject => ({ project: 'shop', services, ungrouped })
const logs = (over: Partial<ComposeLogs> = {}): ComposeLogs => ({ lines: [], truncated: false, skipped: [], ...over })

function setup(
  data: ComposeProject | ApiError,
  opts: { profile?: Parameters<typeof profileFixture>[0]; logs?: ComposeLogs | ApiError; path?: string } = {},
) {
  vi.spyOn(api, 'listProfiles').mockResolvedValue({ profiles: [profileFixture({ name: 'dev', ...opts.profile })] } as never)
  const getProject = vi
    .spyOn(api, 'getComposeProject')
    .mockImplementation(() => (data instanceof ApiError ? Promise.reject(data) : Promise.resolve(data)))
  const l = opts.logs ?? logs()
  const getLogs = vi
    .spyOn(api, 'getComposeLogs')
    .mockImplementation(() => (l instanceof ApiError ? Promise.reject(l) : Promise.resolve(l)))
  const getContainer = vi.spyOn(api, 'getContainer').mockRejectedValue(new ApiError(404, 'not_found', 'x', {}))
  const compose = vi.spyOn(api, 'composeProject')
  const view = render(
    <QueryClientProvider client={createTestClient()}>
      <MemoryRouter initialEntries={[opts.path ?? '/profiles/dev/compose/shop']}>
        <ToastProvider>
          <Routes>
            <Route path={composeProjectRoute.path} element={composeProjectRoute.element} />
          </Routes>
          <Toaster />
        </ToastProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )
  return { getProject, getLogs, getContainer, compose, user: userEvent.setup(), ...view }
}

const web = svc('web', [['db', 'service_healthy']], [ctr('shop-web-1', { health: 'healthy', restartCount: 2 }), ctr('shop-web-2', { health: 'unhealthy', restartCount: null })])
const db = svc('db')
const ghost = svc('queue', [], [])

describe('services and graph', () => {
  it('shows a title, a back link and one row per service including a dependency-only one', async () => {
    const { container } = setup(project([web, db, svc('app', [['queue', 'service_started']]), ghost]))
    expect(await screen.findByRole('heading', { name: 'shop' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Back to dev' })).toHaveAttribute('href', '/profiles/dev')
    const table = await screen.findByRole('table')
    const row = (n: string) => within(table).getByRole('rowheader', { name: n }).closest('tr') as HTMLElement
    expect(within(row('web')).getByText('2 / 2')).toBeInTheDocument()
    expect(within(row('web')).getByText('1 healthy, 1 unhealthy')).toBeInTheDocument()
    expect(within(row('web')).getByText('2 (some unknown)')).toBeInTheDocument()
    expect(within(row('queue')).getByText('not created')).toBeInTheDocument()
    expect(within(row('db')).getByText('1 no health check')).toBeInTheDocument()
    await expectNoA11yViolations(container)
  })

  it('lists every edge as text and draws the diagram', async () => {
    const { container } = setup(project([web, db, svc('app', [['web', 'service_started'], ['db', 'service_completed_successfully']])]))
    const list = await screen.findByRole('list', { name: 'Dependencies' })
    const items = within(list).getAllByRole('listitem').map((li) => li.textContent)
    expect(items).toEqual([
      'app depends on db (service_completed_successfully)',
      'app depends on web (service_started)',
      'web depends on db (service_healthy)',
    ])
    expect(screen.getByTestId('dependency-diagram')).toBeInTheDocument()
    await expectNoA11yViolations(container)
  })

  it('falls back to the list on a cycle', async () => {
    const { container } = setup(project([svc('a', [['b', 'service_started']]), svc('b', [['a', 'service_started']])]))
    expect(await screen.findByText(/in a cycle/)).toBeInTheDocument()
    expect(screen.queryByTestId('dependency-diagram')).toBeNull()
    expect(within(screen.getByRole('list', { name: 'Dependencies' })).getAllByRole('listitem').map((li) => li.textContent)).toEqual([
      'a depends on b (service_started)',
      'b depends on a (service_started)',
    ])
    await expectNoA11yViolations(container)
  })

  it('falls back to the list at 41 services', async () => {
    const many = Array.from({ length: 41 }, (_, i) => svc(`s${String(i).padStart(2, '0')}`, i > 0 ? [['s00', 'service_started']] : []))
    const { container } = setup(project(many))
    expect(await screen.findByText(/more than 40 services/)).toBeInTheDocument()
    expect(screen.queryByTestId('dependency-diagram')).toBeNull()
    expect(within(screen.getByRole('list', { name: 'Dependencies' })).getAllByRole('listitem')).toHaveLength(40)
    await expectNoA11yViolations(container)
  })

  it('opens the existing inspect dialog for a container', async () => {
    const { user, getContainer } = setup(project([db]))
    await user.click(await screen.findByRole('button', { name: 'Inspect db-1' }))
    await waitFor(() => expect(getContainer).toHaveBeenCalledWith('dev', 'db-1'.padEnd(64, '0'), expect.anything()))
  })
})

describe('states', () => {
  it('unknown project: not found', async () => {
    setup(new ApiError(404, 'not_found', 'x', {}))
    expect(await screen.findByText('No Compose project named shop in dev.')).toBeInTheDocument()
    expect(screen.getAllByRole('link', { name: 'Back to dev' }).length).toBeGreaterThan(0)
  })
  it('unknown profile: not found, nothing requested', async () => {
    const { getProject } = setup(project([db]), { path: '/profiles/nope/compose/shop' })
    expect(await screen.findByText('No profile named nope.')).toBeInTheDocument()
    expect(getProject).not.toHaveBeenCalled()
  })
  it('stopped VM: message, nothing requested', async () => {
    const { getProject, getLogs } = setup(project([db]), { profile: { status: 'stopped' } })
    expect(await screen.findByText('Start the profile to see this project.')).toBeInTheDocument()
    expect(getProject).not.toHaveBeenCalled()
    expect(getLogs).not.toHaveBeenCalled()
  })
  it('error: fixed text, never the server message', async () => {
    setup(new ApiError(500, 'internal', 'secret detail', {}))
    expect(await screen.findByText('The project could not be loaded.')).toBeInTheDocument()
    expect(screen.queryByText(/secret/)).toBeNull()
  })
  it('empty project', async () => {
    setup(project([], 2))
    expect(await screen.findByText('This project has no services.')).toBeInTheDocument()
  })
  it('loading', () => {
    setup(project([db]))
    expect(screen.getByText('Loading profile…')).toBeInTheDocument()
  })
})

describe('project actions', () => {
  const accepted = { jobId: 'j_p1', action: 'compose-stop', profile: 'dev', state: 'running' } as never

  it('Stop project sends one request on a double confirm and shows the banner', async () => {
    const { user, compose } = setup(project([db]))
    compose.mockResolvedValue(accepted)
    vi.spyOn(api, 'getJob').mockResolvedValue({ id: 'j_p1', profile: 'dev', action: 'compose-stop', state: 'running', startedAt: '2026-01-01T00:00:00Z', finishedAt: null, exitCode: null, output: [], truncated: false, droppedLines: 0 } as never)
    await user.click(await screen.findByRole('button', { name: 'Stop project shop' }))
    const confirm = await screen.findByRole('button', { name: 'Stop project' })
    await user.dblClick(confirm)
    await waitFor(() => expect(compose).toHaveBeenCalledTimes(1))
    expect(compose).toHaveBeenCalledWith('dev', 'shop', 'stop')
    expect(await screen.findByRole('list', { name: 'Running project jobs' })).toBeInTheDocument()
  })

  it('a 409 conflict adopts the running job', async () => {
    const { user, compose } = setup(project([db]))
    compose.mockRejectedValue(new ApiError(409, 'conflict', 'x', { jobId: 'j_other' }))
    const getJob = vi.spyOn(api, 'getJob').mockResolvedValue({ id: 'j_other', profile: 'dev', action: 'compose-stop', state: 'running', startedAt: '2026-01-01T00:00:00Z', finishedAt: null, exitCode: null, output: [], truncated: false, droppedLines: 0 } as never)
    await user.click(await screen.findByRole('button', { name: 'Stop project shop' }))
    await user.click(await screen.findByRole('button', { name: 'Stop project' }))
    await waitFor(() => expect(getJob).toHaveBeenCalledWith('j_other', expect.anything()))
    expect(await screen.findByRole('list', { name: 'Running project jobs' })).toBeInTheDocument()
  })

  it('a stopped project offers Start and Remove', async () => {
    setup(project([svc('db', [], [ctr('shop-db-1', { state: 'exited' })])]))
    expect(await screen.findByRole('button', { name: 'Start project shop' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Remove project shop' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Stop project shop' })).toBeNull()
  })
})

describe('logs', () => {
  it('renders markup and ANSI as plain text', async () => {
    const hostile = '<img src=x onerror=alert(1)><b>bold</b> \u001b[31mred\u001b[0m'
    const { container } = setup(project([db]), {
      logs: logs({ lines: [{ service: 'db', container: 'shop-db-1', text: hostile }, { service: '', container: 'shop-x-1', text: 'plain' }] }),
    })
    const pre = await screen.findByLabelText('Project log')
    expect(pre.tagName).toBe('PRE')
    expect(pre.children).toHaveLength(0)
    expect(pre.textContent).toBe(`db | ${hostile}\nshop-x-1 | plain`)
    expect(container.querySelector('img, b')).toBeNull()
  })

  it('filter and tail change the request; Refresh makes exactly one more', async () => {
    const { user, getLogs } = setup(project([web, db]))
    await screen.findByText('No log lines.')
    expect(getLogs).toHaveBeenCalledTimes(1)
    expect(getLogs).toHaveBeenLastCalledWith('dev', 'shop', { tail: 100 }, expect.anything())
    await user.selectOptions(screen.getByLabelText('Service'), 'web')
    await waitFor(() => expect(getLogs).toHaveBeenLastCalledWith('dev', 'shop', { tail: 100, service: 'web' }, expect.anything()))
    await user.selectOptions(screen.getByLabelText('Lines per container'), '500')
    await waitFor(() => expect(getLogs).toHaveBeenLastCalledWith('dev', 'shop', { tail: 500, service: 'web' }, expect.anything()))
    expect(Array.from(screen.getByLabelText('Lines per container').querySelectorAll('option')).map((o) => o.value)).toEqual(['50', '100', '200', '500'])
    await screen.findByText('No log lines.')
    const before = getLogs.mock.calls.length
    await user.click(screen.getByRole('button', { name: 'Refresh' }))
    await waitFor(() => expect(getLogs).toHaveBeenCalledTimes(before + 1))
  })

  it('does not poll', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const { getLogs } = setup(project([db]))
      await screen.findByText('No log lines.')
      await vi.advanceTimersByTimeAsync(120_000)
      expect(getLogs).toHaveBeenCalledTimes(1)
    } finally {
      vi.useRealTimers()
    }
  })

  it('notes truncation and names skipped containers with their reason', async () => {
    setup(project([db]), {
      logs: logs({ truncated: true, skipped: [{ container: 'shop-a-1', reason: 'logs_unavailable' }, { container: 'shop-b-1', reason: 'unavailable' }] }),
    })
    expect(await screen.findByText(/Some lines are not shown/)).toBeInTheDocument()
    expect(screen.getByText('shop-a-1').parentElement).toHaveTextContent('its log driver does not allow reading logs')
    expect(screen.getByText('shop-b-1').parentElement).toHaveTextContent('it could not be read in time')
  })

  it('Copy writes the shown text', async () => {
    const { user } = setup(project([db]), { logs: logs({ lines: [{ service: 'db', container: 'c', text: 'hello' }] }) })
    const write = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: write }, configurable: true })
    await screen.findByLabelText('Project log')
    await user.click(screen.getByRole('button', { name: 'Copy' }))
    expect(write).toHaveBeenCalledWith('db | hello')
    expect(await screen.findByText('Copied.')).toBeInTheDocument()
  })

  it('error: fixed text', async () => {
    setup(project([db]), { logs: new ApiError(502, 'docker_unavailable', 'raw docker text', {}) })
    expect(await screen.findByText('Docker is not reachable in this VM yet.')).toBeInTheDocument()
    expect(screen.queryByText(/raw docker/)).toBeNull()
  })
})
