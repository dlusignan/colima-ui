import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { RowActions } from './RowActions'
import { SectionToolbar } from './SectionToolbar'
import { expectNoA11yViolations } from '@/test/axe'
import { chooseRowAction, menuItem, openRowMenu } from '@/test/rowMenu'

describe('RowActions', () => {
  it('names the button after the object and runs an action from the keyboard', async () => {
    const onInspect = vi.fn()
    const user = userEvent.setup()
    render(<RowActions object="synthetic-data" actions={[{ id: 'inspect', label: 'Inspect', onSelect: onInspect }]} />)
    await user.tab()
    const button = screen.getByRole('button', { name: 'Actions for synthetic-data' })
    expect(button).toHaveFocus()
    await user.keyboard('{Enter}')
    expect(screen.getByRole('menuitem', { name: 'Inspect' })).toHaveFocus()
    await user.keyboard('{Enter}')
    expect(onInspect).toHaveBeenCalledTimes(1)
    expect(button).toHaveFocus()
  })

  it('opens with ArrowDown, moves with arrows, closes with Escape and returns focus', async () => {
    const user = userEvent.setup()
    render(
      <RowActions
        object="x"
        actions={[
          { id: 'a', label: 'Alpha', onSelect: vi.fn() },
          { id: 'b', label: 'Beta', onSelect: vi.fn() },
        ]}
      />,
    )
    const button = screen.getByRole('button', { name: 'Actions for x' })
    button.focus()
    await user.keyboard('{ArrowDown}')
    expect(screen.getByRole('menuitem', { name: 'Alpha' })).toHaveFocus()
    await user.keyboard('{ArrowDown}')
    expect(screen.getByRole('menuitem', { name: 'Beta' })).toHaveFocus()
    await user.keyboard('{Escape}')
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
    expect(button).toHaveFocus()
  })

  it('keeps a disabled action inert with a visible reason and passes axe with the menu open', async () => {
    const onSelect = vi.fn()
    const user = userEvent.setup()
    render(
      <RowActions
        object="synthetic-data"
        actions={[
          {
            id: 'remove',
            label: 'Remove',
            onSelect,
            disabledReason: 'In use by 2 containers.',
            confirm: { title: 'Remove synthetic-data?', description: 'Gone for good.', confirmLabel: 'Remove', destructive: true },
          },
        ]}
      />,
    )
    const menu = await openRowMenu(user, 'synthetic-data')
    const item = menuItem(menu, 'Remove')
    expect(item).toHaveAttribute('aria-disabled', 'true')
    expect(item).toHaveAccessibleDescription('In use by 2 containers.')
    expect(item).not.toHaveTextContent('In use by 2 containers.')
    await user.click(item)
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(onSelect).not.toHaveBeenCalled()
    await expectNoA11yViolations(menu)
  })

  it('puts a destructive action last, after a divider, in destructive style', async () => {
    const user = userEvent.setup()
    render(
      <RowActions
        object="x"
        actions={[
          { id: 'remove', label: 'Remove', onSelect: vi.fn() },
          { id: 'inspect', label: 'Inspect', onSelect: vi.fn() },
        ]}
      />,
    )
    const menu = await openRowMenu(user, 'x')
    const items = within(menu).getAllByRole('menuitem')
    expect(items.map((i) => i.textContent)).toEqual(['Inspect', 'Remove'])
    expect(items[1]).toHaveClass('text-destructive')
    expect(within(menu).getByRole('separator')).toBeInTheDocument()
  })

  it('confirms before running a destructive action and returns focus to the button', async () => {
    const onSelect = vi.fn()
    const user = userEvent.setup()
    render(
      <RowActions
        object="synthetic-data"
        actions={[
          {
            id: 'remove',
            label: 'Remove',
            onSelect,
            confirm: { title: 'Remove synthetic-data?', description: 'Gone for good.', confirmLabel: 'Remove volume', destructive: true },
          },
        ]}
      />,
    )
    await chooseRowAction(user, 'synthetic-data', 'Remove')
    expect(onSelect).not.toHaveBeenCalled()
    await user.click(await screen.findByRole('button', { name: 'Remove volume' }))
    expect(onSelect).toHaveBeenCalledTimes(1)
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    await waitFor(() => expect(screen.getByRole('button', { name: 'Actions for synthetic-data' })).toHaveFocus())
  })

  it('shows Working... and disables the button while an action is pending', () => {
    render(<RowActions object="synthetic-data" actions={[{ id: 'a', label: 'Remove', onSelect: vi.fn(), pending: true }]} />)
    const button = screen.getByRole('button', { name: 'Actions for synthetic-data' })
    expect(button).toHaveAttribute('aria-disabled', 'true')
    expect(button).toHaveTextContent('Working...')
  })

  it('renders nothing without actions', () => {
    const { container } = render(<RowActions object="x" actions={[]} />)
    expect(container).toBeEmptyDOMElement()
  })
})

