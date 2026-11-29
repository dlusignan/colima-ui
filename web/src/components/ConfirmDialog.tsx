import { useId, useRef, useState, type ReactElement, type ReactNode } from 'react'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from '@/components/ui/alert-dialog'
import { Input } from '@/components/ui/input'
import { ItemList } from '@/components/ItemList'

/** The wording and options of a confirm dialog, without the wiring. */
export type ConfirmDialogCopy = Pick<
  ConfirmDialogProps,
  'title' | 'description' | 'confirmLabel' | 'cancelLabel' | 'destructive' | 'items' | 'emptyMessage' | 'note' | 'requireText'
>

interface ConfirmDialogProps {
  /** The element that opens the dialog; focus returns to it on close. */
  trigger?: ReactElement
  /** Controlled mode, for callers without a trigger (the command palette). */
  open?: boolean
  onOpenChange?: (open: boolean) => void
  title: string
  description: string
  confirmLabel: string
  cancelLabel?: string
  destructive?: boolean
  /** What the action touches, listed under the description (names, not counts). */
  items?: string[]
  /** Shown instead of the list when `items` is empty; the confirm button is then disabled. */
  emptyMessage?: string
  /** Small print under the list (a snapshot notice). */
  note?: string
  /**
   * Type-to-confirm: the confirm button stays disabled until the input holds
   * exactly this text (case and spacing count). The input clears on close.
   */
  requireText?: string
  /** Extra content between the description and the type-to-confirm field (an option checkbox). */
  children?: ReactNode
  onConfirm: () => void
}

/**
 * Cancel is the default focus, Escape cancels, confirming closes the dialog.
 * `items` lists affected objects and `requireText` adds type-the-name
 * confirmation; both are optional and the plain form is unchanged.
 */
export function ConfirmDialog({
  trigger,
  open: openProp,
  onOpenChange,
  title,
  description,
  confirmLabel,
  cancelLabel = 'Cancel',
  destructive = false,
  items,
  emptyMessage,
  note,
  requireText,
  children,
  onConfirm,
}: ConfirmDialogProps) {
  const [inner, setInner] = useState(false)
  const [typed, setTyped] = useState('')
  const inputId = useId()
  const cancelRef = useRef<HTMLButtonElement>(null)
  const open = openProp ?? inner
  const setOpen = (next: boolean) => {
    if (openProp === undefined) setInner(next)
    if (!next) setTyped('')
    onOpenChange?.(next)
  }
  return (
    <AlertDialog open={open} onOpenChange={setOpen}>
      {trigger && <AlertDialogTrigger render={trigger} />}
      <AlertDialogContent initialFocus={cancelRef}>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>{description}</AlertDialogDescription>
        </AlertDialogHeader>
        {items && items.length > 0 && <ItemList items={items} label="Affected items" />}
        {items && items.length === 0 && emptyMessage && <p className="text-sm text-muted-foreground">{emptyMessage}</p>}
        {note && <p className="text-xs text-muted-foreground">{note}</p>}
        {children}
        {requireText !== undefined && (
          <div className="flex flex-col gap-1.5 text-sm">
            <label htmlFor={inputId}>
              Type <span className="font-mono font-semibold">{requireText}</span> to confirm
            </label>
            <Input
              id={inputId}
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
              autoComplete="off"
              spellCheck={false}
            />
          </div>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel ref={cancelRef}>{cancelLabel}</AlertDialogCancel>
          <AlertDialogAction
            variant={destructive ? 'destructive' : 'default'}
            disabled={(requireText !== undefined && typed !== requireText) || (items?.length === 0 && Boolean(emptyMessage))}
            onClick={() => {
              setOpen(false)
              onConfirm()
            }}
          >
            {confirmLabel}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
