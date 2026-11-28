import { formatBytes } from '@/lib/format'
import type { BuildCachePruneResult, DockerCleanupPreview, DockerUsageCategory } from '@/lib/api/types'

/** A byte figure that can be unknown (null): never shown as 0. */
export function bytesOrUnknown(bytes: number | null): string {
  return bytes === null ? 'unknown' : formatBytes(bytes)
}

/** Share of the total that is reclaimable, 0 to 100, or null when either figure is unknown or the total is 0. */
export function reclaimablePercent(c: DockerUsageCategory): number | null {
  if (c.totalBytes === null || c.reclaimableBytes === null || c.totalBytes <= 0) return null
  return Math.min(100, Math.max(0, (c.reclaimableBytes / c.totalBytes) * 100))
}

/** Honest toast title for the build cache clear: the figures are only stated when Docker reported them. */
export function buildCacheTitle(r: BuildCachePruneResult): string {
  if (!r.resultComplete || r.reclaimedBytes === null) {
    return 'The build cache clear ran, but the amount freed is unknown. Check the disk usage card.'
  }
  if (r.reclaimedBytes === 0) return 'Build cache cleared. There was nothing to free.'
  return `Build cache cleared, ${formatBytes(r.reclaimedBytes)} freed.`
}

/** True when the preview shows nothing to remove. An unknown build cache size is not "nothing". */
export function nothingToClean(p: DockerCleanupPreview): boolean {
  return p.containers.count === 0 && p.networks.count === 0 && p.images.count === 0 && p.buildCache.bytes === 0
}
