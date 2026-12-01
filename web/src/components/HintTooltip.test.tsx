import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import axe from 'axe-core'
import { expectNoA11yViolations } from '@/test/axe'
import { Button } from '@/components/ui/button'
import { HintTooltip } from './HintTooltip'

function setup(hint?: string) {
  render(
    <main style={{ overflow: 'auto' }} data-testid="scroll">
      <HintTooltip hint={hint}>
        {(describedBy) => (
          <Button aria-describedby={describedBy} disabled={Boolean(hint)} focusableWhenDisabled>
            Go
          </Button>
        )}
      </HintTooltip>
    </main>,
  )
  return screen.getByRole('button', { name: 'Go' })
}

describe('HintTooltip', () => {
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  it('shows the hint after the hover delay and hides it on mouse leave', () => {
    const button = setup('Nothing to do')
    fireEvent.mouseEnter(button.parentElement as HTMLElement)
    expect(screen.queryByRole('tooltip')).toBeNull()
    act(() => void vi.advanceTimersByTime(299))
    expect(screen.queryByRole('tooltip')).toBeNull()
    act(() => void vi.advanceTimersByTime(1))
    expect(screen.getByRole('tooltip')).toHaveTextContent('Nothing to do')
    fireEvent.mouseLeave(button.parentElement as HTMLElement)
    expect(screen.queryByRole('tooltip')).toBeNull()
  })

  it('cancels a pending hover when the mouse leaves early', () => {
    const button = setup('Nothing to do')
    fireEvent.mouseEnter(button.parentElement as HTMLElement)
    fireEvent.mouseLeave(button.parentElement as HTMLElement)
    act(() => void vi.advanceTimersByTime(500))
    expect(screen.queryByRole('tooltip')).toBeNull()
  })

  it('shows at once on focus and hides on blur and Escape', () => {
    const button = setup('Nothing to do')
    act(() => button.focus())
    expect(screen.getByRole('tooltip')).toHaveTextContent('Nothing to do')
    act(() => button.blur())
    expect(screen.queryByRole('tooltip')).toBeNull()
    act(() => button.focus())
    expect(screen.getByRole('tooltip')).toBeInTheDocument()
    fireEvent.keyDown(document, { key: 'Escape' })
    expect(screen.queryByRole('tooltip')).toBeNull()
  })

  it('renders in a portal with fixed position, outside the scroll wrapper', () => {
    const button = setup('Nothing to do')
    act(() => button.focus())
    const tip = screen.getByRole('tooltip')
    expect(screen.getByTestId('scroll').contains(tip)).toBe(false)
    expect(tip.style.position).toBe('fixed')
  })

  it('describes the button through a visually hidden element while disabled', () => {
    const button = setup('Nothing to do')
    const id = button.getAttribute('aria-describedby') as string
    const hidden = document.getElementById(id) as HTMLElement
    expect(hidden).toHaveClass('sr-only')
    expect(hidden).toHaveTextContent('Nothing to do')
  })

  it('has no description, hint or hidden text when there is no hint', () => {
    const button = setup(undefined)
    expect(button).not.toHaveAttribute('aria-describedby')
    fireEvent.mouseEnter(button.parentElement as HTMLElement)
    act(() => void vi.advanceTimersByTime(1000))
    act(() => button.focus())
    expect(screen.queryByRole('tooltip')).toBeNull()
    expect(document.querySelector('.sr-only')).toBeNull()
  })

  it('passes axe with the hint visible', async () => {
    vi.useRealTimers()
    const button = setup('Nothing to do')
    act(() => button.focus())
    expect(screen.getByRole('tooltip')).toBeInTheDocument()
    // The hint is portalled outside the landmark, so check the page content and the whole body without the region rule.
    await expectNoA11yViolations(screen.getByTestId('scroll'))
    const results = await axe.run(document.body, { rules: { 'color-contrast': { enabled: false }, region: { enabled: false } } })
    expect(results.violations).toEqual([])
  })
})
