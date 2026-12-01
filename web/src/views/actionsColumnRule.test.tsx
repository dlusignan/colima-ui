import { render, screen, within } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import type { ReactElement } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from '@/lib/api/endpoints'
import { ToastProvider } from '@/lib/toast/ToastProvider'
import { profileFixture } from '@/test/fixtures'
import { createTestClient } from '@/test/queryWrapper'
import { CreateProfileProvider } from '@/views/create/CreateProfileProvider'
import { DashboardView } from '@/views/dashboard/DashboardView'
import { ImagesSection } from '@/views/docker/ImagesSection'
import { NetworksSection } from '@/views/docker/NetworksSection'
import { VolumesSection } from '@/views/docker/VolumesSection'

afterEach(() => vi.restoreAllMocks())

/**
 * The UI design rule (CLAUDE.md, "UI design rules"): every table column named `Actions` holds exactly one
 * shared MenuButton per row and no other button. This fails when a view renders an `Actions` header over
 * inline buttons, or over nothing.
 */
function expectActionsColumnsUseTheMenu(table: HTMLElement) {
  const headers = within(table).getAllByRole('columnheader')
  const column = headers.findIndex((h) => h.textContent?.trim() === 'Actions')
  expect(column, 'the table has an Actions column').toBeGreaterThanOrEqual(0)
  const rows = within(table).getAllByRole('row').filter((r) => within(r).queryAllByRole('columnheader').length === 0)
  expect(rows.length).toBeGreaterThan(0)
  for (const row of rows) {
    const cell = row.querySelectorAll('td, th')[column] as HTMLElement
    const buttons = within(cell).queryAllByRole('button')
    const menus = buttons.filter((b) => b.getAttribute('aria-haspopup') === 'menu')
    expect(menus, 'one Actions menu button in the cell').toHaveLength(1)
    expect(menus[0]).toHaveAccessibleName(/^Actions for /)
    expect(buttons, 'no inline button next to the menu button').toHaveLength(1)
  }
}

function renderView(ui: ReactElement) {
  return render(
    <QueryClientProvider client={createTestClient()}>
      <ToastProvider>
        <MemoryRouter>
          <CreateProfileProvider>{ui}</CreateProfileProvider>
        </MemoryRouter>
      </ToastProvider>
    </QueryClientProvider>,
  )
}

const dev = profileFixture({ name: 'dev', status: 'running' })

describe('Actions column rule', () => {
  it('holds on the dashboard profile table', async () => {
    vi.spyOn(api, 'listProfiles').mockResolvedValue({ profiles: [dev, profileFixture({ name: 'prod', status: 'stopped' })] })
    renderView(<DashboardView />)
    expectActionsColumnsUseTheMenu(await screen.findByRole('table', { name: 'Colima profiles' }))
  })

  it('holds on the images table', async () => {
    vi.spyOn(api, 'getImages').mockResolvedValue({
      images: [{ id: `sha256:${'a'.repeat(64)}`, tags: ['synthetic/web:1'], sizeBytes: 1, createdAt: '2026-01-01T00:00:00Z', containers: 0 }],
    })
    renderView(<ImagesSection profile={dev} />)
    expectActionsColumnsUseTheMenu(await screen.findByRole('table', { name: 'Images in dev' }))
  })

  it('holds on the volumes table', async () => {
    vi.spyOn(api, 'getVolumes').mockResolvedValue({
      volumes: [{ name: 'synthetic-data', driver: 'local', createdAt: '2026-01-01T00:00:00Z', sizeBytes: 1, containers: 0 }],
    })
    renderView(<VolumesSection profile={dev} />)
    expectActionsColumnsUseTheMenu(await screen.findByRole('table', { name: 'Volumes in dev' }))
  })

  it('holds on the networks table', async () => {
    vi.spyOn(api, 'getNetworks').mockResolvedValue({
      networks: [{ id: 'aaaaaaaaaaaa', name: 'synthetic-app', driver: 'bridge', scope: 'local', internal: false, containers: 0 }],
    })
    renderView(<NetworksSection profile={dev} />)
    expectActionsColumnsUseTheMenu(await screen.findByRole('table', { name: 'Networks in dev' }))
  })

  it('catches a table that keeps inline buttons under an Actions header', () => {
    render(
      <table>
        <thead>
          <tr>
            <th>Name</th>
            <th>Actions</th>
          </tr>
        </thead>
        <tbody>
          <tr>
            <th scope="row">x</th>
            <td>
              <button type="button">Remove x</button>
            </td>
          </tr>
        </tbody>
      </table>,
    )
    expect(() => expectActionsColumnsUseTheMenu(screen.getByRole('table'))).toThrow()
  })
})
