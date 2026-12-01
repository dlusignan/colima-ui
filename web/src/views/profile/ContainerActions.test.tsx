import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/lib/api/client'
import { api } from '@/lib/api/endpoints'
import type { Container } from '@/lib/api/types'
import { Toaster } from '@/lib/toast/Toaster'
import { ToastProvider } from '@/lib/toast/ToastProvider'
import { expectNoA11yViolations } from '@/test/axe'
import { createTestClient } from '@/test/queryWrapper'
import { profileFixture } from '@/test/fixtures'
import { ContainersPanel } from './ContainersPanel'

afterEach(() => vi.restoreAllMocks())

const FULL = 'a'.repeat(64)
const make = (over: Partial<Container>): Container => ({
  id: 'aaaaaaaaaaaa',
  fullId: FULL,
  name: 'synthetic-web',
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
})

function setup(containers: Container[], panel: { busy?: boolean; unavailable?: boolean } = {}) {
  const get = vi.spyOn(api, 'getContainers').mockResolvedValue({ containers })
  const act = vi.spyOn(api, 'containerAction')
  const view = render(
    <QueryClientProvider client={createTestClient()}>
      <MemoryRouter>
        <ToastProvider>
          <ContainersPanel profile={profileFixture({ name: 'dev', status: 'running', runtime: 'docker' })} {...panel} />
          <Toaster />
        </ToastProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )
  return { get, act, user: userEvent.setup(), ...view }
}

async function choose(user: ReturnType<typeof userEvent.setup>, label: string, name: string) {
  await user.click(await screen.findByRole('button', { name: `Actions for ${name}` }))
  await user.click(await screen.findByRole('menuitem', { name: new RegExp(`^${label}(?!\\w)`) }))
}

const names = () => screen.queryAllByRole('button').map((b) => b.getAttribute('aria-label'))

