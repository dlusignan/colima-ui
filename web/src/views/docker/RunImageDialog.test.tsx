import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/lib/api/client'
import { api } from '@/lib/api/endpoints'
import { queryKeys } from '@/lib/api/keys'
import type { DockerImage, ImageDetail, Profile } from '@/lib/api/types'
import { Toaster } from '@/lib/toast/Toaster'
import { ToastProvider } from '@/lib/toast/ToastProvider'
import { expectNoA11yViolations } from '@/test/axe'
import { profileFixture } from '@/test/fixtures'
import { createTestClient } from '@/test/queryWrapper'
import { ImagesSection } from './ImagesSection'

afterEach(() => vi.restoreAllMocks())

const images: DockerImage[] = [
  {
    id: `sha256:${'a'.repeat(12)}${'0'.repeat(52)}`,
    tags: ['synthetic/web:1'],
    sizeBytes: 1024,
    createdAt: '2026-01-01T00:00:00Z',
    containers: 0,
  },
]

const detail = (exposedPorts: number[]): ImageDetail => ({
  id: 'aaaaaaaaaaaa',
  tags: ['synthetic/web:1'],
  digests: [],
  sizeBytes: 1024,
  createdAt: '2026-01-01T00:00:00Z',
  architecture: 'arm64',
  os: 'linux',
  exposedPorts,
  containers: 0,
  containerNames: [],
  layers: [],
  layerCount: 0,
})

function setup(profile: Partial<Profile> = {}, ports: number[] = [80, 443]) {
  vi.spyOn(api, 'getImages').mockResolvedValue({ images })
  const getImage = vi.spyOn(api, 'getImage').mockResolvedValue(detail(ports))
  vi.spyOn(api, 'getVolumes').mockResolvedValue({
    volumes: [
      { name: 'data', driver: 'local', createdAt: '2026-01-01T00:00:00Z', sizeBytes: 1, containers: 0 },
      { name: 'plugin-vol', driver: 'other', createdAt: '2026-01-01T00:00:00Z', sizeBytes: 1, containers: 0 },
    ],
  })
  const client = createTestClient()
  const invalidate = vi.spyOn(client, 'invalidateQueries')
  const view = render(
    <QueryClientProvider client={client}>
      <ToastProvider>
        <MemoryRouter>
          <ImagesSection profile={profileFixture({ name: 'dev', ...profile })} />
        </MemoryRouter>
        <Toaster />
      </ToastProvider>
    </QueryClientProvider>,
  )
  return { getImage, invalidate, user: userEvent.setup(), ...view }
}

type S = ReturnType<typeof setup>
async function open(s: S) {
  await screen.findByRole('table', { name: 'Images in dev' })
  await s.user.click(screen.getByRole('button', { name: 'Run synthetic/web:1' }))
  return within(await screen.findByRole('dialog'))
}
const runButton = (d: ReturnType<typeof within>) => d.getByRole('button', { name: 'Run container' })
const result = { id: 'abcdefabcdef', fullId: 'f'.repeat(64), name: 'web', started: true }

