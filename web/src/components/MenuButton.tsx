import { useCallback, useEffect, useId, useImperativeHandle, useLayoutEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type Ref } from 'react'
import { createPortal } from 'react-dom'
import { ChevronDown } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { HintTooltip } from '@/components/HintTooltip'
import { cn } from '@/lib/utils'
import { placeMenu, typeAheadIndex, type MenuPlacement } from './menuPlacement'

/** One entry of a MenuButton. */
export interface MenuItem {
  /** Stable key. */
  id: string
  label: string
  onSelect: () => void
  /** Makes the item inert and shows this text as a hint on hover and focus, never as visible text. It stays focusable so the reason can be read. */
  disabledReason?: string
  /** Destructive styling. */
  destructive?: boolean
  /** Draws a divider above the item. */
  separatorBefore?: boolean
}

// Only one menu is open at a time: opening a menu closes the one that is open.
let closeOpenMenu: (() => void) | null = null

/**
 * A button that opens a menu, following the WAI-ARIA menu button pattern. The menu is rendered in a
 * portal with fixed positioning, so a table's scroll wrapper never clips it, and flips above the button
 * when there is no room below. Selecting an item closes the menu, returns focus to the button, then runs
 * the item.
 */
export function MenuButton({
  label,
  ariaLabel,
  items,
  busy = false,
  busyLabel = 'Working...',
  buttonRef,
  className,
}: {
  /** Visible text of the button. */
  label: string
  /** Accessible name; it should start with the visible label. */
  ariaLabel?: string
  items: MenuItem[]
  /** True while something runs: the button shows `busyLabel` and is disabled. */
  busy?: boolean
  busyLabel?: string
  /** Receives the button element, so a caller can return focus to it. */
  buttonRef?: Ref<HTMLButtonElement>
  className?: string
}) {
  const [open, setOpen] = useState(false)
  const [initial, setInitial] = useState<'first' | 'last'>('first')
  const [placement, setPlacement] = useState<MenuPlacement | null>(null)
  const menuId = useId()
  const button = useRef<HTMLButtonElement | null>(null)
  const menu = useRef<HTMLDivElement>(null)
  const itemRefs = useRef<(HTMLButtonElement | null)[]>([])
  const typed = useRef({ text: '', timer: 0 })

  useImperativeHandle(buttonRef, () => button.current as HTMLButtonElement)

  const closeSelf = useCallback(() => setOpen(false), [])
  const close = useCallback((returnFocus: boolean) => {
    setOpen(false)
    if (closeOpenMenu === closeSelf) closeOpenMenu = null
    if (returnFocus) button.current?.focus()
  }, [closeSelf])

  const openMenu = (from: 'first' | 'last') => {
    if (closeOpenMenu && closeOpenMenu !== closeSelf) closeOpenMenu()
    closeOpenMenu = closeSelf
    setInitial(from)
    typed.current.text = ''
    setPlacement(null)
    setOpen(true)
  }

  // Place the menu once it is measured, then focus the first or last item.
  useLayoutEffect(() => {
    if (!open || !button.current || !menu.current) return
    const a = button.current.getBoundingClientRect()
    const m = menu.current.getBoundingClientRect()
    setPlacement(
      placeMenu({
        anchor: { top: a.top, left: a.left, width: a.width, height: a.height },
        menu: { width: m.width, height: m.height },
        viewport: { width: window.innerWidth, height: window.innerHeight },
      }),
    )
    const last = items.length - 1
    itemRefs.current[initial === 'last' ? last : 0]?.focus()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])

  // A click outside, a scroll or a resize closes the menu.
  useEffect(() => {
    if (!open) return
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as Node
      if (menu.current?.contains(target) || button.current?.contains(target)) return
      close(false)
    }
    const onMove = (e: Event) => {
      if (e.target instanceof Node && menu.current?.contains(e.target)) return
      close(false)
    }
    document.addEventListener('pointerdown', onPointerDown, true)
    window.addEventListener('scroll', onMove, true)
    window.addEventListener('resize', onMove)
    return () => {
      document.removeEventListener('pointerdown', onPointerDown, true)
      window.removeEventListener('scroll', onMove, true)
      window.removeEventListener('resize', onMove)
    }
  }, [open, close])

  useEffect(
    () => () => {
      window.clearTimeout(typed.current.timer)
      if (closeOpenMenu === closeSelf) closeOpenMenu = null
    },
    [closeSelf],
  )

  const focusItem = (index: number) => itemRefs.current[(index + items.length) % items.length]?.focus()
  const current = () => itemRefs.current.findIndex((el) => el === document.activeElement)

  const onButtonKeyDown = (e: ReactKeyboardEvent) => {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      openMenu('first')
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      openMenu('last')
    }
  }

  const select = (item: MenuItem) => {
    if (item.disabledReason) return
    close(true)
    item.onSelect()
  }

  const onMenuKeyDown = (e: ReactKeyboardEvent) => {
    switch (e.key) {
      case 'ArrowDown':
        e.preventDefault()
        focusItem(current() + 1)
        return
      case 'ArrowUp':
        e.preventDefault()
        focusItem(current() - 1)
        return
      case 'Home':
        e.preventDefault()
        focusItem(0)
        return
      case 'End':
        e.preventDefault()
        focusItem(items.length - 1)
        return
      case 'Escape':
        e.preventDefault()
        e.stopPropagation()
        close(true)
        return
      case 'Tab':
        e.preventDefault()
        close(true)
        return
    }
    if (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey && e.key !== ' ') {
      const t = typed.current
      window.clearTimeout(t.timer)
      t.text += e.key
      t.timer = window.setTimeout(() => (t.text = ''), 600)
      const index = typeAheadIndex(
        items.map((i) => i.label),
        t.text,
        current(),
      )
      if (index >= 0) focusItem(index)
    }
  }

  return (
    <>
      <Button
        ref={button}
        type="button"
        variant="outline"
        size="xs"
        className={className}
        aria-label={ariaLabel}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={menuId}
        disabled={busy}
        focusableWhenDisabled
        onClick={() => (open ? close(false) : openMenu('first'))}
        onKeyDown={onButtonKeyDown}
      >
        {busy ? busyLabel : label}
        <ChevronDown aria-hidden="true" />
      </Button>
      {open &&
        createPortal(
          <div
            ref={menu}
            id={menuId}
            role="menu"
            aria-label={ariaLabel ?? label}
            onKeyDown={onMenuKeyDown}
            style={{ position: 'fixed', top: placement?.top ?? 0, left: placement?.left ?? 0, visibility: placement ? 'visible' : 'hidden' }}
            data-side={placement?.side}
            className="z-50 min-w-40 rounded-lg bg-popover p-1 text-popover-foreground shadow-md ring-1 ring-foreground/10"
          >
            {items.map((item, index) => {
              return (
                <div key={item.id} role="none">
                  {item.separatorBefore && <div role="separator" className="-mx-1 my-1 h-px bg-border" />}
                  <HintTooltip hint={item.disabledReason} className="flex w-full">
                    {(describedBy) => (
                      <button
                        ref={(el) => {
                          itemRefs.current[index] = el
                        }}
                        type="button"
                        role="menuitem"
                        tabIndex={-1}
                        aria-disabled={item.disabledReason ? true : undefined}
                        aria-describedby={describedBy}
                        onClick={() => select(item)}
                        className={cn(
                          'flex w-full items-start rounded-md px-2 py-1.5 text-left text-sm outline-none focus:bg-muted focus:text-foreground',
                          item.destructive && 'text-destructive focus:bg-destructive/10 focus:text-destructive',
                          item.disabledReason && 'cursor-not-allowed opacity-70',
                        )}
                      >
                        {item.label}
                      </button>
                    )}
                  </HintTooltip>
                </div>
              )
            })}
          </div>,
          document.body,
        )}
    </>
  )
}
