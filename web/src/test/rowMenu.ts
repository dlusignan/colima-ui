import { expect } from 'vitest'
import { screen, within } from '@testing-library/react'
import type { UserEvent } from '@testing-library/user-event'

/** Opens the `Actions for <object>` menu of a table row. */
export async function openRowMenu(user: UserEvent, object: string) {
  await user.click(await screen.findByRole('button', { name: `Actions for ${object}` }))
  return screen.findByRole('menu', { name: `Actions for ${object}` })
}

/** The menu item whose name starts with `label`. */
export function menuItem(menu: HTMLElement, label: string) {
  return within(menu).getByRole('menuitem', { name: new RegExp(`^${label}`) })
}

/** Opens the row menu and picks one action. */
export async function chooseRowAction(user: UserEvent, object: string, label: string) {
  const menu = await openRowMenu(user, object)
  await user.click(menuItem(menu, label))
}

/** Opens the row menu, checks the action is inert with its reason as a hidden description (never visible text), activates it, and closes the menu. */
export async function expectRowActionDisabled(user: UserEvent, object: string, label: string, reason: string) {
  const menu = await openRowMenu(user, object)
  const item = menuItem(menu, label)
  expect(item).toHaveAttribute('aria-disabled', 'true')
  expect(item).toHaveAccessibleDescription(reason)
  expect(item).not.toHaveTextContent(reason)
  await user.click(item)
  await user.keyboard('{Escape}')
}