describe('container actions', () => {
  it.each([
    ['Exited (0) 3 minutes ago', 'exited', ['Start', 'Remove']],
    ['Exited (137) 3 minutes ago', 'exited', ['Start', 'Remove']],
    ['Up 2 hours', 'running', ['Pause', 'Stop', 'Restart']],
    ['Up 2 hours (Paused)', 'paused', ['Unpause']],
    ['Created', 'created', ['Remove']],
    ['Restarting (1) 5 seconds ago', 'restarting', ['Remove']],
  ])('status %s offers the right menu items', async (status, state, expected) => {
    const { user } = setup([make({ status, state })])
    await user.click(await screen.findByRole('button', { name: 'Actions for synthetic-web' }))
    const found = screen.getAllByRole('menuitem').map((i) => i.textContent)
    expect(found).toEqual(['Inspect', ...expected])
    expect(screen.queryAllByRole('button').filter((b) => /^(Pause|Unpause|Stop|Restart|Start|Remove|Inspect) (?!all)/.test(b.getAttribute('aria-label') ?? ''))).toEqual([])
  })

  it('offers no actions and no inspect for a row without a full id', async () => {
    setup([make({ fullId: '' })])
    await screen.findByRole('table', { name: 'Running containers in dev' })
    expect(names().filter((n) => n && !n.startsWith('Logs') && !n.startsWith('Remove all'))).toEqual([])
    expect(screen.queryByRole('button', { name: /^Actions for/ })).not.toBeInTheDocument()
  })

  it.each([
    ['Pause', 'Up 2 hours', 'running', 'pause', 'Paused synthetic-web', /Freeze/],
    ['Unpause', 'Up 2 hours (Paused)', 'paused', 'unpause', 'Unpaused synthetic-web', /Resume/],
  ])('%s confirms, sends one request and toasts', async (label, status, state, route, toast, text) => {
    const { act, user } = setup([make({ status, state })])
    act.mockResolvedValue({ changed: true })
    await choose(user, label, 'synthetic-web')
    const dialog = await screen.findByRole('alertdialog')
    expect(within(dialog).getByText(text)).toBeInTheDocument()
    await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus())
    await user.dblClick(within(dialog).getByRole('button', { name: label }))
    expect(act).toHaveBeenCalledTimes(1)
    expect(act).toHaveBeenCalledWith('dev', FULL, route)
    expect(await screen.findByText(toast)).toBeInTheDocument()
  })

  it('shows the fixed conflict text for a refused pause', async () => {
    const { act, user } = setup([make({})])
    act.mockRejectedValue(new ApiError(409, 'conflict', 'SECRET server text'))
    await choose(user, 'Pause', 'synthetic-web')
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Pause' }))
    expect((await screen.findAllByText(/refused to change/))[0]).toBeInTheDocument()
    expect(screen.queryByText(/SECRET/)).not.toBeInTheDocument()
  })

  it('confirms with Cancel focused, sends nothing on cancel, and the full id once on confirm', async () => {
    const { act, get, user } = setup([make({})])
    let resolve: (v: { changed: boolean }) => void = () => {}
    act.mockReturnValue(new Promise((r) => (resolve = r)))
    await choose(user, 'Stop', 'synthetic-web')
    const dialog = await screen.findByRole('alertdialog')
    expect(within(dialog).getByText(/goes down briefly/)).toBeInTheDocument()
    await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus())
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    expect(act).not.toHaveBeenCalled()

    await choose(user, 'Stop', 'synthetic-web')
    const confirm = within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Stop' })
    await user.dblClick(confirm)
    expect(act).toHaveBeenCalledTimes(1)
    expect(act).toHaveBeenCalledWith('dev', FULL, 'stop')
    const before = get.mock.calls.length
    resolve({ changed: true })
    expect(await screen.findByText('Stopped synthetic-web')).toBeInTheDocument()
    await waitFor(() => expect(get.mock.calls.length).toBeGreaterThan(before))
  })

  it('says already running when nothing changed', async () => {
    const { act, user } = setup([make({ status: 'Exited (0) 1 minute ago', state: 'exited' })])
    act.mockResolvedValue({ changed: false })
    await choose(user, 'Start', 'synthetic-web')
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Start' }))
    expect(await screen.findByText('synthetic-web is already running')).toBeInTheDocument()
  })

  it('restart uses the restart route', async () => {
    const { act, user } = setup([make({})])
    act.mockResolvedValue({ changed: true })
    await choose(user, 'Restart', 'synthetic-web')
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Restart' }))
    expect(act).toHaveBeenCalledWith('dev', FULL, 'restart')
    expect(await screen.findByText('Restarted synthetic-web')).toBeInTheDocument()
  })

  it.each([
    [new ApiError(404, 'not_found', 'SECRET server text'), /no longer exists/],
    [new ApiError(409, 'conflict', 'SECRET server text'), /refused to change/],
    [new ApiError(409, 'invalid_state', 'SECRET server text'), /VM is not running/],
    [new ApiError(409, 'profile_busy', 'SECRET server text'), /job is running/],
    [new ApiError(502, 'docker_unavailable', 'SECRET server text'), /Docker is not reachable/],
    [new ApiError(500, 'internal', 'SECRET server text'), /Could not stop synthetic-web/],
  ])('shows a fixed error text and refreshes the list (%#)', async (error, text) => {
    const { act, get, user } = setup([make({})])
    act.mockRejectedValue(error)
    await choose(user, 'Stop', 'synthetic-web')
    const before = get.mock.calls.length
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Stop' }))
    const alert = (await screen.findAllByText(text))[0]
    expect(alert).toBeInTheDocument()
    expect(screen.queryByText(/SECRET/)).not.toBeInTheDocument()
    await waitFor(() => expect(get.mock.calls.length).toBeGreaterThan(before))
  })

  it.each([
    [{ busy: true }, 'A profile job is running.'],
    [{ unavailable: true }, 'Colima is unavailable.'],
  ])('disables the buttons with a reason (%j)', async (panel, reason) => {
    const { act, user } = setup([make({})], panel)
    await user.click(await screen.findByRole('button', { name: 'Actions for synthetic-web' }))
    const item = await screen.findByRole('menuitem', { name: /^Stop/ })
    expect(item).toHaveAttribute('aria-disabled', 'true')
    expect(item).toHaveAccessibleDescription(reason)
    await user.click(item)
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(screen.getByRole('menu')).toBeInTheDocument()
    expect(act).not.toHaveBeenCalled()
  })

  it('passes axe with the dialog open', async () => {
    const { user } = setup([make({})])
    await choose(user, 'Stop', 'synthetic-web')
    await screen.findByRole('alertdialog')
    await expectNoA11yViolations(document.body)
  })
})

