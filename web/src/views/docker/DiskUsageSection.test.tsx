import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/lib/api/client'
import { api } from '@/lib/api/endpoints'
import { queryKeys } from '@/lib/api/keys'
import type { DockerCleanupPreview, DockerUsage } from '@/lib/api/types'
import { Toaster } from '@/lib/toast/Toaster'
import { ToastProvider } from '@/lib/toast/ToastProvider'
import { expectNoA11yViolations } from '@/test/axe'
import { jobFixture, profileFixture } from '@/test/fixtures'
import { createTestClient } from '@/test/queryWrapper'
import { DiskUsageSection } from './DiskUsageSection'

beforeEach(() => window.localStorage.clear())
afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

const MiB = 1024 ** 2
const usage: DockerUsage = {
  images: { totalBytes: 100 * MiB, reclaimableBytes: 40 * MiB, count: 12 },
  containers: { totalBytes: 5 * MiB, reclaimableBytes: MiB, count: 5 },
  volumes: { totalBytes: null, reclaimableBytes: null, count: 3 },
  buildCache: { totalBytes: 20 * MiB, reclaimableBytes: 10 * MiB, count: 40 },
}
const preview: DockerCleanupPreview = {
  containers: { count: 3, bytes: MiB },
  networks: { count: 2 },
  images: { count: 4, bytes: null },
  buildCache: { bytes: 10 * MiB },
}

type Status = 'running' | 'stopped'
function setup(
  opts: {
    status?: Status
    activeJobId?: string | null
    usageFails?: boolean
    usage?: DockerUsage | Promise<DockerUsage>
    preview?: DockerCleanupPreview | Promise<DockerCleanupPreview>
  } = {},
) {
  const getUsage = vi.spyOn(api, 'getDockerUsage')
  if (opts.usageFails) getUsage.mockRejectedValueOnce(new ApiError(500, 'internal', 'x'))
  getUsage.mockImplementation(() => Promise.resolve(opts.usage ?? usage))
  const getPreview = vi.spyOn(api, 'getDockerCleanupPreview').mockImplementation(() => Promise.resolve(opts.preview ?? preview))
  const prune = vi.spyOn(api, 'pruneBuildCache').mockResolvedValue({ removedCount: 40, reclaimedBytes: 10 * MiB, resultComplete: true })
  const startCleanup = vi
    .spyOn(api, 'startDockerCleanup')
    .mockResolvedValue({ jobId: 'j_c', action: 'docker-cleanup', profile: 'dev', state: 'running' })
  const getJob = vi.spyOn(api, 'getJob').mockResolvedValue(jobFixture({ id: 'j_c', action: 'docker-cleanup', output: [{ seq: 1, line: 'Removing stopped containers...' }] }))
  const cancelJob = vi.spyOn(api, 'cancelJob').mockResolvedValue(jobFixture({ id: 'j_c', action: 'docker-cleanup', state: 'running' }))
  const client = createTestClient()
  const invalidate = vi.spyOn(client, 'invalidateQueries')
  const view = render(
    <QueryClientProvider client={client}>
      <ToastProvider>
        <MemoryRouter>
          <DiskUsageSection
            profile={profileFixture({ name: 'dev', status: opts.status ?? 'running', activeJobId: opts.activeJobId ?? null })}
          />
        </MemoryRouter>
        <Toaster />
      </ToastProvider>
    </QueryClientProvider>,
  )
  return { getUsage, getPreview, prune, startCleanup, getJob, cancelJob, invalidate, client, user: userEvent.setup(), ...view }
}

describe('disk usage table', () => {
  it('shows counts, sizes and unknown values, and passes axe', async () => {
    const { container, getUsage } = setup()
    const table = await screen.findByRole('table', { name: 'Docker disk usage in dev' })
    const images = within(table).getByRole('rowheader', { name: 'Images' }).closest('tr')!
    expect(within(images).getByText('12')).toBeInTheDocument()
    expect(within(images).getByText('100 MiB')).toBeInTheDocument()
    expect(within(images).getByText('40 MiB')).toBeInTheDocument()
    const volumes = within(table).getByRole('rowheader', { name: 'Volumes' }).closest('tr')!
    expect(within(volumes).getAllByText('unknown')).toHaveLength(2)
    expect(getUsage).toHaveBeenCalledTimes(1)
    await expectNoA11yViolations(container)
  })

  it('makes no request for a stopped profile and disables the actions with a reason', async () => {
    const { getUsage } = setup({ status: 'stopped' })
    expect(await screen.findByText('Start the profile to see its disk usage.')).toBeInTheDocument()
    expect(getUsage).not.toHaveBeenCalled()
    expect(screen.getByRole('button', { name: 'Clean up unused' })).toHaveAttribute('aria-disabled', 'true')
    expect(screen.getByRole('button', { name: 'Clean up unused' })).toHaveAccessibleDescription('Start the profile to use these actions.')
    expect(screen.getByRole('button', { name: 'Clear build cache' })).toHaveAccessibleDescription('Start the profile to use these actions.')
  })

  it('disables the actions while a profile job runs', async () => {
    setup({ activeJobId: 'j_9' })
    await screen.findByRole('table')
    expect(screen.getByRole('button', { name: 'Clear build cache' })).toHaveAttribute('aria-disabled', 'true')
    expect(screen.getByRole('button', { name: 'Clean up unused' })).toHaveAttribute('aria-disabled', 'true')
  })

  it('shows a load error with Retry', async () => {
    const second = setup({ usageFails: true })
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Disk usage could not be loaded.')
    await second.user.click(within(alert).getByRole('button', { name: 'Retry' }))
    expect(await screen.findByRole('table', { name: 'Docker disk usage in dev' })).toBeInTheDocument()
  })
})