describe('SectionToolbar', () => {
  it('renders nothing without actions', () => {
    const { container } = render(<SectionToolbar label="Volume actions" actions={[]} />)
    expect(container).toBeEmptyDOMElement()
  })

  it('runs actions and passes axe', async () => {
    const onCreate = vi.fn()
    const user = userEvent.setup()
    const { container } = render(
      <SectionToolbar label="Volume actions" actions={[{ id: 'create', label: 'Create volume', onSelect: onCreate }]} />,
    )
    await user.click(screen.getByRole('button', { name: 'Create volume' }))
    expect(onCreate).toHaveBeenCalledTimes(1)
    await expectNoA11yViolations(container)
  })

  it('shows one shared reason and disables every action when the profile is not running', async () => {
    const onCreate = vi.fn()
    const user = userEvent.setup()
    render(
      <SectionToolbar
        label="Volume actions"
        disabledReason="Start the profile to use these actions."
        actions={[
          { id: 'create', label: 'Create volume', onSelect: onCreate },
          { id: 'prune', label: 'Prune volumes', onSelect: vi.fn() },
        ]}
      />,
    )
    expect(screen.queryByText('Start the profile to use these actions.', { selector: ':not(.sr-only)' })).toBeNull()
    for (const name of ['Create volume', 'Prune volumes']) {
      const b = screen.getByRole('button', { name })
      expect(b).toHaveAttribute('aria-disabled', 'true')
      expect(b).toHaveAccessibleDescription('Start the profile to use these actions.')
    }
    await user.click(screen.getByRole('button', { name: 'Create volume' }))
    expect(onCreate).not.toHaveBeenCalled()
  })
})

describe('disabled reason hints', () => {
  const actions = [
    { id: 'off', label: 'Off', onSelect: vi.fn(), disabledReason: 'Nothing to do' },
    { id: 'on', label: 'On', onSelect: vi.fn() },
  ]

  it('shows the reason as a hint on focus and hover, never as visible text, and only while disabled', () => {
    vi.useFakeTimers()
    try {
      render(<SectionToolbar label="Actions" actions={actions} />)
      const off = screen.getByRole('button', { name: 'Off' })
      const on = screen.getByRole('button', { name: 'On' })
      expect(on).not.toHaveAttribute('aria-describedby')
      expect(screen.queryByText('Nothing to do', { selector: ':not(.sr-only)' })).toBeNull()
      expect(screen.queryByRole('tooltip')).toBeNull()
      act(() => off.focus())
      expect(screen.getByRole('tooltip')).toHaveTextContent('Nothing to do')
      act(() => off.blur())
      fireEvent.mouseEnter(off.parentElement as HTMLElement)
      act(() => void vi.advanceTimersByTime(300))
      expect(screen.getByRole('tooltip')).toHaveTextContent('Nothing to do')
      fireEvent.mouseLeave(off.parentElement as HTMLElement)
      act(() => on.focus())
      expect(screen.queryByRole('tooltip')).toBeNull()
      expect(document.querySelectorAll('.sr-only')).toHaveLength(1)
    } finally {
      vi.useRealTimers()
    }
  })

  it('lets the shared reason win over an action reason', () => {
    render(<SectionToolbar label="Actions" disabledReason="Start the profile." actions={actions} />)
    expect(screen.getByRole('button', { name: 'Off' })).toHaveAccessibleDescription('Start the profile.')
    expect(screen.getByRole('button', { name: 'On' })).toHaveAccessibleDescription('Start the profile.')
  })

  it('shows a disabled menu item reason as a hint on focus, not in the menu text', async () => {
    const user = userEvent.setup()
    render(<RowActions object="x" actions={[actions[0]]} />)
    const menu = await openRowMenu(user, 'x')
    const item = menuItem(menu, 'Off')
    expect(item).toHaveFocus()
    expect(screen.getByRole('tooltip')).toHaveTextContent('Nothing to do')
    expect(item.textContent).toBe('Off')
  })
})