describe('container groups', () => {
  const running = () => screen.getByRole('table', { name: 'Running containers in dev' })
  const stopped = () => screen.getByRole('table', { name: 'Stopped containers in dev' })
  const heading = (n: string) => screen.getByRole('heading', { level: 4, name: n })

  it('splits running and paused from exited, crashed and other into two tables, with counts', async () => {
    setup([
      make({ id: '1', name: 'a-up', status: 'Up 1 hour', state: 'running' }),
      make({ id: '2', name: 'b-down', status: 'Exited (0) 1 hour ago', state: 'exited' }),
      make({ id: '3', name: 'c-paused', status: 'Up 1 hour (Paused)', state: 'paused' }),
      make({ id: '4', name: 'd-crash', status: 'Exited (1) 1 hour ago', state: 'exited' }),
      make({ id: '5', name: 'e-new', status: 'Created', state: 'created' }),
    ])
    await screen.findByRole('table', { name: 'Running containers in dev' })
    expect(heading('Running (2)')).toBeInTheDocument()
    expect(heading('Stopped (3)')).toBeInTheDocument()
    expect(screen.getAllByRole('table')).toHaveLength(2)
    const run = running()
    const stop = stopped()
    expect(within(run).getByText('a-up')).toBeInTheDocument()
    expect(within(run).getByText('c-paused')).toBeInTheDocument()
    expect(within(run).getByText('(paused)')).toBeInTheDocument()
    expect(within(run).getByRole('button', { name: 'Actions for c-paused' })).toBeInTheDocument()
    for (const n of ['b-down', 'd-crash', 'e-new']) expect(within(stop).getByText(n)).toBeInTheDocument()
    expect(within(stop).queryByText('a-up')).not.toBeInTheDocument()
    expect(within(stop).getByText('(crashed)')).toBeInTheDocument()
    expect(within(stop).getByRole('button', { name: 'Actions for b-down' })).toBeInTheDocument()
  })

  it('draws an empty Stopped table with its count and a muted line', async () => {
    setup([make({ status: 'Up 1 hour', state: 'running' })])
    await screen.findByRole('table', { name: 'Running containers in dev' })
    expect(heading('Stopped (0)')).toBeInTheDocument()
    expect(within(stopped()).getByText('No stopped containers.')).toBeInTheDocument()
    expect(within(running()).queryByText('No running containers.')).not.toBeInTheDocument()
  })

  it('draws an empty Running table with its count and a muted line', async () => {
    setup([make({ status: 'Exited (0) 1 hour ago', state: 'exited' })])
    await screen.findByRole('table', { name: 'Stopped containers in dev' })
    expect(heading('Running (0)')).toBeInTheDocument()
    expect(within(running()).getByText('No running containers.')).toBeInTheDocument()
  })

  it('gives both tables the same fixed column layout', async () => {
    setup([
      make({ id: '1', name: 'a-up', status: 'Up 1 hour', state: 'running' }),
      make({ id: '2', name: 'b-down', status: 'Exited (0) 1 hour ago', state: 'exited' }),
    ])
    await screen.findByRole('table', { name: 'Running containers in dev' })
    const cols = (t: HTMLElement) => Array.from(t.querySelectorAll('col')).map((c) => c.className)
    expect(running().className).toContain('table-fixed')
    expect(stopped().className).toContain('table-fixed')
    expect(cols(running())).toHaveLength(9)
    expect(cols(running())).toEqual(cols(stopped()))
  })

  it('has no accessibility violations with both tables', async () => {
    setup([
      make({ id: '1', name: 'a-up', status: 'Up 1 hour', state: 'running' }),
      make({ id: '2', name: 'b-down', status: 'Exited (0) 1 hour ago', state: 'exited' }),
    ])
    await screen.findByRole('table', { name: 'Running containers in dev' })
    await expectNoA11yViolations(document.body)
  })

  it('moves a row to the other table when the refetch changes its state', async () => {
    const { get, act, user } = setup([make({ status: 'Up 1 hour', state: 'running' })])
    await screen.findByText('Running (1)')
    act.mockResolvedValue({ changed: true })
    get.mockResolvedValue({ containers: [make({ status: 'Exited (0) 1 second ago', state: 'exited' })] })
    await choose(user, 'Stop', 'synthetic-web')
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Stop' }))
    expect(await screen.findByText('Stopped (1)')).toBeInTheDocument()
    expect(screen.getByText('Running (0)')).toBeInTheDocument()
    expect(within(stopped()).getByText('synthetic-web')).toBeInTheDocument()
    expect(within(running()).queryByText('synthetic-web')).not.toBeInTheDocument()
    expect(within(running()).getByText('No running containers.')).toBeInTheDocument()
  })
})