async function openDialog(user: ReturnType<typeof userEvent.setup>, trigger: string) {
  await screen.findByRole('table')
  await user.click(screen.getByRole('button', { name: trigger }))
  return await screen.findByRole('alertdialog')
}

describe('clear build cache', () => {
  it('focuses Cancel, sends one request and toasts the reclaimed bytes', async () => {
    const { prune, user, invalidate } = setup()
    const dialog = await openDialog(user, 'Clear build cache')
    await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus())
    const confirm = within(dialog).getByRole('button', { name: 'Clear build cache' })
    await user.dblClick(confirm)
    await waitFor(() => expect(prune).toHaveBeenCalled())
    expect(prune).toHaveBeenCalledTimes(1)
    expect(await screen.findByText('Build cache cleared, 10 MiB freed.')).toBeInTheDocument()
    await waitFor(() => expect(invalidate).toHaveBeenCalledWith({ queryKey: queryKeys.usage('dev') }))
  })

  it('says the amount is unknown when the result is incomplete', async () => {
    const { prune, user } = setup()
    prune.mockResolvedValue({ removedCount: null, reclaimedBytes: null, resultComplete: false })
    const dialog = await openDialog(user, 'Clear build cache')
    await user.click(within(dialog).getByRole('button', { name: 'Clear build cache' }))
    expect(await screen.findByText(/amount freed is unknown/)).toBeInTheDocument()
  })

  it('shows a fixed error text when it fails', async () => {
    const { prune, user } = setup()
    prune.mockRejectedValue(new ApiError(502, 'docker_unavailable', 'raw docker text'))
    const dialog = await openDialog(user, 'Clear build cache')
    await user.click(within(dialog).getByRole('button', { name: 'Clear build cache' }))
    expect(await screen.findByText('Docker is not reachable in this VM yet.')).toBeInTheDocument()
    expect(screen.queryByText(/raw docker text/)).toBeNull()
  })

  it('sends nothing when cancelled', async () => {
    const { prune, user } = setup()
    const dialog = await openDialog(user, 'Clear build cache')
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    expect(prune).not.toHaveBeenCalled()
  })
})

