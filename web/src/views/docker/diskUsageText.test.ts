import { describe, expect, it } from 'vitest'
import { buildCacheTitle, bytesOrUnknown, nothingToClean, reclaimablePercent } from './diskUsageText'

describe('disk usage text', () => {
  it('shows null as unknown, never 0', () => {
    expect(bytesOrUnknown(null)).toBe('unknown')
    expect(bytesOrUnknown(0)).toBe('0 B')
    expect(bytesOrUnknown(1024)).toBe('1 KiB')
  })

  it('computes the reclaimable share only when both figures are known', () => {
    expect(reclaimablePercent({ totalBytes: 200, reclaimableBytes: 50, count: 1 })).toBe(25)
    expect(reclaimablePercent({ totalBytes: null, reclaimableBytes: 50, count: 1 })).toBeNull()
    expect(reclaimablePercent({ totalBytes: 100, reclaimableBytes: null, count: 1 })).toBeNull()
    expect(reclaimablePercent({ totalBytes: 0, reclaimableBytes: 0, count: 0 })).toBeNull()
    expect(reclaimablePercent({ totalBytes: 10, reclaimableBytes: 50, count: 1 })).toBe(100)
  })

  it('words the build cache result honestly', () => {
    expect(buildCacheTitle({ removedCount: 3, reclaimedBytes: 2048, resultComplete: true })).toBe('Build cache cleared, 2 KiB freed.')
    expect(buildCacheTitle({ removedCount: 0, reclaimedBytes: 0, resultComplete: true })).toContain('nothing to free')
    expect(buildCacheTitle({ removedCount: null, reclaimedBytes: null, resultComplete: false })).toContain('unknown')
    expect(buildCacheTitle({ removedCount: 1, reclaimedBytes: null, resultComplete: true })).toContain('unknown')
  })

  it('treats an unknown build cache size as something to clean', () => {
    const base = { containers: { count: 0, bytes: 0 }, networks: { count: 0 }, images: { count: 0, bytes: 0 } }
    expect(nothingToClean({ ...base, buildCache: { bytes: 0 } })).toBe(true)
    expect(nothingToClean({ ...base, buildCache: { bytes: null } })).toBe(false)
    expect(nothingToClean({ ...base, networks: { count: 1 }, buildCache: { bytes: 0 } })).toBe(false)
  })
})
