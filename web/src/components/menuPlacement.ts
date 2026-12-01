export interface Box {
  top: number
  left: number
  width: number
  height: number
}

export interface MenuPlacement {
  top: number
  left: number
  /** `below` is the default; `above` when there is no room below and more room above. */
  side: 'below' | 'above'
}

/**
 * Where to put a menu (fixed position, viewport coordinates) next to its button. It sits under the
 * button, left edges aligned, flips above when it does not fit below and there is more room above, and
 * is nudged to stay inside the viewport horizontally.
 */
export function placeMenu({
  anchor,
  menu,
  viewport,
  gap = 4,
  margin = 8,
}: {
  anchor: Box
  menu: { width: number; height: number }
  viewport: { width: number; height: number }
  gap?: number
  margin?: number
}): MenuPlacement {
  const below = viewport.height - (anchor.top + anchor.height) - gap - margin
  const above = anchor.top - gap - margin
  const side = menu.height > below && above > below ? 'above' : 'below'
  const top = side === 'below' ? anchor.top + anchor.height + gap : Math.max(margin, anchor.top - gap - menu.height)
  const maxLeft = viewport.width - menu.width - margin
  const left = Math.max(margin, Math.min(anchor.left, maxLeft))
  return { top, left, side }
}

/** Index of the next item whose label starts with `typed`, searching after `from` and wrapping; -1 when none. */
export function typeAheadIndex(labels: string[], typed: string, from: number): number {
  const needle = typed.toLowerCase()
  if (needle === '') return -1
  // A single repeated letter cycles through the items that start with it; a longer string matches from `from`.
  const cycling = [...needle].every((ch) => ch === needle[0])
  const start = cycling ? from + 1 : from
  const key = cycling ? needle[0] : needle
  for (let i = 0; i < labels.length; i++) {
    const index = (start + i + labels.length) % labels.length
    if (labels[index].toLowerCase().startsWith(key)) return index
  }
  return -1
}