describe('clean up unused', () => {
  it('loads the preview once per opening and shows the four categories and the safety sentence', async () => {
    const { getPreview, user } = setup()
    let dialog = await openDialog(user, 'Clean up unused')
    await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus())
    const list = await within(dialog).findByRole('list', { name: 'What would be removed' })
    expect(within(list).getByText('Stopped containers: 3, 1 MiB')).toBeInTheDocument()
    expect(within(list).getByText('Unused networks: 2')).toBeInTheDocument()
    expect(within(list).getByText('Dangling images: 4, unknown')).toBeInTheDocument()
    expect(within(list).getByText('Build cache: 10 MiB')).toBeInTheDocument()
    expect(dialog).toHaveTextContent('Volumes and tagged images are never touched.')
    // One read from the section (it decides whether the button is enabled), one from the opening.
    expect(getPreview).toHaveBeenCalledTimes(2)
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    dialog = await openDialog(user, 'Clean up unused')
    await within(dialog).findByRole('list', { name: 'What would be removed' })
    expect(getPreview).toHaveBeenCalledTimes(3)
  })

  it('passes axe with the dialog open', async () => {
    const { user } = setup()
    const dialog = await openDialog(user, 'Clean up unused')
    await within(dialog).findByRole('list', { name: 'What would be removed' })
    await expectNoA11yViolations(document.body)
  })

  it('shows a loading state, then an error with Retry', async () => {
    const { getPreview, user } = setup()
    getPreview.mockRejectedValueOnce(new ApiError(500, 'internal', 'x'))
    const dialog = await openDialog(user, 'Clean up unused')
    const alert = await within(dialog).findByRole('alert')
    expect(alert).toHaveTextContent('The preview could not be loaded.')
    expect(within(dialog).getByRole('button', { name: 'Clean up' })).toBeDisabled()
    await user.click(within(alert).getByRole('button', { name: 'Retry' }))
    expect(await within(dialog).findByRole('list', { name: 'What would be removed' })).toBeInTheDocument()
  })

  it('says there is nothing to clean up and disables confirm', async () => {
    const { getPreview, user } = setup()
    getPreview.mockResolvedValue({ containers: { count: 0, bytes: 0 }, networks: { count: 0 }, images: { count: 0, bytes: 0 }, buildCache: { bytes: 0 } })
    const dialog = await openDialog(user, 'Clean up unused')
    expect(await within(dialog).findByText('Nothing to clean up.')).toBeInTheDocument()
    expect(within(dialog).getByRole('button', { name: 'Clean up' })).toBeDisabled()
  })

  it('shows loading text while the preview is pending', async () => {
    const { getPreview, user } = setup()
    getPreview.mockReturnValue(new Promise(() => {}))
    const dialog = await openDialog(user, 'Clean up unused')
    expect(within(dialog).getByText('Loading the preview…')).toBeInTheDocument()
    expect(within(dialog).getByRole('button', { name: 'Clean up' })).toBeDisabled()
  })

  it('starts one job on a double confirm, shows the banner, disables the buttons and cancels', async () => {
    const { startCleanup, cancelJob, user } = setup()
    const dialog = await openDialog(user, 'Clean up unused')
    await within(dialog).findByRole('list', { name: 'What would be removed' })
    await user.dblClick(within(dialog).getByRole('button', { name: 'Clean up' }))
    const banner = await screen.findByRole('status', { name: 'Running clean-up' })
    expect(startCleanup).toHaveBeenCalledTimes(1)
    expect(await within(banner).findByText('Removing stopped containers...')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Clear build cache' })).toHaveAttribute('aria-disabled', 'true')
    expect(screen.getByRole('button', { name: 'Clean up unused' })).toHaveAttribute('aria-disabled', 'true')
    expect(screen.getByRole('button', { name: 'Clean up unused' })).toHaveAccessibleDescription('A clean-up is running.')
    await user.click(within(banner).getByRole('button', { name: 'Cancel the clean-up' }))
    expect(cancelJob).toHaveBeenCalledWith('j_c')
    expect(within(banner).getByText('Cancelling the clean-up…')).toBeInTheDocument()
  })

  it('refreshes the Docker queries when the job ends', async () => {
    const { getJob, invalidate, user } = setup()
    const dialog = await openDialog(user, 'Clean up unused')
    await within(dialog).findByRole('list', { name: 'What would be removed' })
    await user.click(within(dialog).getByRole('button', { name: 'Clean up' }))
    await screen.findByRole('status', { name: 'Running clean-up' })
    getJob.mockResolvedValue(jobFixture({ id: 'j_c', action: 'docker-cleanup', state: 'succeeded', exitCode: 0 }))
    await act(async () => {
      await new Promise((r) => setTimeout(r, 2200))
    })
    await waitFor(() => expect(screen.queryByRole('status', { name: 'Running clean-up' })).toBeNull(), { timeout: 4000 })
    for (const key of [queryKeys.usage('dev'), queryKeys.engine('dev'), queryKeys.images('dev'), queryKeys.containers('dev'), queryKeys.volumes('dev'), queryKeys.networks('dev')]) {
      expect(invalidate).toHaveBeenCalledWith({ queryKey: key })
    }
    expect(screen.getByRole('button', { name: 'Clean up unused' })).toBeEnabled()
    expect(window.localStorage.getItem('colima-ui:docker-cleanups')).toBe('{}')
  }, 15000)

  it('adopts the running job on a 409 conflict', async () => {
    const { startCleanup, getJob, user } = setup()
    startCleanup.mockRejectedValue(new ApiError(409, 'conflict', 'x', { jobId: 'j_other' }))
    getJob.mockResolvedValue(jobFixture({ id: 'j_other', action: 'docker-cleanup' }))
    const dialog = await openDialog(user, 'Clean up unused')
    await within(dialog).findByRole('list', { name: 'What would be removed' })
    await user.click(within(dialog).getByRole('button', { name: 'Clean up' }))
    await screen.findByRole('status', { name: 'Running clean-up' })
    expect(getJob).toHaveBeenCalledWith('j_other', expect.anything())
    expect(screen.getByText('A clean-up is already running on this profile. Following it.')).toBeInTheDocument()
  })

  it('shows a fixed message for profile_busy', async () => {
    const { startCleanup, user } = setup()
    startCleanup.mockRejectedValue(new ApiError(409, 'profile_busy', 'raw text', { jobId: 'j_s' }))
    const dialog = await openDialog(user, 'Clean up unused')
    await within(dialog).findByRole('list', { name: 'What would be removed' })
    await user.click(within(dialog).getByRole('button', { name: 'Clean up' }))
    expect(await screen.findByText(/start, stop or restart is running/)).toBeInTheDocument()
    expect(screen.queryByText(/raw text/)).toBeNull()
  })
})

