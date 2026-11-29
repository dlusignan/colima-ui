/** How many names a preview list shows before it says `and N more`. */
export const MAX_LISTED_ITEMS = 20

/**
 * A scrollable list of names, at most `max` of them, then `and N more`.
 * Names render as plain text (React escapes them) and wrap instead of overflowing.
 */
export function ItemList({ items, label, max = MAX_LISTED_ITEMS }: { items: readonly string[]; label: string; max?: number }) {
  const shown = items.slice(0, max)
  const more = items.length - shown.length
  return (
    <div className="flex flex-col gap-1 text-sm">
      <ul aria-label={label} className="max-h-40 list-inside list-disc overflow-y-auto" tabIndex={0}>
        {shown.map((item, i) => (
          <li key={`${i}-${item}`} className="break-all font-mono">
            {item}
          </li>
        ))}
      </ul>
      {more > 0 && <p className="text-muted-foreground">and {more} more</p>}
    </div>
  )
}
