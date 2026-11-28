import { render, screen, within } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'
import { api } from '@/lib/api/endpoints'
import { profileFixture } from '@/test/fixtures'
import { createTestClient } from '@/test/queryWrapper'
import { ContainersPanel } from '@/views/profile/ContainersPanel'
import { ToastProvider } from '@/lib/toast/ToastProvider'
import { Layout } from './Layout'

afterEach(() => vi.restoreAllMocks())

describe('responsive layout', () => {
  it('lets the page span the window: no width cap, fluid padding', () => {
    const { container } = render(
      <QueryClientProvider client={createTestClient()}>
        <MemoryRouter>
          <Layout />
        </MemoryRouter>
      </QueryClientProvider>,
    )
    const main = container.querySelector('main')
    expect(main?.className).not.toMatch(/max-w-/)
    expect(main?.className).not.toContain('mx-auto')
    expect(main?.className).toContain('p-4')
    expect(main?.className).toContain('sm:p-6')
    expect(container.querySelector('header')?.className).toContain('flex-wrap')
  })

  it('header has the title, Dashboard and Architecture links: no Shortcuts button, no Theme picker', () => {
    const { container } = render(
      <QueryClientProvider client={createTestClient()}>
        <MemoryRouter>
          <Layout />
        </MemoryRouter>
      </QueryClientProvider>,
    )
    const header = container.querySelector('header') as HTMLElement
    expect(header.className).toContain('flex-wrap')
    expect(within(header).getByText('Colima UI')).toBeInTheDocument()
    expect(within(header).getByRole('link', { name: 'Dashboard' })).toBeInTheDocument()
    const arch = within(header).getByRole('link', { name: 'Architecture' })
    expect(arch).toHaveAttribute('href', '/docs/c4')
    expect(arch).toHaveAttribute('target', '_blank')
    expect(arch.getAttribute('rel')?.split(' ').sort()).toEqual(['noopener', 'noreferrer'])
    expect(arch.className).toContain('ml-auto')
    // The header wraps and keeps the link on the right side when there is room.
    expect(header.className).toContain('justify-between')
    expect(header.className).toContain('flex-wrap')
    expect(within(header).queryByRole('button')).toBeNull()
    expect(within(header).queryByText('Shortcuts')).toBeNull()
    expect(within(header).queryByText('Theme')).toBeNull()
    expect(within(header).queryByRole('combobox')).toBeNull()
  })

  it('hides lower-priority container columns progressively and keeps Actions visible', async () => {
    vi.spyOn(api, 'getContainers').mockResolvedValue({
      containers: [
        {
          id: 'aaaaaaaaaaaa',
          fullId: 'a'.repeat(64),
          name: 'synthetic-application-main-api-1',
          image: 'synthetic/long:4.0',
          state: 'running',
          status: 'Up 2 hours',
          cpuPercent: 1,
          memoryBytes: 1024,
          createdAt: '2026-01-01T00:00:00Z',
          ports: [],
          composeProject: '',
          composeService: '',
          restartCount: null,
          oomKilled: null,
          exitCode: null,
        },
      ],
    })
    render(
      <QueryClientProvider client={createTestClient()}>
        <MemoryRouter>
          <ToastProvider>
            <ContainersPanel profile={profileFixture({ name: 'dev', status: 'running', runtime: 'docker' })} />
          </ToastProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    )
    const header = async (name: string) => {
      const all = await screen.findAllByRole('columnheader', { name, hidden: true })
      expect(all).toHaveLength(2)
      return all
    }
    const hiddenBy = async (name: string, cls: string) => {
      for (const h of await header(name)) expect(h.className).toContain(cls)
    }
    await hiddenBy('Created', 'hidden lg:table-cell')
    await hiddenBy('Ports', 'hidden md:table-cell')
    await hiddenBy('CPU', 'hidden sm:table-cell')
    await hiddenBy('Memory', 'hidden sm:table-cell')
    for (const name of ['Name', 'Image', 'Status', 'Logs', 'Actions']) {
      for (const h of await header(name)) expect(h.className).not.toContain('hidden')
    }
    // Both tables draw the same fixed column layout, hidden columns included.
    const layouts = screen.getAllByRole('table', { hidden: true }).map((t) => {
      expect(t.className).toContain('table-fixed')
      return Array.from(t.querySelectorAll('col')).map((c) => c.className)
    })
    expect(layouts).toHaveLength(2)
    expect(layouts[0]).toHaveLength(9)
    expect(layouts[0]).toEqual(layouts[1])
    expect(layouts[0][3]).toContain('hidden md:table-column')
    expect(layouts[0][4]).toContain('hidden lg:table-column')
    const row = await screen.findByRole('rowheader', { name: 'synthetic-application-main-api-1' })
    expect(row.className).toContain('break-words')
    expect(row.getAttribute('title')).toBe('synthetic-application-main-api-1')
    expect(screen.getByRole('region', { name: 'Running containers table' }).className).toContain('overflow-x-auto')
  })

  it('keeps a side gutter on phone-width dialogs', () => {
    render(
      <Dialog open>
        <DialogContent>
          <DialogTitle>Synthetic</DialogTitle>
        </DialogContent>
      </Dialog>,
    )
    const popup = screen.getByRole('dialog')
    expect(popup.className).toContain('w-[calc(100%-2rem)]')
    expect(popup.className).toContain('max-w-lg')
  })
})