describe('buttons that have nothing to act on', () => {
  const noCache: DockerUsage = { ...usage, buildCache: { totalBytes: 0, reclaimableBytes: 0, count: 0 } }
  const empty: DockerCleanupPreview = { containers: { count: 0, bytes: 0 }, networks: { count: 0 }, images: { count: 0, bytes: 0 }, buildCache: { bytes: 0 } }
  const never = () => new Promise<never>(() => {})

  it('disables Clear build cache with a reason when reclaimable is 0, and a click does nothing', async () => {
    const { prune, user } = setup({ usage: noCache })
    await screen.findByRole('table')
    const button = screen.getByRole('button', { name: 'Clear build cache' })
    expect(button).toHaveAttribute('aria-disabled', 'true')
    expect(button).toHaveAccessibleDescription('No build cache to clear')
    await user.click(button)
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(prune).not.toHaveBeenCalled()
  })

  it('enables Clear build cache when something is reclaimable and opens its confirmation', async () => {
    const { user } = setup()
    await openDialog(user, 'Clear build cache')
  })

  it('enables Clear build cache and Clean up unused when the figures are null', async () => {
    const nulls: DockerUsage = { ...usage, buildCache: { totalBytes: null, reclaimableBytes: null, count: 0 } }
    setup({ usage: nulls, preview: { ...empty, buildCache: { bytes: null } } })
    await screen.findByRole('table')
    await waitFor(() => expect(screen.getByRole('button', { name: 'Clean up unused' })).not.toHaveAttribute('aria-disabled', 'true'))
    expect(screen.getByRole('button', { name: 'Clear build cache' })).not.toHaveAttribute('aria-disabled', 'true')
  })

  it('disables both with "Usage not loaded yet" while the usage loads', async () => {
    setup({ usage: never(), preview: never() })
    const clear = await screen.findByRole('button', { name: 'Clear build cache' })
    expect(clear).toHaveAttribute('aria-disabled', 'true')
    expect(clear).toHaveAccessibleDescription('Usage not loaded yet')
    expect(screen.getByRole('button', { name: 'Clean up unused' })).toHaveAccessibleDescription('Usage not loaded yet')
  })

  it('disables Clean up unused when every source is empty, and a click does nothing', async () => {
    const { startCleanup, user } = setup({ usage: noCache, preview: empty })
    await screen.findByRole('table')
    await waitFor(() => expect(screen.getByRole('button', { name: 'Clean up unused' })).toHaveAccessibleDescription('Nothing to clean up'))
    await user.click(screen.getByRole('button', { name: 'Clean up unused' }))
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(startCleanup).not.toHaveBeenCalled()
  })

  it('keeps Clean up unused enabled when one source has something', async () => {
    const { user, getPreview } = setup({ preview: { ...empty, networks: { count: 1 } } })
    await screen.findByRole('table')
    await waitFor(() => expect(getPreview).toHaveBeenCalled())
    await openDialog(user, 'Clean up unused')
  })

  it('lets the profile and job reasons win over the empty reason', async () => {
    setup({ usage: noCache, preview: empty, activeJobId: 'j_1' })
    await screen.findByRole('table')
    const clear = screen.getByRole('button', { name: 'Clear build cache' })
    expect(clear).toHaveAccessibleDescription('A start, stop or restart is running on this profile.')
    expect(screen.queryByText('No build cache to clear')).not.toBeInTheDocument()
  })

  it('turns Clean up unused disabled once the refreshed preview shows nothing left', async () => {
    const { client, getPreview } = setup()
    await screen.findByRole('table')
    await waitFor(() => expect(screen.getByRole('button', { name: 'Clean up unused' })).not.toHaveAttribute('aria-disabled', 'true'))
    // A finished clean-up invalidates the usage key, which the preview sits under (see useCleanupJob).
    getPreview.mockImplementation(() => Promise.resolve(empty))
    await act(() => client.invalidateQueries({ queryKey: queryKeys.usage('dev') }))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Clean up unused' })).toHaveAccessibleDescription('Nothing to clean up'))
  })
})
