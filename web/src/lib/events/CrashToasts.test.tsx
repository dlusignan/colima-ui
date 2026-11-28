import { act, fireEvent, render, screen } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { Toaster } from '@/lib/toast/Toaster'
import { ToastProvider } from '@/lib/toast/ToastProvider'
import { expectNoA11yViolations } from '@/test/axe'
import { createTestClient } from '@/test/queryWrapper'
import { CrashToasts } from './CrashToasts'
import { EventStreamTestProvider } from './EventStreamTestProvider'
import { createFakeEventStream } from './testing'
import type { DockerEvent } from './types'

function setup() {
  const stream = createFakeEventStream()
  const view = render(
    <QueryClientProvider client={createTestClient()}>
      <EventStreamTestProvider client={stream}>
        <MemoryRouter>
          <ToastProvider>
            <CrashToasts />
            <Toaster />
          </ToastProvider>
        </MemoryRouter>
      </EventStreamTestProvider>
    </QueryClientProvider>,
  )
  return { stream, ...view }
}

const id = (n: number) => String(n).padStart(64, '0')
const ev = (action: string, n = 1, over: Partial<DockerEvent> = {}): DockerEvent => ({
  profile: 'dev',
  type: 'container',
  action,
  id: id(n),
  name: `web${n}`,
  ...over,
})
type Stream = ReturnType<typeof setup>['stream']
const emit = (s: Stream, e: DockerEvent) => act(() => s.emit('docker.event', e))
const toasts = () => screen.queryAllByRole('alert')

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  vi.setSystemTime(new Date('2026-01-01T00:00:00Z'))
})
afterEach(() => vi.useRealTimers())

describe('crash toasts', () => {
  it('toasts a non-zero die that nothing announced, with a link to the profile', async () => {
    const { stream, container } = setup()
    emit(stream, ev('die', 1, { exitCode: 3 }))
    expect(await screen.findByText('web1 stopped with exit code 3')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'View containers' })).toHaveAttribute('href', '/profiles/dev')
    await expectNoA11yViolations(container)
  })

  it('does not toast an exit code of 0, a missing code or other actions', () => {
    const { stream } = setup()
    emit(stream, ev('die', 1, { exitCode: 0 }))
    emit(stream, ev('die', 2))
    emit(stream, ev('start', 3))
    emit(stream, ev('destroy', 4, { exitCode: 1 }))
    emit(stream, { profile: 'dev', type: 'image', action: 'die', exitCode: 1 })
    expect(toasts()).toHaveLength(0)
  })

  it.each(['kill', 'stop'])('does not toast a die after a %s within 15 s (our own Stop)', (action) => {
    const { stream } = setup()
    emit(stream, ev(action))
    act(() => void vi.advanceTimersByTime(14_000))
    emit(stream, ev('die', 1, { exitCode: 137 }))
    expect(toasts()).toHaveLength(0)
  })

  it('toasts a die when the kill is older than 15 s', async () => {
    const { stream } = setup()
    emit(stream, ev('kill'))
    act(() => void vi.advanceTimersByTime(16_000))
    emit(stream, ev('die', 1, { exitCode: 137 }))
    expect(await screen.findByText('web1 stopped with exit code 137')).toBeInTheDocument()
  })

  it('a kill of another container does not excuse the die', async () => {
    const { stream } = setup()
    emit(stream, ev('kill', 2))
    emit(stream, ev('die', 1, { exitCode: 1 }))
    expect(await screen.findByText('web1 stopped with exit code 1')).toBeInTheDocument()
  })

  it('toasts an out of memory kill', async () => {
    const { stream } = setup()
    emit(stream, ev('oom'))
    expect(await screen.findByText('web1 was killed: out of memory')).toBeInTheDocument()
  })

  it('shows one toast per container within 30 s, again after', async () => {
    const { stream } = setup()
    emit(stream, ev('oom'))
    emit(stream, ev('die', 1, { exitCode: 137 }))
    emit(stream, ev('die', 1, { exitCode: 137 }))
    expect(toasts()).toHaveLength(1)
    act(() => void vi.advanceTimersByTime(31_000))
    emit(stream, ev('die', 1, { exitCode: 2 }))
    expect(await screen.findByText('web1 stopped with exit code 2')).toBeInTheDocument()
  })

  it('caps at 3 toasts per 10 s, then one summary', async () => {
    const { stream } = setup()
    for (let n = 1; n <= 6; n++) emit(stream, ev('die', n, { exitCode: 1 }))
    expect(screen.getByText('web1 stopped with exit code 1')).toBeInTheDocument()
    expect(screen.getByText('web3 stopped with exit code 1')).toBeInTheDocument()
    expect(screen.queryByText('web4 stopped with exit code 1')).toBeNull()
    // Three toasts fill the stack, so the one summary waits in the queue until a slot frees up.
    expect(screen.queryByText('More containers stopped unexpectedly')).toBeNull()
    fireEvent.click(screen.getAllByRole('button', { name: 'Dismiss notification' })[0])
    expect(await screen.findAllByText('More containers stopped unexpectedly')).toHaveLength(1)
    // The window slides: after 10 s a new crash toasts again.
    for (let i = 0; i < 4; i++) {
      const b = screen.queryAllByRole('button', { name: 'Dismiss notification' })[0]
      if (b) fireEvent.click(b)
    }
    act(() => void vi.advanceTimersByTime(11_000))
    emit(stream, ev('die', 7, { exitCode: 1 }))
    expect(await screen.findByText('web7 stopped with exit code 1')).toBeInTheDocument()
  })

  it('renders a name as text and falls back to the id when it is missing', async () => {
    const { stream } = setup()
    emit(stream, ev('die', 1, { exitCode: 1, name: '<b>x</b>' }))
    expect(await screen.findByText('<b>x</b> stopped with exit code 1')).toBeInTheDocument()
    emit(stream, ev('die', 2, { exitCode: 1, name: undefined }))
    expect(await screen.findByText('Container 000000000000 stopped with exit code 1')).toBeInTheDocument()
  })
})
