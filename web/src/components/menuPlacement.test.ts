import { describe, expect, it } from 'vitest'
import { placeMenu, typeAheadIndex } from './menuPlacement'

const viewport = { width: 1000, height: 800 }
const menu = { width: 160, height: 200 }

describe('placeMenu', () => {
  it('sits under the button with left edges aligned', () => {
    const p = placeMenu({ anchor: { top: 100, left: 300, width: 80, height: 24 }, menu, viewport })
    expect(p).toEqual({ side: 'below', top: 128, left: 300 })
  })

  it('flips above when there is no room below and more room above', () => {
    const p = placeMenu({ anchor: { top: 700, left: 300, width: 80, height: 24 }, menu, viewport })
    expect(p.side).toBe('above')
    expect(p.top).toBe(700 - 4 - 200)
  })

  it('stays below when it fits neither side but below has more room', () => {
    const p = placeMenu({ anchor: { top: 50, left: 0, width: 80, height: 24 }, menu: { width: 160, height: 790 }, viewport })
    expect(p.side).toBe('below')
  })

  it('keeps the menu inside the viewport horizontally', () => {
    expect(placeMenu({ anchor: { top: 10, left: 950, width: 80, height: 24 }, menu, viewport }).left).toBe(1000 - 160 - 8)
    expect(placeMenu({ anchor: { top: 10, left: -20, width: 80, height: 24 }, menu, viewport }).left).toBe(8)
  })
})

describe('typeAheadIndex', () => {
  const labels = ['Inspect', 'Pause', 'Stop', 'Start', 'Restart']
  it('finds the next label starting with the letter, wrapping', () => {
    expect(typeAheadIndex(labels, 's', 0)).toBe(2)
    expect(typeAheadIndex(labels, 's', 2)).toBe(3)
    expect(typeAheadIndex(labels, 's', 3)).toBe(2)
  })
  it('matches a longer prefix from the current item', () => {
    expect(typeAheadIndex(labels, 'sta', 0)).toBe(3)
    expect(typeAheadIndex(labels, 'sto', 3)).toBe(2)
  })
  it('returns -1 for no match or empty input', () => {
    expect(typeAheadIndex(labels, 'x', 0)).toBe(-1)
    expect(typeAheadIndex(labels, '', 0)).toBe(-1)
  })
})
