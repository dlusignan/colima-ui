import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { cn } from '@/lib/utils'

const HOVER_DELAY_MS = 300
const GAP = 6

/**
 * Wraps a button and shows `hint` (why it is disabled) on hover after a short delay and at once on
 * keyboard focus. Escape, blur and mouse leave hide it. The hint renders in a portal with fixed
 * positioning, so a scroll wrapper never clips it and it never moves layout. While `hint` is set, a
 * visually hidden element holds the same text and the child receives its id to use as
 * `aria-describedby`; with no hint there is no hint, no hidden text and no id.
 */
export function HintTooltip({
  hint,
  children,
  className,
}: {
  hint?: string
  /** Renders the button; put `describedBy` on it as `aria-describedby`. */
  children: (describedBy: string | undefined) => ReactNode
  /** Classes of the wrapper, for example `w-full` inside a menu. */
  className?: string
}) {
  const id = useId()
  const wrapper = useRef<HTMLSpanElement>(null)
  const tip = useRef<HTMLSpanElement>(null)
  const timer = useRef(0)
  const [shown, setShown] = useState(false)
  const [pos, setPos] = useState<{ top: number; left: number } | null>(null)
  const visible = shown && Boolean(hint)

  const hide = useCallback(() => {
    window.clearTimeout(timer.current)
    setShown(false)
  }, [])

  useEffect(() => () => window.clearTimeout(timer.current), [])

  useEffect(() => {
    if (!visible) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') hide()
    }
    document.addEventListener('keydown', onKey, true)
    return () => document.removeEventListener('keydown', onKey, true)
  }, [visible, hide])

  // Place the hint above the wrapper, below when there is no room, kept inside the viewport.
  useLayoutEffect(() => {
    if (!visible || !wrapper.current || !tip.current) {
      setPos(null)
      return
    }
    const a = wrapper.current.getBoundingClientRect()
    const t = tip.current.getBoundingClientRect()
    const above = a.top - t.height - GAP
    const top = above >= 0 ? above : a.bottom + GAP
    const left = Math.max(4, Math.min(a.left + a.width / 2 - t.width / 2, window.innerWidth - t.width - 4))
    setPos({ top, left })
  }, [visible, hint])

  return (
    <span
      ref={wrapper}
      className={cn('inline-flex', className)}
      onMouseEnter={() => {
        window.clearTimeout(timer.current)
        timer.current = window.setTimeout(() => setShown(true), HOVER_DELAY_MS)
      }}
      onMouseLeave={hide}
      onFocus={() => {
        window.clearTimeout(timer.current)
        setShown(true)
      }}
      onBlur={hide}
    >
      {children(hint ? id : undefined)}
      {hint && (
        <span id={id} className="sr-only">
          {hint}
        </span>
      )}
      {visible &&
        createPortal(
          <span
            ref={tip}
            role="tooltip"
            style={{ position: 'fixed', top: pos?.top ?? 0, left: pos?.left ?? 0, visibility: pos ? 'visible' : 'hidden' }}
            className="pointer-events-none z-[70] max-w-64 rounded-md bg-popover px-2 py-1 text-xs text-popover-foreground shadow-md ring-1 ring-foreground/10"
          >
            {hint}
          </span>,
          document.body,
        )}
    </span>
  )
}