const DETAIL = {
  id: 'aaaaaaaaaaaa',
  fullId: FULL,
  name: 'synthetic-web',
  image: 'synthetic/web:1',
  createdAt: '2026-01-01T00:00:00Z',
  platform: 'linux',
  state: { status: 'running', exitCode: 0, restartCount: 0, oomKilled: false, startedAt: '2026-01-01T00:00:00Z', finishedAt: null, health: null },
  restartPolicy: { name: 'on-failure', maxRetries: 3 },
  ports: [{ containerPort: 80, protocol: 'tcp', hostIp: '0.0.0.0', hostPort: 8080 }],
  mounts: [{ type: 'bind', source: '/synthetic/src', destination: '/data', readWrite: false }],
  networks: [{ name: 'synthetic-net', ipAddress: '10.0.0.2' }],
  memoryLimitBytes: null,
  cpuLimit: null,
}

describe('container inspect', () => {
  it('loads once per opening, shows every group and passes axe', async () => {
    const { user } = setup([make({})])
    const get = vi.spyOn(api, 'getContainer').mockResolvedValue(DETAIL)
    await choose(user, 'Inspect', 'synthetic-web')
    const dialog = await screen.findByRole('dialog')
    for (const h of ['State', 'Image', 'Ports', 'Mounts', 'Networks', 'Limits', 'Restart policy']) {
      expect(await within(dialog).findByRole('heading', { name: h })).toBeInTheDocument()
    }
    expect(within(dialog).getByText(/on-failure, at most 3 retries/)).toBeInTheDocument()
    expect(within(dialog).getAllByText('No limit')).toHaveLength(2)
    expect(get).toHaveBeenCalledTimes(1)
    expect(get.mock.calls[0].slice(0, 2)).toEqual(['dev', FULL])
    await expectNoA11yViolations(document.body)
    await user.click(within(dialog).getByRole('button', { name: 'Close' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    await choose(user, 'Inspect', 'synthetic-web')
    await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
  })

  it('shows a fixed error with Retry that requests again', async () => {
    const { user } = setup([make({})])
    const get = vi.spyOn(api, 'getContainer').mockRejectedValueOnce(new ApiError(500, 'internal', 'SECRET server text'))
    get.mockResolvedValue(DETAIL)
    await choose(user, 'Inspect', 'synthetic-web')
    expect(await screen.findByText('The container could not be loaded.')).toBeInTheDocument()
    expect(screen.queryByText(/SECRET/)).not.toBeInTheDocument()
    await expectNoA11yViolations(document.body)
    await user.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByRole('heading', { name: 'State' })).toBeInTheDocument()
    expect(get).toHaveBeenCalledTimes(2)
  })
})

describe('port links', () => {
  it('links only published tcp ports', async () => {
    setup([
      make({
        ports: [
          { containerPort: 80, protocol: 'tcp', hostIp: '0.0.0.0', hostPort: 8080 },
          { containerPort: 53, protocol: 'udp', hostIp: '0.0.0.0', hostPort: 5353 },
          { containerPort: 443, protocol: 'tcp', hostIp: null, hostPort: null },
        ],
      }),
    ])
    await screen.findByRole('table', { name: 'Running containers in dev' })
    const link = screen.getByRole('link', { name: '8080:80/tcp' })
    expect(link).toHaveAttribute('href', 'http://localhost:8080')
    expect(link).toHaveAttribute('target', '_blank')
    expect(link).toHaveAttribute('rel', 'noopener noreferrer')
    expect(link).toHaveAttribute('title', 'Open http://localhost:8080')
    expect(screen.queryByRole('link', { name: /5353/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /443/ })).not.toBeInTheDocument()
    expect(screen.getByText('443/tcp')).toBeInTheDocument()
    expect(screen.getByText('5353:53/udp')).toBeInTheDocument()
  })
})

const EXITED = { status: 'Exited (0) 1 minute ago', state: 'exited' }

describe('container remove', () => {
  function setupRemove(containers: Container[], panel: { busy?: boolean; unavailable?: boolean } = {}) {
    const ctx = setup(containers, panel)
    const remove = vi.spyOn(api, 'removeContainer')
    return { ...ctx, remove }
  }

  it('is offered on stopped rows only, never on running or paused rows', async () => {
    setupRemove([
      make({ id: '1', fullId: '1'.repeat(64), name: 'up', status: 'Up 1 hour', state: 'running' }),
      make({ id: '2', fullId: '2'.repeat(64), name: 'paused', status: 'Up 1 hour (Paused)', state: 'paused' }),
      make({ id: '3', fullId: '3'.repeat(64), name: 'down', ...EXITED }),
    ])
    await screen.findByRole('table', { name: 'Running containers in dev' })
    const hasRemove = async (name: string) => {
      await userEvent.click(screen.getByRole('button', { name: `Actions for ${name}` }))
      const found = screen.queryByRole('menuitem', { name: /^Remove/ }) !== null
      await userEvent.keyboard('{Escape}')
      return found
    }
    expect(await hasRemove('down')).toBe(true)
    expect(await hasRemove('up')).toBe(false)
    expect(await hasRemove('paused')).toBe(false)
  })

  it('confirms with Cancel focused, names the container, sends one request and refetches', async () => {
    const { remove, get, user } = setupRemove([make(EXITED)])
    remove.mockResolvedValue({ removed: true })
    await choose(user, 'Remove', 'synthetic-web')
    const dialog = await screen.findByRole('alertdialog')
    expect(within(dialog).getByText('Remove synthetic-web?')).toBeInTheDocument()
    expect(within(dialog).getByText(/writable layer are deleted/)).toBeInTheDocument()
    expect(within(dialog).getByText(/Anonymous volumes it used stay behind/)).toBeInTheDocument()
    await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus())
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    expect(remove).not.toHaveBeenCalled()

    await choose(user, 'Remove', 'synthetic-web')
    const before = get.mock.calls.length
    get.mockResolvedValue({ containers: [] })
    await user.dblClick(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove' }))
    expect(remove).toHaveBeenCalledTimes(1)
    expect(remove).toHaveBeenCalledWith('dev', FULL)
    expect(await screen.findByText('Removed synthetic-web')).toBeInTheDocument()
    await waitFor(() => expect(get.mock.calls.length).toBeGreaterThan(before))
    expect(await screen.findByText('No containers.')).toBeInTheDocument()
  })

  it.each([
    [new ApiError(404, 'not_found', 'SECRET server text'), /already gone/],
    [new ApiError(409, 'conflict', 'SECRET server text'), /refused to change/],
    [new ApiError(409, 'invalid_state', 'SECRET server text'), /VM is not running/],
  ])('shows a fixed error text and refetches (%#)', async (error, text) => {
    const { remove, get, user } = setupRemove([make(EXITED)])
    remove.mockRejectedValue(error)
    await choose(user, 'Remove', 'synthetic-web')
    const before = get.mock.calls.length
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove' }))
    expect((await screen.findAllByText(text))[0]).toBeInTheDocument()
    expect(screen.queryByText(/SECRET/)).not.toBeInTheDocument()
    await waitFor(() => expect(get.mock.calls.length).toBeGreaterThan(before))
  })

  it.each([
    [{ busy: true }, 'A profile job is running.'],
    [{ unavailable: true }, 'Colima is unavailable.'],
  ])('disables Remove and Remove all stopped with a reason (%j)', async (panel, reason) => {
    const { remove, user } = setupRemove([make(EXITED)], panel)
    const all = await screen.findByRole('button', { name: 'Remove all stopped containers' })
    expect(all).toHaveAttribute('aria-disabled', 'true')
    await user.click(all)
    await user.click(await screen.findByRole('button', { name: 'Actions for synthetic-web' }))
    const item = await screen.findByRole('menuitem', { name: /^Remove/ })
    expect(item).toHaveAttribute('aria-disabled', 'true')
    await user.click(item)
    expect(all).toHaveAccessibleDescription(reason)
    expect(item).toHaveAccessibleDescription(reason)
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(remove).not.toHaveBeenCalled()
  })

  it('passes axe with the remove dialog open', async () => {
    const { user } = setupRemove([make(EXITED)])
    await choose(user, 'Remove', 'synthetic-web')
    await screen.findByRole('alertdialog')
    await expectNoA11yViolations(document.body)
  })
})

describe('remove all stopped', () => {
  const B = 'b'.repeat(64)
  const two = () => [
    make({ id: '1', fullId: FULL, name: 'a-up', status: 'Up 1 hour', state: 'running' }),
    make({ id: 'bbbbbbbbbbbb', fullId: B, name: 'b-down', ...EXITED }),
  ]
  const result = (over = {}) => ({
    removed: ['bbbbbbbbbbbb'],
    removedCount: 1,
    truncated: false,
    reclaimedBytes: 2048,
    resultComplete: true,
    ...over,
  })

  function setupPrune(containers: Container[]) {
    const ctx = setup(containers)
    const prune = vi.spyOn(api, 'pruneContainers')
    return { ...ctx, prune }
  }

  it('disables the button with a reason for an empty Stopped group, and a click does nothing', async () => {
    const { prune, user } = setupPrune([make({ status: 'Up 1 hour', state: 'running' })])
    await screen.findByRole('table', { name: 'Running containers in dev' })
    const button = screen.getByRole('button', { name: 'Remove all stopped containers' })
    expect(button).toHaveAttribute('aria-disabled', 'true')
    expect(button).toHaveAccessibleDescription('No stopped containers')
    await user.click(button)
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(prune).not.toHaveBeenCalled()
  })

  it('enables the button and opens its confirmation when a stopped container exists', async () => {
    const { user } = setupPrune([make(EXITED)])
    const button = await screen.findByRole('button', { name: 'Remove all stopped containers' })
    expect(button).not.toHaveAttribute('aria-disabled', 'true')
    await user.click(button)
    expect(await screen.findByRole('alertdialog')).toBeInTheDocument()
  })

  it('puts the button in the Stopped heading and lists the known names', async () => {
    const { prune, user } = setupPrune(two())
    prune.mockResolvedValue(result())
    await screen.findByRole('table', { name: 'Running containers in dev' })
    const header = screen.getByRole('heading', { level: 4, name: 'Stopped (1)' }).parentElement as HTMLElement
    expect(within(header).getByRole('button', { name: 'Remove all stopped containers' })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Remove all stopped containers' }))
    const dialog = await screen.findByRole('alertdialog')
    expect(within(dialog).getByText(/every stopped container of this VM at the moment you confirm/)).toBeInTheDocument()
    expect(within(within(dialog).getByRole('list', { name: 'Affected items' })).getAllByRole('listitem').map((l) => l.textContent)).toEqual(['b-down'])
    expect(within(dialog).queryByRole('textbox')).not.toBeInTheDocument()
    await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus())
    await expectNoA11yViolations(document.body)
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    expect(prune).not.toHaveBeenCalled()
  })

  it('sends one request on a double confirm, toasts with names and refetches', async () => {
    const { prune, get, user } = setupPrune(two())
    prune.mockResolvedValue(result())
    await user.click(await screen.findByRole('button', { name: 'Remove all stopped containers' }))
    const before = get.mock.calls.length
    await user.dblClick(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove all stopped' }))
    expect(prune).toHaveBeenCalledTimes(1)
    expect(prune).toHaveBeenCalledWith('dev')
    expect(await screen.findByText('Removed 1 container, freed 2 KiB: b-down')).toBeInTheDocument()
    await waitFor(() => expect(get.mock.calls.length).toBeGreaterThan(before))
  })

  it.each([
    ['falls back to the short id', result({ removed: ['cccccccccccc'] }), /Removed 1 container, freed .*: cccccccccccc$/],
    ['says nothing was removed', result({ removed: [], removedCount: 0, reclaimedBytes: 0 }), /^No stopped containers were removed\.$/],
    ['notes a truncated list', result({ removedCount: 1200, truncated: true }), /Removed 1200 containers.*\(not every container is listed\)/],
    ['omits an unknown size', result({ reclaimedBytes: null }), /^Removed 1 container: b-down$/],
    ['says the result is unknown', result({ resultComplete: false, removed: [], removedCount: null, reclaimedBytes: null }), /exact result is unknown/],
  ])('toast %s', async (_n, res, text) => {
    const { prune, user } = setupPrune(two())
    prune.mockResolvedValue(res)
    await user.click(await screen.findByRole('button', { name: 'Remove all stopped containers' }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove all stopped' }))
    expect(await screen.findByText(text)).toBeInTheDocument()
  })

  it('shows a fixed error text', async () => {
    const { prune, user } = setupPrune(two())
    prune.mockRejectedValue(new ApiError(409, 'conflict', 'SECRET server text'))
    await user.click(await screen.findByRole('button', { name: 'Remove all stopped containers' }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove all stopped' }))
    expect((await screen.findAllByText(/refused to change/))[0]).toBeInTheDocument()
    expect(screen.queryByText(/SECRET/)).not.toBeInTheDocument()
  })
})

describe('actions menu', () => {
  it('passes axe with the menu open', async () => {
    const { user } = setup([make({})])
    await user.click(await screen.findByRole('button', { name: 'Actions for synthetic-web' }))
    await expectNoA11yViolations(await screen.findByRole('menu'))
  })

  it('returns focus to the Actions button after a confirm dialog is cancelled', async () => {
    const { user } = setup([make({})])
    await choose(user, 'Stop', 'synthetic-web')
    const dialog = await screen.findByRole('alertdialog')
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Actions for synthetic-web' })).toHaveFocus())
  })

  it('shows Working... and disables the button while the action runs', async () => {
    const { act, user } = setup([make({})])
    act.mockReturnValue(new Promise(() => {}))
    await choose(user, 'Stop', 'synthetic-web')
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Stop' }))
    const button = await screen.findByRole('button', { name: 'Actions for synthetic-web' })
    await waitFor(() => expect(button).toHaveTextContent('Working...'))
    expect(button).toHaveAttribute('aria-disabled', 'true')
  })

  it('is not clipped: the menu renders in a portal outside the table', async () => {
    const { user } = setup([make({})])
    await user.click(await screen.findByRole('button', { name: 'Actions for synthetic-web' }))
    const menu = await screen.findByRole('menu')
    expect(menu.closest('table')).toBeNull()
    expect(menu.parentElement).toBe(document.body)
  })
})
