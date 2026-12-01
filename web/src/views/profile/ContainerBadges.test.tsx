import { fireEvent, render, screen } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from '@/lib/api/endpoints'
import type { Container } from '@/lib/api/types'
import { ToastProvider } from '@/lib/toast/ToastProvider'
import { expectNoA11yViolations } from '@/test/axe'
import { profileFixture } from '@/test/fixtures'
import { createTestClient } from '@/test/queryWrapper'
import { containerBadges } from '@/lib/containerStatus'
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

describe('containerBadges', () => {
  const base = { state: 'running', restartCount: null, oomKilled: null, exitCode: null }
  it('shows nothing for null and zero values', () => {
    expect(containerBadges(base)).toEqual([])
    expect(containerBadges({ ...base, restartCount: 0, oomKilled: false, exitCode: 0 })).toEqual([])
  })
  it('flips to the crash-loop style at 5 restarts, only while running or restarting', () => {
    expect(containerBadges({ ...base, restartCount: 4 })[0]).toMatchObject({ text: 'Restarts: 4', label: 'Restarts: 4', warn: false })
    expect(containerBadges({ ...base, restartCount: 5 })[0]).toMatchObject({ label: 'Restarts: 5, possible crash loop', warn: true })
    expect(containerBadges({ ...base, state: 'restarting', restartCount: 9 })[0].label).toContain('possible crash loop')
    expect(containerBadges({ ...base, state: 'exited', restartCount: 9 })[0]).toMatchObject({ label: 'Restarts: 9', warn: false })
  })
  it('shows Out of memory only when true', () => {
    expect(containerBadges({ ...base, oomKilled: true }).map((b) => b.text)).toEqual(['Out of memory'])
  })
  it('shows Exit N only on exited containers with a non-zero code', () => {
    expect(containerBadges({ ...base, state: 'exited', exitCode: 137 }).map((b) => b.text)).toEqual(['Exit 137'])
    expect(containerBadges({ ...base, state: 'exited', exitCode: 0 })).toEqual([])
    expect(containerBadges({ ...base, state: 'running', exitCode: 137 })).toEqual([])
  })
})

describe('container badges in the tables', () => {
  it('render in both tables and in Compose groups, and pass axe', async () => {
    vi.spyOn(api, 'getContainers').mockResolvedValue({
      containers: [
        make({ name: 'loop', restartCount: 6, oomKilled: true }),
        make({ name: 'grouped', composeProject: 'proj', composeService: 'web', restartCount: 2 }),
        make({ name: 'dead', state: 'exited', status: 'Exited (137) 1 minute ago', exitCode: 137 }),
        make({ name: 'clean', state: 'exited', status: 'Exited (0) 1 minute ago', exitCode: 0 }),
      ],
    })
    const { container } = render(
      <QueryClientProvider client={createTestClient()}>
        <MemoryRouter>
          <ToastProvider>
            <ContainersPanel profile={profileFixture({ name: 'dev', status: 'running', runtime: 'docker' })} />
          </ToastProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    )
    expect(await screen.findByRole('img', { name: 'Restarts: 6, possible crash loop' })).toBeTruthy()
    expect(screen.getByRole('img', { name: 'Out of memory' })).toBeTruthy()
    expect(screen.getByRole('img', { name: 'Restarts: 2' })).toBeTruthy()
    expect(screen.getByRole('img', { name: 'Exit 137' })).toBeTruthy()
    expect(screen.queryByText('Exit 0')).toBeNull()
    await expectNoA11yViolations(container)
  })
})

describe('port ranges in the tables', () => {
  it('collapse in both tables and a Compose group, fold past 6 labels, and pass axe', async () => {
    const many = Array.from({ length: 50 }, (_, i) => ({ containerPort: 4510 + i, protocol: 'tcp', hostIp: null, hostPort: null }))
    const odd = [1, 3, 5, 7, 9, 11, 13].map((p) => ({ containerPort: p, protocol: 'tcp', hostIp: null, hostPort: null }))
    vi.spyOn(api, 'getContainers').mockResolvedValue({
      containers: [
        make({ name: 'big', ports: [...many, { containerPort: 4566, protocol: 'tcp', hostIp: '0.0.0.0', hostPort: 4566 }] }),
        make({ name: 'grouped', composeProject: 'proj', composeService: 'web', ports: many }),
        make({ name: 'dead', state: 'exited', status: 'Exited (0) 1 minute ago', ports: many }),
        make({ name: 'odd', ports: odd }),
      ],
    })
    const { container } = render(
      <QueryClientProvider client={createTestClient()}>
        <MemoryRouter>
          <ToastProvider>
            <ContainersPanel profile={profileFixture({ name: 'dev', status: 'running', runtime: 'docker' })} />
          </ToastProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    )
    expect((await screen.findAllByText('4510-4559/tcp')).length).toBe(3)
    expect(screen.queryByRole('link', { name: '4510-4559/tcp' })).toBeNull()
    expect(screen.getByRole('link', { name: '4566:4566/tcp' })).toBeTruthy()
    const toggle = screen.getByRole('button', { name: 'Show 2 more ports' })
    expect(screen.queryByText('13/tcp')).toBeNull()
    fireEvent.click(toggle)
    expect(screen.getByText('13/tcp')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Show fewer ports' }))
    expect(screen.queryByText('13/tcp')).toBeNull()
    await expectNoA11yViolations(container)
  })
})
