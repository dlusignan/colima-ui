import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { Button } from './button'

describe('Button disabled look', () => {
  it.each(['default', 'outline', 'destructive', 'secondary', 'ghost', 'link'] as const)(
    'a disabled %s button carries the inactive classes, for both disabled and aria-disabled',
    (variant) => {
      render(
        <Button variant={variant} disabled focusableWhenDisabled>
          Go
        </Button>,
      )
      const cls = screen.getByRole('button', { name: 'Go' }).className
      for (const state of ['disabled', 'aria-disabled']) {
        expect(cls).toContain(`${state}:opacity-50`)
        expect(cls).toContain(`${state}:cursor-not-allowed`)
        expect(cls).toContain(`${state}:bg-muted`)
        expect(cls).toContain(`${state}:text-muted-foreground`)
        expect(cls).toContain(`${state}:hover:bg-muted`)
        expect(cls).toContain(`${state}:active:translate-y-0`)
        expect(cls).toContain(`dark:${state}:bg-muted`)
      }
      expect(cls).not.toContain('disabled:pointer-events-none')
      expect(screen.getByRole('button', { name: 'Go' })).toHaveAttribute('aria-disabled', 'true')
    },
  )
})
