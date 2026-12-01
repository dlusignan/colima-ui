import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { expectNoA11yViolations } from '@/test/axe'
import { MenuButton, type MenuItem } from './MenuButton'

function setup(over: Partial<{ items: MenuItem[]; busy: boolean }> = {}) {
  const spies = { inspect: vi.fn(), stop: vi.fn(), start: vi.fn(), remove: vi.fn() }
  const items: MenuItem[] = over.items ?? [
    { id: 'inspect', label: 'Inspect', onSelect: spies.inspect },
    { id: 'stop', label: 'Stop', onSelect: spies.stop },
    { id: 'start', label: 'Start', onSelect: spies.start, disabledReason: 'Not now.' },
    { id: 'remove', label: 'Remove', onSelect: spies.remove, destructive: true, separatorBefore: true },
  ]
  const user = userEvent.setup()
  const view = render(
    <div>
      <MenuButton label="Actions" ariaLabel="Actions for one" items={items} busy={over.busy} />
      <MenuButton label="Actions" ariaLabel="Actions for two" items={[{ id: 'x', label: 'Other', onSelect: () => {} }]} />
      <button>after</button>
    </div>,
  )
  return { user, spies, button: screen.getByRole('button', { name: 'Actions for one' }), ...view }
}

const items = () => screen.getAllByRole('menuitem')

describe('MenuButton', () => {
  it('has the menu button attributes and opens with Enter, Space and ArrowDown on the first item', async () => {
    const { user, button } = setup()
    expect(button).toHaveAttribute('aria-haspopup', 'menu')
    expect(button).toHaveAttribute('aria-expanded', 'false')
    for (const key of ['{Enter}', ' ', '{ArrowDown}']) {
      button.focus()
      await user.keyboard(key)
      expect(screen.getByRole('menu')).toBeInTheDocument()
      expect(button).toHaveAttribute('aria-expanded', 'true')
      expect(button).toHaveAttribute('aria-controls', screen.getByRole('menu').id)
      expect(items()[0]).toHaveFocus()
      await user.keyboard('{Escape}')
      expect(screen.queryByRole('menu')).not.toBeInTheDocument()
    }
  })

  it('opens on the last item with ArrowUp', async () => {
    const { user, button } = setup()
    button.focus()
    await user.keyboard('{ArrowUp}')
    expect(items()[3]).toHaveFocus()
  })

  it('moves with arrows (wrapping), Home and End', async () => {
    const { user, button } = setup()
    button.focus()
    await user.keyboard('{ArrowDown}{ArrowDown}')
    expect(items()[1]).toHaveFocus()
    await user.keyboard('{End}')
    expect(items()[3]).toHaveFocus()
    await user.keyboard('{ArrowDown}')
    expect(items()[0]).toHaveFocus()
    await user.keyboard('{ArrowUp}')
    expect(items()[3]).toHaveFocus()
    await user.keyboard('{Home}')
    expect(items()[0]).toHaveFocus()
  })

  it('jumps to a matching item by typing a letter', async () => {
    const { user, button } = setup()
    button.focus()
    await user.keyboard('{ArrowDown}r')
    expect(screen.getByRole('menuitem', { name: 'Remove' })).toHaveFocus()
    await user.keyboard('{Escape}{ArrowDown}s')
    expect(screen.getByRole('menuitem', { name: 'Stop' })).toHaveFocus()
  })

  it('closes with Escape and returns focus to the button', async () => {
    const { user, button } = setup()
    button.focus()
    await user.keyboard('{Enter}{Escape}')
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
    expect(button).toHaveFocus()
  })

  it('closes with Tab and returns focus to the button', async () => {
    const { user, button } = setup()
    button.focus()
    await user.keyboard('{Enter}{Tab}')
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
    expect(button).toHaveFocus()
  })

  it('closes on a click outside', async () => {
    const { user, button } = setup()
    await user.click(button)
    expect(screen.getByRole('menu')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'after' }))
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
  })

  it('keeps only one menu open at a time', async () => {
    const { user, button } = setup()
    await user.click(button)
    await user.click(screen.getByRole('button', { name: 'Actions for two' }))
    expect(screen.getAllByRole('menu')).toHaveLength(1)
    expect(screen.getByRole('menuitem', { name: 'Other' })).toBeInTheDocument()
    expect(button).toHaveAttribute('aria-expanded', 'false')
  })

  it('selecting an item closes the menu, returns focus and runs it once', async () => {
    const { user, spies, button } = setup()
    await user.click(button)
    await user.click(screen.getByRole('menuitem', { name: 'Stop' }))
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
    expect(button).toHaveFocus()
    expect(spies.stop).toHaveBeenCalledTimes(1)
  })

  it('runs a focused item with Enter', async () => {
    const { user, spies, button } = setup()
    button.focus()
    await user.keyboard('{ArrowDown}{ArrowDown}{Enter}')
    expect(spies.stop).toHaveBeenCalledTimes(1)
  })

  it('keeps a disabled item focusable, shows its reason and does not run it', async () => {
    const { user, spies, button } = setup()
    await user.click(button)
    const item = screen.getByRole('menuitem', { name: /^Start/ })
    expect(item).toHaveAttribute('aria-disabled', 'true')
    expect(item).toHaveAccessibleDescription('Not now.')
    expect(item).not.toHaveTextContent('Not now.')
    item.focus()
    expect(item).toHaveFocus()
    await user.click(item)
    expect(spies.start).not.toHaveBeenCalled()
    expect(screen.getByRole('menu')).toBeInTheDocument()
  })

  it('draws a divider before Remove and styles it destructive', async () => {
    const { user, button } = setup()
    await user.click(button)
    expect(screen.getByRole('separator')).toBeInTheDocument()
    expect(screen.getByRole('menuitem', { name: 'Remove' }).className).toContain('text-destructive')
  })

  it('shows Working... and disables the button while busy', () => {
    const { button } = setup({ busy: true })
    expect(button).toHaveTextContent('Working...')
    expect(button).toHaveAttribute('aria-disabled', 'true')
  })

  it('passes axe closed and open', async () => {
    const { user, button, container } = setup()
    await expectNoA11yViolations(container)
    await user.click(button)
    await expectNoA11yViolations(screen.getByRole('menu'))
    await expectNoA11yViolations(container)
  })
})
