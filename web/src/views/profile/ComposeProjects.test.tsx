import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/lib/api/client'
import { api } from '@/lib/api/endpoints'
import type { ComposeJobAccepted, Container } from '@/lib/api/types'
import { Toaster } from '@/lib/toast/Toaster'
import { ToastProvider } from '@/lib/toast/ToastProvider'
import { expectNoA11yViolations } from '@/test/axe'
import { jobFixture, profileFixture } from '@/test/fixtures'
import { createTestClient } from '@/test/queryWrapper'
import { ContainersPanel } from './ContainersPanel'

afterEach(() => vi.restoreAllMocks())

let n = 0
const make = (over: Partial<Container>): Container => {
  n += 1
  const hex = n.toString(16).padStart(2, '0')
  return {
    id: hex.repeat(6),
    fullId: hex.repeat(32),
    name: `synthetic-${n}`,
    image: 'synthetic/web:1',
    state: 'running',
    status: 'Up 2 hours',
    cpuPercent: 0,
    memoryBytes: 0,
    createdAt: '2026-01-01T00:00:00Z',
    ports: [],
    composeProject: '',
    composeService: '',
    restartCount: null,
    oomKilled: null,
    exitCode: null,
    ...over,
  }
}
const up = (name: string, project: string, service: string) =>
  make({ name, composeProject: project, composeService: service })
const down = (name: string, project: string, service: string) =>
  make({ name, composeProject: project, composeService: service, state: 'exited', status: 'Exited (0) 3 minutes ago' })

const accepted = (action: ComposeJobAccepted['action']): ComposeJobAccepted => ({
  jobId: 'j_p1',
  action,
  profile: 'dev',
  state: 'running',
})

function setup(containers: Container[]) {
  const get = vi.spyOn(api, 'getContainers').mockResolvedValue({ containers })
  const view = render(
    <QueryClientProvider client={createTestClient()}>
      <MemoryRouter>
        <ToastProvider>
          <ContainersPanel profile={profileFixture({ name: 'dev', status: 'running', runtime: 'docker' })} />
          <Toaster />
        </ToastProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )
  return { get, user: userEvent.setup(), ...view }
}

const mixed = () => [
  up('web-1', 'zeta', 'web'),
  up('api-1', 'zeta', 'api'),
  down('db-1', 'zeta', 'db'),
  up('app-1', 'alpha', 'app'),
  up('plain-1', '', ''),
]

describe('project link', () => {
  it('the project name in each sub-header links to the project page', async () => {
    setup(mixed())
    const running = await screen.findByRole('table', { name: 'Running containers in dev' })
    expect(within(running).getByRole('link', { name: 'zeta' })).toHaveAttribute('href', '/profiles/dev/compose/zeta')
    expect(within(running).getByRole('link', { name: 'alpha' })).toHaveAttribute('href', '/profiles/dev/compose/alpha')
  })
})

describe('grouping', () => {
  it('groups by project alphabetically with counts per table, ungrouped rows last', async () => {
    setup(mixed())
    const running = await screen.findByRole('table', { name: 'Running containers in dev' })
    const rows = within(running).getAllByRole('row').slice(1)
    expect(rows.map((r) => r.textContent?.replace(/\s+/g, ' '))).toEqual([
      expect.stringContaining('Project alpha (1 container)'),
      expect.stringContaining('app-1'),
      expect.stringContaining('Project zeta (2 containers)'),
      expect.stringContaining('api-1'),
      expect.stringContaining('web-1'),
      expect.stringContaining('plain-1'),
    ])
    const stopped = screen.getByRole('table', { name: 'Stopped containers in dev' })
    expect(within(stopped).getByText(/\(1 container\)/)).toBeInTheDocument()
    expect(within(stopped).getByText('zeta')).toBeInTheDocument()
  })

  it('spans the sub-header over every column', async () => {
    setup(mixed())
    const running = await screen.findByRole('table', { name: 'Running containers in dev' })
    const cell = within(running).getByText('alpha').closest('td')
    expect(cell).toHaveAttribute('colspan', '9')
  })

  it('shows no sub-header without projects', async () => {
    setup([make({ name: 'solo' })])
    const running = await screen.findByRole('table', { name: 'Running containers in dev' })
    expect(within(running).queryByText(/Project /)).not.toBeInTheDocument()
  })
})