describe('run image dialog', () => {
  it('starts with focus on the name, sends {} for an untouched form and states the summary', async () => {
    const s = setup()
    const run = vi.spyOn(api, 'runImage').mockResolvedValue(result)
    const d = await open(s)
    await waitFor(() => expect(d.getByLabelText('Container name (optional)')).toHaveFocus())
    expect(d.getByText(/from synthetic\/web:1 with 0 published ports, 0 environment variables and 0 volumes/)).toBeInTheDocument()
    expect(d.getByText(/always 127\.0\.0\.1/)).toBeInTheDocument()
    await s.user.click(runButton(d))
    await waitFor(() => expect(run).toHaveBeenCalledTimes(1))
    expect(run.mock.calls[0]).toEqual(['dev', 'aaaaaaaaaaaa', {}])
  })

  it('sends the whole documented body, toasts success with a link, refreshes and returns focus to Run', async () => {
    const s = setup()
    const run = vi.spyOn(api, 'runImage').mockResolvedValue(result)
    const d = await open(s)
    await s.user.type(d.getByLabelText('Container name (optional)'), 'web')
    await s.user.click(d.getByRole('button', { name: 'Add port' }))
    await s.user.type(d.getByLabelText('Host port 1'), '8080')
    await s.user.type(d.getByLabelText('Container port 1'), '80')
    await s.user.selectOptions(d.getByLabelText('Policy'), 'on-failure')
    await s.user.type(d.getByLabelText('Max retries (0 to 10)'), '3')
    await s.user.click(d.getByRole('button', { name: 'Add variable' }))
    await s.user.type(d.getByLabelText('Variable name 1'), 'MODE')
    await s.user.type(d.getByLabelText('Variable value 1'), 'dev')
    await waitFor(() => expect(d.getByRole('button', { name: 'Add volume' })).toBeEnabled())
    await s.user.click(d.getByRole('button', { name: 'Add volume' }))
    expect(d.queryByRole('option', { name: 'plugin-vol' })).not.toBeInTheDocument()
    await s.user.selectOptions(d.getByLabelText('Volume 1'), 'data')
    await s.user.type(d.getByLabelText('Path in container 1'), '/var/lib/data')
    await s.user.click(d.getByLabelText(/Read-only/))
    await s.user.type(d.getByLabelText('Memory limit (MiB)'), '512')
    await s.user.type(d.getByLabelText('CPUs'), '1.5')
    expect(d.getByText(/with 1 published port, 1 environment variable and 1 volume\./)).toBeInTheDocument()
    await s.user.click(runButton(d))
    await waitFor(() => expect(run).toHaveBeenCalledTimes(1))
    expect(run.mock.calls[0][2]).toEqual({
      name: 'web',
      ports: [{ containerPort: 80, hostPort: 8080, protocol: 'tcp' }],
      restartPolicy: { name: 'on-failure', maxRetries: 3 },
      env: [{ name: 'MODE', value: 'dev' }],
      volumes: [{ volume: 'data', destination: '/var/lib/data', readOnly: true }],
      memoryMiB: 512,
      cpus: 1.5,
    })
    expect(await screen.findByText('Container web started')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'View containers' })).toHaveAttribute('href', '/profiles/dev')
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    await waitFor(() => expect(screen.getByRole('button', { name: 'Run synthetic/web:1' })).toHaveFocus())
    const keys = s.invalidate.mock.calls.map((c) => JSON.stringify((c[0] as { queryKey: unknown }).queryKey))
    expect(keys).toContain(JSON.stringify(queryKeys.containers('dev')))
    expect(keys).toContain(JSON.stringify(queryKeys.images('dev')))
  })

  it('says the container was created but did not start, with its name', async () => {
    const s = setup()
    vi.spyOn(api, 'runImage').mockResolvedValue({ ...result, started: false })
    const d = await open(s)
    await s.user.click(runButton(d))
    expect(await screen.findByText('Container web was created but did not start')).toBeInTheDocument()
    expect(screen.queryByText('Container web started')).not.toBeInTheDocument()
  })

  it('fills the exposed ports only on click, skipping ones already listed', async () => {
    const s = setup()
    const d = await open(s)
    await waitFor(() => expect(d.getByRole('button', { name: 'Add exposed ports' })).toBeEnabled())
    expect(d.queryByLabelText('Host port 1')).not.toBeInTheDocument()
    await s.user.click(d.getByRole('button', { name: 'Add exposed ports' }))
    expect(d.getByLabelText('Host port 1')).toHaveValue('80')
    expect(d.getByLabelText('Container port 2')).toHaveValue('443')
    await s.user.click(d.getByRole('button', { name: 'Add exposed ports' }))
    expect(d.queryByLabelText('Host port 3')).not.toBeInTheDocument()
  })

  it('disables the exposed-ports button when the image exposes none', async () => {
    const s = setup({}, [])
    const d = await open(s)
    expect(await d.findByText('This image declares no exposed ports.')).toBeInTheDocument()
    expect(d.getByRole('button', { name: 'Add exposed ports' })).toBeDisabled()
  })

  it('shows per-field errors, disables Run while invalid and sends nothing', async () => {
    const s = setup()
    const run = vi.spyOn(api, 'runImage').mockResolvedValue(result)
    const d = await open(s)
    await s.user.type(d.getByLabelText('Container name (optional)'), 'a')
    expect(d.getByText(/Use 2 to 128 letters/)).toBeInTheDocument()
    expect(runButton(d)).toBeDisabled()
    await s.user.type(d.getByLabelText('Container name (optional)'), 'b')
    expect(runButton(d)).toBeEnabled()
    await s.user.type(d.getByLabelText('Memory limit (MiB)'), '15')
    expect(d.getByText(/Use a whole number from 16 to 262144/)).toBeInTheDocument()
    await s.user.type(d.getByLabelText('CPUs'), '65')
    expect(d.getByText(/Use a number from 0.1 to 64/)).toBeInTheDocument()
    expect(runButton(d)).toBeDisabled()
    await s.user.click(runButton(d))
    expect(run).not.toHaveBeenCalled()
  })

  it('masks env values with a show toggle and keeps them out of the summary, toasts and errors', async () => {
    const s = setup()
    const canary = 'canary-secret-value'
    const run = vi.spyOn(api, 'runImage').mockRejectedValue(new ApiError(502, 'docker_unavailable', `raw ${canary}`))
    const d = await open(s)
    await s.user.click(d.getByRole('button', { name: 'Add variable' }))
    await s.user.type(d.getByLabelText('Variable name 1'), 'TOKEN')
    const value = d.getByLabelText('Variable value 1')
    await s.user.type(value, canary)
    expect(value).toHaveAttribute('type', 'password')
    expect(d.getByRole('button', { name: 'Show value 1' })).toHaveAttribute('aria-pressed', 'false')
    expect(document.body.textContent).not.toContain(canary)
    await s.user.click(d.getByRole('button', { name: 'Show value 1' }))
    expect(value).toHaveAttribute('type', 'text')
    expect(d.getByRole('button', { name: 'Show value 1' })).toHaveAttribute('aria-pressed', 'true')
    await s.user.click(d.getByRole('button', { name: 'Show value 1' }))
    expect(value).toHaveAttribute('type', 'password')
    await s.user.click(runButton(d))
    await waitFor(() => expect(run).toHaveBeenCalledTimes(1))
    expect(await screen.findByText(/Docker did not answer/)).toBeInTheDocument()
    expect(document.body.textContent).not.toContain(canary)
    // The value is also absent from the invalid-value message.
    await s.user.clear(d.getByLabelText('Variable name 1'))
    expect(document.body.textContent).not.toContain(canary)
  })

  it('sends one request for a double submit', async () => {
    const s = setup()
    let resolve: (v: typeof result) => void = () => {}
    const run = vi.spyOn(api, 'runImage').mockReturnValue(new Promise((r) => (resolve = r)))
    const d = await open(s)
    const button = runButton(d)
    await s.user.dblClick(button)
    await s.user.keyboard('{Enter}')
    expect(run).toHaveBeenCalledTimes(1)
    resolve(result)
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(run).toHaveBeenCalledTimes(1)
  })

  it.each([
    [new ApiError(404, 'not_found', 'raw docker text'), /no longer exists/],
    [new ApiError(409, 'conflict', 'raw docker text'), /name or a host port is already in use/],
    [new ApiError(409, 'invalid_state', 'raw docker text'), /not running, or it does not use the Docker runtime/],
    [new ApiError(409, 'profile_busy', 'raw docker text'), /start, stop or restart is running/],
    [new ApiError(422, 'invalid_request', 'raw docker text', { fields: { volumes: 'raw docker text' } }), /unknown or is not a plain local volume/],
    [new ApiError(422, 'invalid_request', 'raw docker text', { fields: { 'ports[0].hostPort': 'raw docker text' } }), /did not accept the settings/],
  ])('shows a fixed text for %s and never the server text', async (error, text) => {
    const s = setup()
    vi.spyOn(api, 'runImage').mockRejectedValue(error)
    const d = await open(s)
    await s.user.click(runButton(d))
    expect(await d.findByRole('alert')).toHaveTextContent(text)
    expect(document.body.textContent).not.toContain('raw docker text')
    expect(screen.getByRole('dialog')).toBeInTheDocument()
  })

  it('puts a 422 field error on its field with a fixed text', async () => {
    const s = setup()
    vi.spyOn(api, 'runImage').mockRejectedValue(
      new ApiError(422, 'invalid_request', 'x', { fields: { 'ports[0].hostPort': 'raw docker text' } }),
    )
    const d = await open(s)
    await s.user.click(d.getByRole('button', { name: 'Add port' }))
    await s.user.type(d.getByLabelText('Host port 1'), '8080')
    await s.user.type(d.getByLabelText('Container port 1'), '80')
    await s.user.click(runButton(d))
    expect(await d.findByText('The server did not accept this value.')).toBeInTheDocument()
    expect(d.getByLabelText('Host port 1')).toBeInvalid()
  })

  it('toasts a fixed text for a 502 and never the Docker text', async () => {
    const s = setup()
    vi.spyOn(api, 'runImage').mockRejectedValue(new ApiError(502, 'docker_unavailable', 'raw docker text'))
    const d = await open(s)
    await s.user.click(runButton(d))
    expect(await screen.findByText(/Docker did not answer/)).toBeInTheDocument()
    expect(document.body.textContent).not.toContain('raw docker text')
  })

  it('disables Run with a reason for a profile that is not running Docker, or is busy', async () => {
    const a = setup({ runtime: 'containerd' })
    await screen.findByRole('table', { name: 'Images in dev' })
    expect(screen.getByRole('button', { name: 'Run synthetic/web:1' })).toHaveAttribute('aria-disabled', 'true')
    expect(screen.getByText('This profile does not use the Docker runtime.')).toBeInTheDocument()
    a.unmount()
    setup({ activeJobId: 'j_1' })
    await screen.findByRole('table', { name: 'Images in dev' })
    expect(screen.getByRole('button', { name: 'Run synthetic/web:1' })).toHaveAttribute('aria-disabled', 'true')
    expect(screen.getByText('A start, stop or restart is running on this profile.')).toBeInTheDocument()
  })

  it('passes axe with the dialog open and rows added', async () => {
    const s = setup()
    const d = await open(s)
    await s.user.click(d.getByRole('button', { name: 'Add port' }))
    await s.user.click(d.getByRole('button', { name: 'Add variable' }))
    await waitFor(() => expect(d.getByRole('button', { name: 'Add volume' })).toBeEnabled())
    await s.user.click(d.getByRole('button', { name: 'Add volume' }))
    await expectNoA11yViolations(document.body)
  })

  it('closes with Cancel, sends nothing and returns focus to Run', async () => {
    const s = setup()
    const run = vi.spyOn(api, 'runImage').mockResolvedValue(result)
    const d = await open(s)
    await s.user.click(d.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(run).not.toHaveBeenCalled()
    await waitFor(() => expect(screen.getByRole('button', { name: 'Run synthetic/web:1' })).toHaveFocus())
  })
})