describe('project actions', () => {
  it('stop project names the project, lists the table containers and starts the job once on a double confirm', async () => {
    const stop = vi.spyOn(api, 'composeProject').mockResolvedValue(accepted('compose-stop'))
    vi.spyOn(api, 'getJob').mockResolvedValue(jobFixture({ id: 'j_p1', profile: 'dev', action: 'compose-stop' }))
    const { user } = setup(mixed())
    await user.click(await screen.findByRole('button', { name: 'Stop project zeta' }))
    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent('zeta')
    expect(within(dialog).getByText('web-1')).toBeInTheDocument()
    expect(within(dialog).getByText('api-1')).toBeInTheDocument()
    expect(within(dialog).queryByText('db-1')).not.toBeInTheDocument()
    const cancel = within(dialog).getByRole('button', { name: 'Cancel' })
    await waitFor(() => expect(cancel).toHaveFocus())
    const confirm = within(dialog).getByRole('button', { name: 'Stop project' })
    await user.dblClick(confirm)
    await waitFor(() => expect(stop).toHaveBeenCalledTimes(1))
    expect(stop).toHaveBeenCalledWith('dev', 'zeta', 'stop')
  })

  it('offers Start and Remove in the Stopped table; Remove is destructive and sends the project verb', async () => {
    const remove = vi.spyOn(api, 'composeProject').mockResolvedValue(accepted('compose-remove'))
    vi.spyOn(api, 'getJob').mockResolvedValue(jobFixture({ id: 'j_p1', profile: 'dev', action: 'compose-remove' }))
    const { user } = setup([down('db-1', 'zeta', 'db'), down('cache-1', 'zeta', 'cache')])
    expect(await screen.findByRole('button', { name: 'Start project zeta' })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Remove project zeta' }))
    const dialog = await screen.findByRole('alertdialog')
    expect(within(dialog).getByText('db-1')).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Remove project' }))
    await waitFor(() => expect(remove).toHaveBeenCalledWith('dev', 'zeta', 'remove'))
  })

  it('disables Remove project while a member still runs, with a reason, and does nothing on click', async () => {
    const run = vi.spyOn(api, 'composeProject').mockResolvedValue(accepted('compose-remove'))
    const { user } = setup(mixed())
    const remove = await screen.findByRole('button', { name: 'Remove project zeta' })
    expect(remove).toHaveAttribute('aria-disabled', 'true')
    expect(screen.getByText('Some containers of this project still run')).toBeInTheDocument()
    expect(remove).toHaveAccessibleDescription('Some containers of this project still run')
    await user.click(remove)
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(run).not.toHaveBeenCalled()
    expect(screen.getByRole('button', { name: 'Start project zeta' })).not.toHaveAttribute('aria-disabled', 'true')
  })

  it('keeps Stop and Restart project enabled while something runs', async () => {
    setup(mixed())
    expect(await screen.findByRole('button', { name: 'Stop project zeta' })).not.toHaveAttribute('aria-disabled', 'true')
    expect(screen.getByRole('button', { name: 'Restart project zeta' })).not.toHaveAttribute('aria-disabled', 'true')
  })

  it('shows progress with Cancel and disables that project buttons while the job runs', async () => {
    vi.spyOn(api, 'composeProject').mockResolvedValue(accepted('compose-stop'))
    vi.spyOn(api, 'getJob').mockResolvedValue(
      jobFixture({ id: 'j_p1', profile: 'dev', action: 'compose-stop', output: [{ seq: 1, line: 'Stopping web (1 of 2)' }] }),
    )
    const cancel = vi.spyOn(api, 'cancelJob').mockResolvedValue(jobFixture({ id: 'j_p1', profile: 'dev', action: 'compose-stop' }))
    const { user, get } = setup(mixed())
    await user.click(await screen.findByRole('button', { name: 'Stop project alpha' }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Stop project' }))
    const banner = await screen.findByRole('list', { name: 'Running project jobs' })
    expect(banner).toHaveTextContent('Stopping project alpha')
    expect(await within(banner).findByText('Stopping web (1 of 2)')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Stop project alpha' })).toHaveAttribute('aria-disabled', 'true')
    expect(screen.getByRole('button', { name: 'Restart project alpha' })).toHaveAttribute('aria-disabled', 'true')
    expect(screen.getByRole('button', { name: 'Stop project zeta' })).not.toHaveAttribute('aria-disabled', 'true')
    await waitFor(() => expect(get.mock.calls.length).toBeGreaterThan(1))
    await user.click(within(banner).getByRole('button', { name: 'Cancel the job on project alpha' }))
    await waitFor(() => expect(cancel).toHaveBeenCalledWith('j_p1'))
  })

  it('adopts the running job on a 409 conflict', async () => {
    vi.spyOn(api, 'composeProject').mockRejectedValue(
      new ApiError(409, 'conflict', 'server words', { jobId: 'j_other', name: 'alpha' }),
    )
    vi.spyOn(api, 'getJob').mockResolvedValue(jobFixture({ id: 'j_other', profile: 'dev', action: 'compose-restart' }))
    const { user } = setup(mixed())
    await user.click(await screen.findByRole('button', { name: 'Stop project alpha' }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Stop project' }))
    const banner = await screen.findByRole('list', { name: 'Running project jobs' })
    expect(banner).toHaveTextContent('project alpha')
    expect(screen.getByRole('button', { name: 'Stop project alpha' })).toHaveAttribute('aria-disabled', 'true')
  })

  it.each([
    [new ApiError(404, 'not_found', 'SECRET server text'), /no longer exists/],
    [new ApiError(409, 'invalid_state', 'SECRET', { reason: 'project_running' }), /still running/],
    [new ApiError(409, 'invalid_state', 'SECRET'), /VM is not running/],
    [new ApiError(409, 'conflict', 'SECRET', { limit: 2 }), /already runs 2 project jobs/],
  ])('shows fixed text and never the server text for %#', async (error, text) => {
    vi.spyOn(api, 'composeProject').mockRejectedValue(error)
    const { user } = setup(mixed())
    await user.click(await screen.findByRole('button', { name: 'Restart project zeta' }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Restart project' }))
    const toast = await screen.findByRole('alert')
    expect(toast).toHaveTextContent(text)
    expect(toast).not.toHaveTextContent('SECRET')
  })

  it('has no axe violations', async () => {
    const { container } = setup(mixed())
    await screen.findByRole('table', { name: 'Running containers in dev' })
    await expectNoA11yViolations(container)
  })
})
